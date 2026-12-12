// subd — multi-format auto-detecting subscription server.
// Detects client type from User-Agent and returns the right format.
// No external deps: builds with the Go standard library only.
package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------- config

type Node struct {
	Name string
	Host string // IPv4，也是老配置的唯一入口
	// 该节点的全球 IPv6 地址（不带方括号）。留空则继承 cfg.PublicIPv6。
	// 留空且 cfg.PublicIPv6 也为空时，订阅里只会有 IPv4 一条入口。
	Host6       string
	Port        int
	UUID        string
	Hy2Password string
	Hy2Obfs     string
	ObfsType    string
	SNI         string
	RealityPub  string
	ShortID     string
	Flow        string
	Fingerprint string
	CertPEM     string // HY2 self-signed public cert (inline for pinning)
}

// ResidentialProxy 描述一个上游住宅 IP 代理（socks5/http）。
type ResidentialProxy struct {
	Name     string
	Server   string
	Port     int
	Type     string // socks5 | http
	Username string
	Password string
}

// ChainGroup 描述一个服务端 auth_user 链式代理组（客户端一跳直连本机入口，服务端按凭据转发至指定出站）。
type ChainGroup struct {
	Name    string `json:"name"`
	Proxies []Node `json:"proxies"`
}

type Config struct {
	SubscribeHost  string   // public hostname serving subscriptions
	TrafficGB      int64    // monthly quota in GB (0 = unknown)
	ExpireDate     string   // e.g. "2027-10-19"
	Tokens         []string // random tokens required on /sub?token=
	Nodes          []Node
	RuleBase       string // base URL for rule-set files
	PublicListen   string // 额外公网监听，如 0.0.0.0:9506（绕过 CDN 直连）
	ProxyUsername  string `json:"proxy_username"`
	ProxyPassword  string `json:"proxy_password"`
	MixedPort      int    `json:"mixed_port,omitempty"`
	HTTPSProxyPort int    `json:"https_proxy_port"`
	// 容器/机器的全球 IPv6 地址（不带方括号），如 "2406:ef80:1:5527::155"。
	// 本线路到 IPv4 全端口被阻断，订阅卡里的"直连入口"只有填了它才真的可用；
	// 为空时回退到 Nodes[0].Host（IPv4），那种情况下该入口基本是死的。
	PublicIPv6 string `json:"public_ipv6"`
	// 订阅里节点对外宣称的域名（需同时有 A 和 AAAA 指向本机），如 "example.com"。
	// 配了它之后每个节点只出一条，用 ip-version 控制走 v4 还是 v6，
	// 而不是靠 v4/v6 两条重复节点来覆盖双栈。留空则退回用 IP。
	NodeDomain string `json:"node_domain"`
	// 住宅/移动 IP 代理，专供 OpenAI 等被机房 IP 封锁的服务使用。
	// 为空表示未配置，此时 OpenAI 与其他流量走同一条代理。
	Residential *ResidentialProxy
	// 服务端 auth_user 链式代理组：在订阅中生成独立代理组，用户无需客户端套娃 dialer-proxy。
	ChainGroups []ChainGroup `json:"chain_groups,omitempty"`
	// 看板登录鉴权。AdminPassword 为空表示不启用登录（完全开放）。
	AdminPassword string `json:"AdminPassword"`
	// 登录账号。为空时默认 "admin"。
	AdminUser string `json:"AdminUser"`
	// 会话签名密钥，为空时用 AdminPassword 派生。
	SessionSecret string `json:"SessionSecret"`
	// 备用管理员账号。主账号仍使用 AdminUser/AdminPassword，备用账号只参与登录。
	AdminAccounts map[string]string `json:"AdminAccounts"`
	// 监控面板地址（独立 Cloudflare 应用）。合并到子域名后改这一项即可，无需重新编译。
	MonitorURL string `json:"MonitorURL"`
	// 延迟观测 Worker 的公开读取入口与监测对象 ID。Worker 负责定时采集，
	// 看板只读取缓存结果，不在页面打开时发起外部测量。
	LatencyWorkerURL string `json:"latency_worker_url"`
	LatencyMonitorID string `json:"latency_monitor_id"`
	// 手动触发延迟观测所需的 Worker 管理令牌，只由服务端使用，不下发到浏览器。
	LatencyWorkerAdminToken string `json:"latency_worker_admin_token"`
	// NAS 服务索引页的编辑口令（并入的 nasidx 用）。为空则只认登录会话。
	EditToken string `json:"EditToken"`
	// 公网 HTTPS 入口端口（留空或 443 时省略端口；如避开 443 可设为高位端口）。
	HTTPSPort int `json:"https_port,omitempty"`
	// 通用脱敏部署字段（由 vps-hub /etc/subd/config.json 注入）
	BrandName      string   `json:"brand_name"`
	ProfileTitle   string   `json:"profile_title"`
	RegionName     string   `json:"region_name,omitempty"`
	ProxyGroup             string   `json:"proxy_group"`
	DirectSubHost          string   `json:"direct_sub_host"`
	DirectSubBase          string   `json:"direct_sub_base"`
	DirectOnly             bool     `json:"direct_only"`
	OutboundGuardStateFile string   `json:"outbound_guard_state_file"`
	TrafficStateFile       string   `json:"traffic_state_file,omitempty"`
	PublicIPv4     string   `json:"public_ipv4"`
	NPSDomain      string   `json:"nps_domain"`
	NPSBridgePort  int      `json:"nps_bridge_port"`
	NASLocalIP     string   `json:"nas_local_ip"`
	EnabledPlugins []string `json:"enabled_plugins"`
	VpsStateFile   string   `json:"vps_state_file"`
}

//go:embed rules_inline.json
var inlineRulesJSON []byte

// rules_ikuuu.json 是 iKuuu 的全部规则（9815 条，[kind,value,目标,附加] 四元组）。
// 目标已从它的组名映射成 DIRECT / REJECT / PROXY，顺序与内容原样保留。
//
//go:embed rules_ikuuu.json
var rulesIkuuuJSON []byte

var rulesIkuuu [][4]string

//go:embed srs_inline.json
var inlineSRSJSON []byte

//go:embed qrcode.js
var qrcodeJS string

//go:embed dashboard.js
var dashboardJS string

// KKCE 的延迟地图沿用其公开页面使用的 ECharts 地图资源。
// 地图脚本和几何数据本地随面板发布，避免首页加载时依赖第三方 CDN。
//
//go:embed kkce-echarts.min.js
var latencyEchartsJS string

//go:embed kkce-china.js
var latencyChinaJS string

//go:embed kkce-world.js
var latencyWorldJS string

func brandName() string {
	if strings.TrimSpace(cfg.BrandName) != "" {
		return strings.TrimSpace(cfg.BrandName)
	}
	return "VPS-Panel"
}

func profileTitle() string {
	if strings.TrimSpace(cfg.ProfileTitle) != "" {
		return strings.TrimSpace(cfg.ProfileTitle)
	}
	return brandName()
}

func mixedProxyPort() int {
	if cfg.MixedPort > 0 && cfg.MixedPort <= 65535 {
		return cfg.MixedPort
	}
	return 9504
}

func subdListenPort() string {
	if addr := strings.TrimSpace(cfg.PublicListen); addr != "" {
		if _, port, err := net.SplitHostPort(addr); err == nil && port != "" {
			return port
		}
	}
	return "9506"
}

func npsDomain() string {
	if strings.TrimSpace(cfg.NPSDomain) != "" {
		return strings.TrimSpace(cfg.NPSDomain)
	}
	if h := npsPanelHost(); h != "" && h != "localhost" {
		return h
	}
	if h := strings.TrimSpace(cfg.SubscribeHost); h != "" {
		return "nps." + h
	}
	return ""
}

func npsBridgePort() int {
	if cfg.NPSBridgePort > 0 {
		return cfg.NPSBridgePort
	}
	return npsLocalEndpoints().BridgePort
}

func nasLocalIP() string {
	if strings.TrimSpace(cfg.NASLocalIP) != "" {
		return strings.TrimSpace(cfg.NASLocalIP)
	}
	if ip := discoverNPSClientLocalIP(); ip != "" {
		return ip
	}
	return "未连接"
}

func renderPlaceholders(body string) string {
	ipv6 := strings.TrimSpace(cfg.PublicIPv6)
	if ipv6 == "" {
		ipv6 = "未配置"
	}
	dom := config_host()
	return strings.NewReplacer(
		"{{BRAND}}", htmlEscape(brandName()),
		"{{PUB_IPV4}}", htmlEscape(primaryHost()),
		"{{PUB_IPV6}}", htmlEscape(ipv6),
		"{{NPS_DOMAIN}}", htmlEscape(npsDomain()),
		"{{NPS_BRIDGE_PORT}}", strconv.Itoa(npsBridgePort()),
		"{{NAS_LAN_IP}}", htmlEscape(nasLocalIP()),
		"{{PRIMARY_DOMAIN}}", htmlEscape(dom),
	).Replace(body)
}

func frontendHTML(body string) string {
	return strings.Replace(body, "</body>", "<script>"+qrcodeJS+"</script><script>"+dashboardJS+"</script></body>", 1)
}

func renderPage(body string) string {
	return renderPlaceholders(frontendHTML(body))
}

func init() {
	nasPageHTML = frontendHTML(nasPageHTML)
	settingsPageHTML = frontendHTML(settingsPageHTML)
	indexPageHTML = frontendHTML(indexPageHTML)
}

//go:embed swiss.css
var swissCSS string

//go:embed dash.html nps.html speed.html agent.html hub.html china-map.svg
var pageFS embed.FS

//go:embed settings.html
var settingsPageHTML string

//go:embed index.html
var indexPageHTML string

//go:embed nas.html
var nasPageHTML string

// 监控面板地址。当前它寄居在 example.com/ 下（由 Cloudflare Worker 路由）；
// 迁移到独立子域名后改配置里的 MonitorURL 即可，不必重新编译。
func monitorURL() string {
	if cfg.MonitorURL != "" {
		return cfg.MonitorURL
	}
	return "/"
}

func dashPageHTML() string {
	b, err := pageFS.ReadFile("dash.html")
	if err != nil {
		return "dashboard template missing"
	}
	return renderPage(string(b))
}

func npsPageHTML() string {
	b, err := pageFS.ReadFile("nps.html")
	if err != nil {
		return "nps template missing"
	}
	return renderPage(string(b))
}

func agentPageHTML() string {
	b, err := pageFS.ReadFile("agent.html")
	if err != nil {
		return "agent template missing"
	}
	return renderPage(string(b))
}

func hubPageHTML() string {
	b, err := pageFS.ReadFile("hub.html")
	if err != nil {
		return "hub template missing"
	}
	return renderPage(string(b))
}

func speedPageHTML() string {
	b, err := pageFS.ReadFile("speed.html")
	if err != nil {
		return "speed template missing"
	}
	return renderPage(string(b))
}

var inlineSRS map[string]string

var (
	inlineRules map[string][]string
	cfg         Config
	startAt     = time.Now()
	mu          sync.RWMutex
	usedByte    int64 // cumulative bytes relayed by sing-box if available
)

func loadInlineSRS() error {
	inlineSRS = map[string]string{}
	if err := json.Unmarshal(inlineSRSJSON, &inlineSRS); err != nil {
		return err
	}
	log.Printf("inline srs loaded: %d files", len(inlineSRS))
	return nil
}

func loadInlineRules() error {
	inlineRules = map[string][]string{}
	if err := json.Unmarshal(inlineRulesJSON, &inlineRules); err != nil {
		return err
	}
	n := 0
	for _, v := range inlineRules {
		n += len(v)
	}
	log.Printf("inline rules loaded: %d entries across %d groups", n, len(inlineRules))

	// iKuuu 规则集（订阅的实际分流依据）
	if err := json.Unmarshal(rulesIkuuuJSON, &rulesIkuuu); err != nil {
		return fmt.Errorf("rules_ikuuu: %w", err)
	}
	log.Printf("ikuuu rules loaded: %d entries", len(rulesIkuuu))
	return nil
}

func loadConfig(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, &cfg)
}

// ---------------------------------------------------------------- traffic

// ReadTraffic returns cumulative interface counters (rx+tx) for the primary
// egress interface (default route), which carries all proxied traffic.
func ReadTraffic() int64 {
	dev, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return 0
	}
	route, _ := os.ReadFile("/proc/net/route")
	rx, tx, _ := readNetDevBytes(dev, selectPrimaryNetIface(route, dev))
	return int64(rx + tx)
}

// counterBaseline lets us report usage since deployment, not since boot forever.
var baselineFile = "/var/lib/subd/baseline"

func InitBaseline() {
	cur := ReadTraffic()
	if b, err := os.ReadFile(baselineFile); err == nil {
		v, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
		if v <= cur {
			usedByte = cur - v
			return
		}
	}
	usedByte = 0
	_ = os.MkdirAll("/var/lib/subd", 0o755)
	_ = os.WriteFile(baselineFile, []byte(strconv.FormatInt(cur, 10)), 0o644)
}

func trafficInfo() (used, total int64, expire int64, pct int) {
	cur := ReadTraffic()
	base := int64(0)
	if b, err := os.ReadFile(baselineFile); err == nil {
		base, _ = strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	}
	if base <= cur {
		used = cur - base
	} else {
		used = cur
	}
	// Use the monitor's persistent monthly ledger, shared with the dashboard.
	// The legacy /proc baseline is only a fallback when no ledger is present.
	if ledger := readTrafficState(); ledger.Period != "" {
		used = ledger.PeriodUp + ledger.PeriodDown
	}
	total = cfg.TrafficGB * 1024 * 1024 * 1024
	if total > 0 {
		pct = int(used * 100 / total)
		if pct > 100 {
			pct = 100
		}
	}
	// Expiry from config (provider renewal date), fallback 2027-10-19
	ds := cfg.ExpireDate
	if ds == "" {
		ds = "2027-10-19"
	}
	exp, _ := time.Parse("2006-01-02", ds)
	expire = exp.Unix()
	return
}

// ---------------------------------------------------------------- UA detect

type clientKind int

const (
	kindClash clientKind = iota
	kindSingBox
	kindV2rayN
	kindShadowrocket
	kindQuantumultX
	kindSurge
	kindLoon
	kindStash
	// 旧版 Clash for Android（Clash Premium 内核）：不支持 vless+reality / hysteria2。
	// 我们的节点全用这两类协议，给它配置只会报 "unsupport proxy type: hysteria2"。
	kindLegacyClash
	kindUnknown
)

func detectUA(ua string) clientKind {
	u := strings.ToLower(ua)
	switch {
	case strings.Contains(u, "shadowrocket"):
		return kindShadowrocket
	case strings.Contains(u, "quantumult"):
		return kindQuantumultX
	case strings.Contains(u, "surge"):
		return kindSurge
	case strings.Contains(u, "loon"):
		return kindLoon
	case strings.Contains(u, "stash"):
		return kindStash
	// 🔴 必须排在通用 clash 分支之前：Clash for Android 2.5.x 用的是 Clash Premium 内核，
	// 只认 ss/vmess/trojan/snell，**不支持 vless+reality、也不支持 hysteria2**。
	// 我们的节点只有这两种协议，给它 YAML 只会得到 "proxy 0: unsupport proxy type: hysteria2"。
	// 注意别误伤 ClashMetaForAndroid（含 "clashmeta"，不含 "clashforandroid"）。
	case strings.Contains(u, "clashforandroid"), strings.Contains(u, "clash-android"), strings.Contains(u, "clashforandroid"):
		return kindLegacyClash
	// Sparkle / FlClash / Karing-hybrid 等 iOS/桌面客户端跑的是 mihomo 内核，
	// 必须给 Clash YAML；给 sing-box JSON 会解析失败（表现为"被重置或超时"）。
	case strings.Contains(u, "sparkle"), strings.Contains(u, "clash"), strings.Contains(u, "mihomo"),
		strings.Contains(u, "verge"), strings.Contains(u, "flclash"), strings.Contains(u, "clashx"),
		strings.Contains(u, "clashmeta"), strings.Contains(u, "meta"):
		return kindClash
	case strings.Contains(u, "sing-box"), strings.Contains(u, "sfa"), strings.Contains(u, "sfi"),
		strings.Contains(u, "sfm"), strings.Contains(u, "hiddify"),
		strings.Contains(u, "nekoray"), strings.Contains(u, "karing"):
		return kindSingBox
	case strings.Contains(u, "v2rayn"), strings.Contains(u, "v2rayng"), strings.Contains(u, "v2ray"),
		strings.Contains(u, "nekobox"), strings.Contains(u, "sub-store"):
		return kindV2rayN
	}
	return kindUnknown
}

// ---------------------------------------------------------------- share links

// nodeEP 是某个节点的一个可用接入点（IPv4 或 IPv6）。
// Suffix 拼在显示名后面：空串沿用原名字（IPv4 主入口），"-v6" 表示 IPv6 入口。
type nodeEP struct {
	Node   Node
	Host   string
	Suffix string
}

// proxyGroup 是主策略组的名字。
// 🔴 改这里会同时影响：clash 的 proxy-group 名、sing-box 的 selector tag、
//
//	DNS 的 detour、route 的 final、所有规则的目标、以及 Surge/QuanX 段的组名。
//	任何一处漏改都会导致「引用了不存在的组」→ 整份配置加载失败，所以统一走这个常量。
func proxyGroupName() string {
	if s := strings.TrimSpace(cfg.ProxyGroup); s != "" {
		return s
	}
	if b := strings.TrimSpace(cfg.BrandName); b != "" {
		return b
	}
	return "VPS-Proxy"
}

// name 是该接入点在订阅里的名字，如 HY2 · UDP · v4+v6 / VLESS · TCP · v6。
// 节点数只有一台机器时，前缀（HK-VPS）纯属噪音，所以 cfg.Nodes[i].Name 留空即可。
func (e nodeEP) name(proto string) string {
	family := "v4+v6"
	if ip := net.ParseIP(e.Host); ip != nil {
		if ip.To4() != nil {
			family = "v4"
		} else {
			family = "v6"
		}
	}
	var label string
	switch proto {
	case "HY2":
		label = "HY2 · UDP · " + family
	case "VLESS":
		label = "VLESS · TCP · " + family
	default:
		label = proto
	}
	// 留了自定义前缀就拼上，方便将来多节点时区分
	if b := strings.TrimSpace(e.Node.Name); b != "" {
		return b + " · " + label
	}
	return label
}

func (e nodeEP) ipVersion() string {
	if ip := net.ParseIP(e.Host); ip != nil {
		if ip.To4() != nil {
			return "ipv4"
		}
		return "ipv6"
	}
	return "ipv4-prefer"
}

// uriHost 给 URI 用：IPv6 必须套方括号，否则 vless://u@2406:ef80:...:9501 会被
// 解析成别的东西。YAML/JSON 里 server 是独立字段，不加括号。
func (e nodeEP) uriHost() string {
	if strings.Contains(e.Host, ":") {
		return "[" + e.Host + "]"
	}
	return e.Host
}

// nodeEPs 生成订阅里要下发的节点接入点。
//
// 配了 NodeDomain（双栈域名）时：每个节点只出一条，靠 ip-version（clash 侧）
// 控制协议族，不再用 "v4 一条 + v6 一条" 的方式重复一遍——那样节点数翻倍，
// 界面上全是 -v6 后缀，用户还得自己判断该选哪个。
// sing-box 侧不设 domain_strategy（新版已废弃，check 会 FATAL），交给客户端自己选。
//
// 没配 NodeDomain 时：退回原来的做法，用 IP 展开成 v4/v6 两条。
func nodeEPs() []nodeEP {
	return expandNodeEPs(cfg.Nodes)
}

func expandNodeEPs(nodes []Node) []nodeEP {
	var out []nodeEP
	if d := strings.TrimSpace(cfg.NodeDomain); d != "" {
		for _, n := range nodes {
			out = append(out, nodeEP{Node: n, Host: d})
		}
		return out
	}
	fallback := strings.Trim(strings.TrimSpace(cfg.PublicIPv6), "[]")
	for _, n := range nodes {
		out = append(out, nodeEP{Node: n, Host: n.Host})
		v6 := strings.Trim(strings.TrimSpace(n.Host6), "[]")
		if v6 == "" {
			v6 = fallback
		}
		if v6 != "" && v6 != n.Host {
			out = append(out, nodeEP{Node: n, Host: v6, Suffix: "-v6"})
		}
	}
	return out
}

type resolvedChainGroup struct {
	Name string
	EPs  []nodeEP
}

func resolvedChainGroups() []resolvedChainGroup {
	if len(cfg.ChainGroups) == 0 {
		return nil
	}
	var base Node
	if len(cfg.Nodes) > 0 {
		base = cfg.Nodes[0]
	}
	var out []resolvedChainGroup
	for _, g := range cfg.ChainGroups {
		name := strings.TrimSpace(g.Name)
		if name == "" || len(g.Proxies) == 0 {
			continue
		}
		nodes := make([]Node, 0, len(g.Proxies))
		for _, p := range g.Proxies {
			if p.Host == "" {
				p.Host = base.Host
			}
			if p.Host6 == "" {
				p.Host6 = base.Host6
			}
			if p.Port == 0 {
				p.Port = base.Port
			}
			if p.SNI == "" {
				p.SNI = base.SNI
			}
			if p.ObfsType == "" {
				p.ObfsType = base.ObfsType
			}
			if p.Hy2Obfs == "" {
				p.Hy2Obfs = base.Hy2Obfs
			}
			if p.RealityPub == "" {
				p.RealityPub = base.RealityPub
			}
			if p.ShortID == "" {
				p.ShortID = base.ShortID
			}
			if p.Fingerprint == "" {
				p.Fingerprint = base.Fingerprint
			}
			if p.Flow == "" {
				p.Flow = base.Flow
			}
			nodes = append(nodes, p)
		}
		out = append(out, resolvedChainGroup{Name: name, EPs: expandNodeEPs(nodes)})
	}
	return out
}

func (e nodeEP) vlessLink() string {
	n := e.Node
	return fmt.Sprintf(
		"vless://%s@%s:%d?encryption=none&flow=%s&security=reality&sni=%s&fp=%s&pbk=%s&sid=%s&type=tcp&headerType=none#%s",
		n.UUID, e.uriHost(), n.Port, n.Flow, n.SNI, n.Fingerprint,
		n.RealityPub, n.ShortID, urlEnc(e.name("VLESS")))
}

func (e nodeEP) hy2Link() string {
	n := e.Node
	// insecure=1：URI 格式无法携带 CA，自签名证书只能跳过校验。
	// 真正需要校验的客户端请用 Clash YAML（ca-str 固定证书）。
	q := fmt.Sprintf("sni=%s&alpn=h3&insecure=1", n.SNI)
	if n.ObfsType != "" {
		q += fmt.Sprintf("&obfs=%s&obfs-password=%s", n.ObfsType, urlEnc(n.Hy2Obfs))
	}
	return fmt.Sprintf("hysteria2://%s@%s:%d/?%s#%s",
		urlEnc(n.Hy2Password), e.uriHost(), n.Port, q, urlEnc(e.name("HY2")))
}

// cleanDomain turns a rule entry like "+.example.com" into "example.com".
func cleanDomain(d string) string {
	d = strings.TrimSpace(d)
	d = strings.TrimPrefix(d, "+.")
	d = strings.TrimPrefix(d, ".")
	d = strings.Trim(d, "'\"")
	return d
}

func urlEnc(s string) string {
	r := strings.NewReplacer(
		"%", "%25", " ", "%20", "#", "%23", "&", "%26", "?", "%3F",
		"=", "%3D", "/", "%2F", "+", "%2B", "@", "%40",
	)
	return r.Replace(s)
}

func allLinks() []string {
	var out []string
	for _, ep := range nodeEPs() {
		out = append(out, ep.vlessLink())
	}
	for _, ep := range nodeEPs() {
		out = append(out, ep.hy2Link())
	}
	for _, g := range resolvedChainGroups() {
		for _, ep := range g.EPs {
			if ep.Node.Hy2Password != "" {
				out = append(out, ep.hy2Link())
			}
			if ep.Node.UUID != "" {
				out = append(out, ep.vlessLink())
			}
		}
	}
	return out
}

// ---------------------------------------------------------------- sing-box

func singBoxConfig(base string) map[string]any {
	var outs []any
	for _, ep := range nodeEPs() {
		n := ep.Node
		outs = append(outs, map[string]any{
			"type": "hysteria2", "tag": ep.name("HY2"),
			"server": ep.Host, "server_port": n.Port,
			// 带宽声明留空：Hysteria2 的 BBR 会自己探测实际带宽，
			// 写死一个数字只会在猜高时过冲丢包、猜低时白限速。
			// sing-box 新版已废弃 outbound 的 domain_strategy（check 会 FATAL），
			// 这里不设，交给客户端默认的 happy-eyeballs 自己选。
			"password": n.Hy2Password,
			"obfs":     map[string]any{"type": n.ObfsType, "password": n.Hy2Obfs},
			// 🔴 不要把证书/私钥放进 certificate：sing-box 出站的 certificate 是
			//    「客户端证书」（mTLS），不是固定服务端证书用；且曾因此把服务器
			//    私钥泄漏进订阅。自签名服务端证书在 sing-box 侧只能 insecure。
			"tls": map[string]any{
				"enabled": true, "server_name": n.SNI, "alpn": []string{"h3"},
				"insecure": true,
			},
		})
	}
	var vlessTags []string
	for _, ep := range nodeEPs() {
		n := ep.Node
		tag := ep.name("VLESS")
		vlessTags = append(vlessTags, tag)
		outs = append(outs, map[string]any{
			"type": "vless", "tag": tag,
			"server": ep.Host, "server_port": n.Port,
			"uuid": n.UUID, "flow": n.Flow,
			"tls": map[string]any{
				"enabled": true, "server_name": n.SNI,
				"utls":    map[string]any{"enabled": true, "fingerprint": n.Fingerprint},
				"reality": map[string]any{"enabled": true, "public_key": n.RealityPub, "short_id": n.ShortID},
			},
		})
	}
	var hy2Tags []string
	for _, ep := range nodeEPs() {
		hy2Tags = append(hy2Tags, ep.name("HY2"))
	}

	var chainGroups []map[string]any
	var chainGroupNames []string
	for _, g := range resolvedChainGroups() {
		var memberTags []string
		for _, ep := range g.EPs {
			n := ep.Node
			if n.Hy2Password != "" {
				tag := ep.name("HY2")
				memberTags = append(memberTags, tag)
				outs = append(outs, map[string]any{
					"type": "hysteria2", "tag": tag,
					"server": ep.Host, "server_port": n.Port,
					"password": n.Hy2Password,
					"obfs":     map[string]any{"type": n.ObfsType, "password": n.Hy2Obfs},
					"tls": map[string]any{
						"enabled": true, "server_name": n.SNI, "alpn": []string{"h3"},
						"insecure": true,
					},
				})
			}
			if n.UUID != "" {
				tag := ep.name("VLESS")
				memberTags = append(memberTags, tag)
				outs = append(outs, map[string]any{
					"type": "vless", "tag": tag,
					"server": ep.Host, "server_port": n.Port,
					"uuid": n.UUID, "flow": n.Flow,
					"tls": map[string]any{
						"enabled": true, "server_name": n.SNI,
						"utls":    map[string]any{"enabled": true, "fingerprint": n.Fingerprint},
						"reality": map[string]any{"enabled": true, "public_key": n.RealityPub, "short_id": n.ShortID},
					},
				})
			}
		}
		if len(memberTags) > 0 {
			chainGroupNames = append(chainGroupNames, g.Name)
			chainGroups = append(chainGroups, map[string]any{
				"type": "selector", "tag": g.Name, "default": memberTags[0], "outbounds": memberTags,
			})
		}
	}

	// 账号信息卡片：每条信息一个 direct 出站（tag 即信息文本），只用于组内展示
	cards := infoCards()
	for _, nm := range cards {
		outs = append(outs, map[string]any{"type": "direct", "tag": nm})
	}
	groupProxies := buildSingBoxGroups(hy2Tags, vlessTags, "", cards, chainGroupNames, chainGroups)
	outs = append(outs, groupProxies...)
	outs = append(outs, map[string]any{"type": "direct", "tag": "DIRECT"})
	outs = append(outs, map[string]any{"type": "block", "tag": "REJECT"})

	// 全部规则内联：客户端无需从任何 CDN 拉规则集
	rules := []any{
		map[string]any{"inbound": "mixed-in", "action": "sniff"},
		map[string]any{"protocol": "dns", "action": "hijack-dns"},
		map[string]any{"domain": []string{config_host()}, "outbound": "DIRECT"},
		// 🔴 本机自身地址直连：客户端把本机当节点时，访问本机公网 IP 会形成
		// VPS→自己的回环（LXC 无 hairpin NAT），表现为连上即断。
		map[string]any{"ip_cidr": selfCIDRs(), "outbound": "DIRECT"},
		map[string]any{"clash_mode": "Direct", "outbound": "DIRECT"},
		map[string]any{"clash_mode": "Global", "outbound": proxyGroupName()},
		map[string]any{"ip_is_private": true, "outbound": "DIRECT"},
	}
	for _, host := range nasProxyHostnames() {
		rules = append(rules, map[string]any{"domain": []string{host}, "outbound": proxyGroupName()})
	}
	// A 方案：与 clash 侧同步——删掉 openai/netflix/youtube/google/telegram(域名) 和 proxy-domain
	// 这些「境外域名 → PROXY」的 rule_set。route 的 final 本身就是 PROXY，
	// 未匹配的流量一样走代理，保留它们只是把同一件事重复声明几万遍。
	// telegram 只留下 ip_cidr（cidr 无法用域名规则替代，必须保留）。

	// 全部规则内联（inline rule_set），客户端零外部依赖
	// 与 clash 侧同源：直接由 iKuuu 规则集生成 inline rule_set（详见 buildSingBoxRules）
	sbRules, ruleSets, sbDirectTag := buildSingBoxRules()
	for _, r := range sbRules {
		rules = append(rules, r)
	}

	return map[string]any{
		"log": map[string]any{"level": "warn", "timestamp": true},
		"dns": map[string]any{
			"servers": []any{
				map[string]any{"tag": "dns-remote", "type": "https", "server": "1.1.1.1", "path": "/dns-query", "detour": proxyGroupName()},
				map[string]any{"tag": "dns-direct", "type": "udp", "server": "223.5.5.5"},
			},
			"rules": []any{
				map[string]any{"rule_set": sbDirectTag, "server": "dns-direct"},
				map[string]any{"clash_mode": "Direct", "server": "dns-direct"},
			},
			"final": "dns-remote", "strategy": "prefer_ipv4",
		},
		"inbounds": []any{
			map[string]any{"type": "mixed", "tag": "mixed-in", "listen": "127.0.0.1", "listen_port": 2080},
		},
		"outbounds": outs,
		"route": map[string]any{
			"rule_set":                ruleSets,
			"rules":                   rules,
			"final":                   proxyGroupName(),
			"auto_detect_interface":   true,
			"default_domain_resolver": "dns-remote",
		},
		"experimental": map[string]any{
			"cache_file": map[string]any{"enabled": true, "path": "cache.db"},
			"clash_api": map[string]any{
				"default_mode":        "Rule",
				"external_controller": "127.0.0.1:9090",
			},
		},
	}
}

func buildSingBoxGroups(hy2Tags, vlessTags []string, residential string, info []string, chainGroupNames []string, chainGroups []map[string]any) []any {
	toAny := func(s []string) []any {
		out := make([]any, len(s))
		for i, v := range s {
			out[i] = v
		}
		return out
	}
	// HY2(UDP) 排前：v4/v6 都通，是唯一能吃透 IPv4 的协议；VLESS 只能走 v6，作备用
	all := append(append([]string{}, hy2Tags...), vlessTags...)
	mainOutbounds := append([]string{"auto"}, all...)
	mainOutbounds = append(mainOutbounds, chainGroupNames...)
	var outs []any
	// 账号信息组：与 clash 侧同款——组内是几条"卡片节点"，不做任何代理。
	// info 由调用方传入，保证 tag 与 outbounds 里已经建好的 direct 出站完全对应
	//（不能在这里再调一次 infoCards()，"更新于"那一条的时间会差一分钟导致 tag 对不上）。
	{
		out := make([]any, len(info))
		for i, v := range info {
			out[i] = v
		}
		def := "DIRECT"
		if len(info) > 0 {
			def = info[0]
		}
		outs = append(outs, map[string]any{
			"type": "selector", "tag": "📊 账号信息", "default": def, "outbounds": out,
		})
	}
	outs = append(outs, map[string]any{"type": "selector", "tag": proxyGroupName(), "outbounds": toAny(mainOutbounds), "default": "auto"})
	for _, cg := range chainGroups {
		outs = append(outs, cg)
	}
	outs = append(outs, map[string]any{
		"type": "urltest", "tag": "auto", "outbounds": toAny(all),
		"url": "https://www.gstatic.com/generate_204", "interval": "5m", "tolerance": 50,
	})
	// 🔴 与 clash 分支同一原则：单节点下按服务分组没有分流意义，不建组。
	//    仅当配置了住宅/家宽 IP 出口时才单独建 OpenAI 组（规避机房 IP 风控）。
	if residential != "" {
		outs = append(outs, map[string]any{
			"type": "selector", "tag": "OpenAI",
			"outbounds": toAny(append([]string{residential, "auto"}, all...)),
			"default":   residential,
		})
	}
	return outs
}

// ---------------------------------------------------------------- clash

// infoCards 生成「账号信息」组里的卡片文本：流量/到期/刷新时间。
// 每条做成一个假节点，客户端会把组内成员渲染成卡片（主流机场都是这么展示的）。
// 时间每生成一次订阅就重算，所以卡片上的刷新时间永远是最近一次。
func infoCards() []string {
	used, total, _, pct := trafficInfo()
	remainGB := float64(total)/(1<<30) - float64(used)/(1<<30)
	if remainGB < 0 {
		remainGB = 0
	}
	return []string{
		fmt.Sprintf("剩余流量 %.0f GB", remainGB),
		fmt.Sprintf("已用 %d%%", pct),
		fmt.Sprintf("更新于 %s", time.Now().In(bjLoc).Format("01-02 15:04")),
	}
}

// selfCIDRs 返回本机自身的公网地址（IPv4 /32 与 IPv6 /128），用于生成「直连」规则。
//
// 为什么需要：客户端把本机当作代理节点时，访问本机的其它服务（:9506 订阅、:9521 SSH）
// 会先被隧道吞进去，再由 VPS 去连自己的公网 IP。这台是 LXC 容器，宿主没有 hairpin NAT，
// 于是连接建立后立刻断开（实测：CONNECT 返 200、SSH banner 为空、5s 后 EOF）。
// 让这些地址走 DIRECT 即可绕开。
//
// 只在确实是 IP 字面量时才生成，避免 Node.Host 写成域名时拼出 "example.com/32" 这种非法 CIDR。
func selfCIDRs() []string {
	var out []string
	seen := map[string]bool{}
	addIP := func(raw string) {
		s := strings.Trim(strings.TrimSpace(raw), "[]")
		if s == "" {
			return
		}
		ip := net.ParseIP(s)
		if ip == nil {
			return
		}
		var cidr string
		if v4 := ip.To4(); v4 != nil {
			cidr = v4.String() + "/32"
		} else {
			cidr = ip.String() + "/128"
		}
		if !seen[cidr] {
			seen[cidr] = true
			out = append(out, cidr)
		}
	}
	if len(cfg.Nodes) > 0 {
		addIP(cfg.Nodes[0].Host)
		addIP(cfg.Nodes[0].Host6)
	}
	addIP(cfg.PublicIPv4)
	addIP(cfg.PublicIPv6)
	return out
}

// nasProxyHostnames 返回 NAS 服务索引中的公网域名。
//
// 这些域名虽然解析到本机 VPS，但代理客户端访问时连接是由 VPS 发起的；
// 把它们放进 VPS-Panel 规则组，才能让代理链路承接 Nginx → NPS → NPC 的回源。
// 只接收域名，不把服务索引中的 IP 字面量加入域名规则。
func nasProxyHostnames() []string {
	if !pluginEnabled("nas-index") {
		return nil
	}
	services, err := loadNasServices()
	if err != nil {
		log.Printf("load NAS proxy hostnames: %v", err)
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, service := range services {
		if !service.On {
			continue
		}
		u, err := url.Parse(strings.TrimSpace(service.URL))
		if err != nil {
			continue
		}
		host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
		if host == "" || net.ParseIP(host) != nil || seen[host] {
			continue
		}
		seen[host] = true
		out = append(out, host)
	}
	sort.Strings(out)
	return out
}

// buildSingBoxRules 把 iKuuu 规则集翻译成 sing-box 的 inline rule_set + route 规则。
//
// 为什么按「连续同目标」合并：sing-box 的 rule_set 内部是 OR 语义，只要同属一个
// 出站，把连续的多条规则塞进同一个 rule_set 完全等价于逐条判定，但体积小一个数量级。
// 顺序在 rule_set 之间保持原样，所以"先命中先返回"的语义不变。
//
// 返回 route 规则列表、rule_set 列表，以及第一个「域名类 + DIRECT」rule_set 的 tag
// （DNS 分流要用它把国内域名交给本地解析器）。
func buildSingBoxRules() ([]any, []any, string) {
	// 先把 GEOIP,CN 展开成内联 CIDR（mihomo 要下载 mmdb，sing-box 同理需要 geo 数据，
	// 客户端首次加载会因拉不到而失败）
	type item struct {
		kind string
		val  string
		tgt  string
	}
	var items []item
	// 与 clash 侧完全一致：iKuuu 原顺序，不重排。
	for _, r := range rulesIkuuu {
		if r[0] == "GEOIP" {
			for _, c := range inlineRules["cn_ipv4"] {
				items = append(items, item{"IP-CIDR", c, "DIRECT"})
			}
			continue
		}
		items = append(items, item{r[0], r[1], r[2]})
	}

	field := map[string]string{
		"DOMAIN-SUFFIX":  "domain_suffix",
		"DOMAIN":         "domain",
		"DOMAIN-KEYWORD": "domain_keyword",
		"IP-CIDR":        "ip_cidr",
		"IP-CIDR6":       "ip_cidr",
		"DST-PORT":       "port",
	}
	outbound := func(t string) string {
		if t == "PROXY" {
			return proxyGroupName()
		}
		return t
	}

	var ruleSets, routeRules []any
	directTag := ""
	i := 0
	seq := 0
	for i < len(items) {
		tgt := items[i].tgt
		j := i
		// 收集连续、同目标、可映射的规则
		group := map[string][]string{}
		hasDomain := false
		for j < len(items) && items[j].tgt == tgt {
			f, ok := field[items[j].kind]
			if !ok {
				j++
				continue
			}
			if f == "domain_suffix" || f == "domain" || f == "domain_keyword" {
				hasDomain = true
			}
			group[f] = append(group[f], items[j].val)
			j++
		}
		if len(group) == 0 {
			i = j
			continue
		}
		// 同一字段的多个值合成一条规则对象
		var ruleList []any
		for _, f := range []string{"domain_suffix", "domain", "domain_keyword", "ip_cidr"} {
			if vs, ok := group[f]; ok && len(vs) > 0 {
				ruleList = append(ruleList, map[string]any{f: vs})
			}
		}
		// port 必须逐个成对象：sing-box 的 port 字段只接受标量 uint16，
		// 传数组会报 "cannot unmarshal array into Go value of type uint16"（实测）。
		for _, pv := range group["port"] {
			if n, err := strconv.Atoi(strings.TrimSpace(pv)); err == nil {
				ruleList = append(ruleList, map[string]any{"port": n})
			}
		}
		tag := fmt.Sprintf("sb%d", seq)
		seq++
		ruleSets = append(ruleSets, map[string]any{
			"type": "inline", "tag": tag, "rules": ruleList,
		})
		routeRules = append(routeRules, map[string]any{
			"rule_set": tag, "outbound": outbound(tgt),
		})
		if directTag == "" && tgt == "DIRECT" && hasDomain {
			directTag = tag
		}
		i = j
	}
	return routeRules, ruleSets, directTag
}

// quoteAll 把字符串切片拼成 YAML 行内引号列表： `"a", "b"`。
func quoteAll(ss []string) string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = "\"" + s + "\""
	}
	return strings.Join(out, ", ")
}

func clashYAML(base string) string {
	var b strings.Builder
	w := func(f string, a ...any) { b.WriteString(fmt.Sprintf(f, a...)) }

	// ipv6 必须为 true：订阅里同时下发了 IPv6 节点（-v6），若内核层关掉 IPv6，
	// 这些节点连不上，双栈就成了摆设。配合下面的 tcp-concurrent（happy-eyeballs），
	// v4/v6 会并发试探，不会因为优先 v6 而拖慢国内直连。
	w("# %s — auto-generated subscription\n", brandName())
	w("mixed-port: 7890\nallow-lan: false\nmode: rule\nlog-level: info\nipv6: true\n")
	w("external-controller: 127.0.0.1:9090\nunified-delay: true\ntcp-concurrent: true\nfind-process-mode: strict\n")
	// global-client-fingerprint removed in mihomo 1.19+; set per-proxy instead

	w("profile:\n  store-selected: true\n  store-fake-ip: true\n\n")

	// DNS：redir-host（2026-10-29 回退，理由见下）。
	//
	// 之前为了规避「污染 IP 抢先命中 cn_ipv4」改成了 fake-ip，gstatic 的问题确实没了，
	// 但代价是**丢掉了解析后按 IP 判断直连的能力**：club.ugnas.com 这类不在域名表里的
	// 国内站点会直接落到 MATCH → 代理。四家机场都没这个域名的规则，iKuuu 却能判直连，
	// 靠的就是 redir-host + 519 条 cn_ipv4。
	//
	// 所以回到 iKuuu 那套：域名规则在前（覆盖 5833 条，含 937 条核心境外域名），
	// IP 规则在后兜底。域名能命中的不会被解析，只有漏网的才走 IP 判断——
	// 这样既保住 gstatic（域名规则先命中，绕开污染 IP），又能让 ugnas 这类长尾国内站点直连。
	w("dns:\n  enable: true\n  enhanced-mode: redir-host\n")
	// 只保留阿里 DoH：实测同网络下 223.5.5.5 DoH 是 0.25s，doh.pub 是 3.2s。
	// 两个一起列时 mihomo 不保证挑快的，首访常被拖到 5s。
	// 也不能用 UDP(223.5.5.5:53)：本机实测被封，且 nameserver 列表不会在
	// 第一个解析器失败后降级，会直接报 "dns resolve failed"。
	w("  nameserver:\n    - https://223.5.5.5/dns-query\n\n")

	// 账号信息卡片：每条信息做成一个"卡片节点"，塞进「📊 账号信息」组里展示。
	// 参考主流机场的写法（组内假节点，名字即信息），客户端会渲染成一排卡片。
	// 用 type: direct —— 万一误选也只是直连，不会把流量指向死地址。
	infoNames := infoCards()

	// proxies
	w("proxies:\n")
	for _, ep := range nodeEPs() {
		n := ep.Node
		w("  - name: \"%s\"\n    type: hysteria2\n    server: %s\n    port: %d\n", ep.name("HY2"), ep.Host, n.Port)
		// HY2 走 UDP，v4/v6 都通 —— 优先 v6（更稳），v6 不可用时自动回落 v4
		// 🔴 ipv4-prefer，不是 dual，也不是 ipv6-prefer。
		// 实测（本机无 IPv6）：ipv6-prefer 会先发 AAAA，报 unreachable 后直接失败不回落；
		// dual 会先试 v6 把 5s 拨号预算耗光，表现是 502/超时；
		// ipv4-prefer 先走 v4，成功即返回，纯 IPv6 环境才回落到 v6——两种机器都能用。
		w("    ip-version: %s\n", ep.ipVersion())
		w("    password: \"%s\"\n", n.Hy2Password)
		if n.ObfsType != "" {
			w("    obfs: %s\n    obfs-password: \"%s\"\n", n.ObfsType, n.Hy2Obfs)
		}
		w("    sni: %s\n    alpn: [h3]\n", n.SNI)
		// HY2 服务端是自签名证书（CN=www.apple.com 伪装）。
		// 🔴 实测：mihomo 1.19.20 的 hysteria2 适配器**不应用 ca-str**
		//   （换成 CA:TRUE 的证书也一样），仍报
		//   `x509: certificate signed by unknown authority` → 表现为"超时"。
		//   而 VLESS+REALITY 不需要服务端证书，所以只有 HY2 受影响。
		// 自签名 + 固定 IP 的场景没有真实 CA 可校验，故显式跳过校验。
		w("    skip-cert-verify: true\n")
		// 带宽声明必须接近链路真实能力。之前写 50/100 Mbps 而服务端声明 300/500，
		// Hysteria2 的 BBR 会据此放大拥塞窗口疯狂发包，实际链路吃不下就丢包重传——
		// 用户侧看到的现象是"上传远大于下载"（重传）和"时好时坏"。
		// 降到 20/50，与服务端 100/200 留出余量，先保稳再谈快。
		// 不声明带宽：交给 Hysteria2 的 BBR 自适应。
		// 声明值只是初始窗口提示，猜高了过冲丢包、猜低了直接限速，
		// 这台的链路 RTT 在 66~229ms 之间波动，静态值不可能同时适配两种情况。
	}
	for _, ep := range nodeEPs() {
		n := ep.Node
		w("  - name: \"%s\"\n    type: vless\n    server: %s\n    port: %d\n", ep.name("VLESS"), ep.Host, n.Port)
		// JP supports TCP over both families; literal endpoints keep their family.
		w("    ip-version: %s\n", ep.ipVersion())
		w("    uuid: %s\n    network: tcp\n    udp: true\n    tls: true\n", n.UUID)
		w("    flow: %s\n    servername: %s\n    client-fingerprint: %s\n", n.Flow, n.SNI, n.Fingerprint)
		w("    reality-opts:\n      public-key: %s\n      short-id: %s\n", n.RealityPub, n.ShortID)
	}

	names := func(proto string) string {
		var parts []string
		for _, ep := range nodeEPs() {
			parts = append(parts, fmt.Sprintf("\"%s\"", ep.name(proto)))
		}
		return strings.Join(parts, ", ")
	}

	chainGroups := resolvedChainGroups()
	var chainGroupNames []string
	type clashChainGroup struct {
		Name    string
		Members []string
	}
	var clashChainGroups []clashChainGroup
	for _, g := range chainGroups {
		var members []string
		for _, ep := range g.EPs {
			n := ep.Node
			if n.Hy2Password != "" {
				nm := ep.name("HY2")
				members = append(members, nm)
				w("  - name: \"%s\"\n    type: hysteria2\n    server: %s\n    port: %d\n", nm, ep.Host, n.Port)
				w("    ip-version: %s\n", ep.ipVersion())
				w("    password: \"%s\"\n", n.Hy2Password)
				if n.ObfsType != "" {
					w("    obfs: %s\n    obfs-password: \"%s\"\n", n.ObfsType, n.Hy2Obfs)
				}
				w("    sni: %s\n    alpn: [h3]\n    skip-cert-verify: true\n", n.SNI)
			}
			if n.UUID != "" {
				nm := ep.name("VLESS")
				members = append(members, nm)
				w("  - name: \"%s\"\n    type: vless\n    server: %s\n    port: %d\n", nm, ep.Host, n.Port)
				w("    ip-version: %s\n", ep.ipVersion())
				w("    uuid: %s\n    network: tcp\n    udp: true\n    tls: true\n", n.UUID)
				w("    flow: %s\n    servername: %s\n    client-fingerprint: %s\n", n.Flow, n.SNI, n.Fingerprint)
				w("    reality-opts:\n      public-key: %s\n      short-id: %s\n", n.RealityPub, n.ShortID)
			}
		}
		if len(members) > 0 {
			chainGroupNames = append(chainGroupNames, g.Name)
			clashChainGroups = append(clashChainGroups, clashChainGroup{Name: g.Name, Members: members})
		}
	}

	// 住宅 IP 代理：仅用于绕过 OpenAI 等对机房 IP 的风控
	hasRes := cfg.Residential != nil && cfg.Residential.Server != ""
	if hasRes {
		rp := cfg.Residential
		ptype := rp.Type
		if ptype == "" {
			ptype = "socks5"
		}
		w("  - name: \"%s\"\n    type: %s\n    server: %s\n    port: %d\n", rp.Name, ptype, rp.Server, rp.Port)
		if rp.Username != "" {
			w("    username: \"%s\"\n    password: \"%s\"\n", rp.Username, rp.Password)
		}
		w("    udp: true\n")
	}

	// 信息卡片节点：只用于在「📊 账号信息」组里展示，不参与任何分流。
	for _, nm := range infoNames {
		w("  - name: \"%s\"\n    type: direct\n", nm)
	}

	w("\nproxy-groups:\n")
	// 账号信息组：把流量/到期/刷新时间做成组内"卡片节点"展示（参考主流机场做法）。
	// 节点是 type: direct —— 万一误选也只是直连，不会断网。
	w("  - name: \"📊 账号信息\"\n    type: select\n    proxies: [%s]\n", quoteAll(infoNames))
	// HY2 排前：IPv4 的 TCP 到本机被阻断，只有 HY2 的 UDP 能通；VLESS 仅 v6 可用，作备用
	// 第一个成员即默认项：放 HY2 而不是 auto —— HY2 走 UDP，v4/v6 都通，
	// 而 auto 可能测速选中只能走 v6 的 VLESS，在没有 IPv6 的网络里直接不可用。
	if len(chainGroupNames) > 0 {
		w("  - name: %s\n    type: select\n    proxies: [%s, auto, %s, %s, DIRECT]\n", proxyGroupName(), names("HY2"), names("VLESS"), quoteAll(chainGroupNames))
	} else {
		w("  - name: %s\n    type: select\n    proxies: [%s, auto, %s, DIRECT]\n", proxyGroupName(), names("HY2"), names("VLESS"))
	}
	for _, g := range clashChainGroups {
		w("  - name: \"%s\"\n    type: select\n    proxies: [%s]\n", g.Name, quoteAll(g.Members))
	}
	w("  - name: auto\n    type: url-test\n    hidden: true\n    url: https://www.gstatic.com/generate_204\n    interval: 300\n    tolerance: 50\n    proxies: [%s, %s]\n", names("HY2"), names("VLESS"))
	// 🔴 分组不是越多越好：只有单台 VPS 的两个协议入口时，
	//    Google/YouTube/Netflix/Telegram 这类"按服务分流"的组最终都指向同一个节点，
	//    既没有实际分流能力，又把客户端界面塞满。故只在真正需要时建组：
	//      - OpenAI 组：仅当配置了住宅/家宽 IP 出口时才有意义（机房 IP 会被 OpenAI 风控）；
	//      - 漏网之鱼组：MATCH 的兜底目标，默认 hidden: true 保持客户端极简界面（仅显示账号信息 + 主节点组）。
	//    其余按服务分组一律不建，对应规则直接指向 PROXY。
	if hasRes {
		w("  - name: OpenAI\n    type: select\n    proxies: [\"%s\", auto, %s, %s, DIRECT]\n",
			cfg.Residential.Name, names("HY2"), names("VLESS"))
	}
	// 漏网之鱼：MATCH 指向它。默认 PROXY（境外未知站点走代理），隐藏减少界面干扰。
	w("  - name: 漏网之鱼\n    type: select\n    hidden: true\n    proxies: [%s, DIRECT]\n", proxyGroupName())
	// GLOBAL：显式声明并隐藏，避免 Mihomo 自动生成包含全部节点/信息卡片的 14 项冗余 GLOBAL 组。
	w("  - name: GLOBAL\n    type: select\n    hidden: true\n    proxies: [%s, DIRECT]\n", proxyGroupName())

	w("\nrules:\n")
	// 本机自身地址直连：客户端把本机当节点时，访问本机公网 IP 会形成
	// VPS→自己的回环（LXC 无 hairpin NAT），表现为连上即断。
	for _, cidr := range selfCIDRs() {
		if strings.Contains(cidr, ":") {
			w("  - IP-CIDR6,%s,DIRECT,no-resolve\n", cidr)
		} else {
			w("  - IP-CIDR,%s,DIRECT,no-resolve\n", cidr)
		}
	}
	// 面板域名走代理（CF 入口国内直连会被 RST）
	w("  - DOMAIN-SUFFIX,%s,%s\n", config_host(), proxyGroupName())
	// NAS 域名也必须由 VPS-Panel 承接：解析结果是 VPS 自己的公网地址，
	// 客户端直连会绕过 Nginx → NPS → NPC，导致同局域网设备无法打开 NAS 服务。
	for _, host := range nasProxyHostnames() {
		w("  - DOMAIN,%s,%s\n", host, proxyGroupName())
	}
	// 内网 / 私有地址
	w("  - IP-CIDR,127.0.0.0/8,DIRECT,no-resolve\n")
	w("  - IP-CIDR,10.0.0.0/8,DIRECT,no-resolve\n")
	w("  - IP-CIDR,172.16.0.0/12,DIRECT,no-resolve\n")
	w("  - IP-CIDR,192.168.0.0/16,DIRECT,no-resolve\n")
	//
	// 🔴 以下整段来自 iKuuu 的规则集（9815 条，顺序与内容原样保留）。
	//
	// 不再自己攒：此前是「ads + cn_domain + core-proxy + cn_ipv4 + MATCH」拼的，
	// 每改一次就引入一次回归——gstatic 被污染 IP 误判直连、ugnas 掉进代理、
	// 会员服务被误拦。iKuuu 这套规则经大量用户验证（域名 9296 + IP 519），
	// redir-host 下域名先命中、漏网的才解析成 IP 判断，两条路都通。
	//
	// 唯一改动：把它的组名映射到我们的出站——DIRECT/REJECT 原样，其余指向 proxyGroup；
	// 另外把 REJECT 整体提到最前（见下）。
	// 规则完全照搬 iKuuu，顺序与内容都不改。
	// 唯一的变换是 GEOIP,CN → 内联 CIDR：mihomo 执行 GEOIP 前必须先有 geoip.metadb，
	// 缺失时会去 GitHub 拉，大陆首次加载必然超时导致整份配置校验失败（实测）。
	// 用 cn_ipv4 的 6526 条 CIDR 表达同一含义，语义等价、零外部依赖。
	for _, r := range rulesIkuuu {
		if r[0] == "GEOIP" {
			for _, c := range inlineRules["cn_ipv4"] {
				w("  - IP-CIDR,%s,DIRECT\n", c)
			}
			continue
		}
		tgt := r[2]
		if tgt == "PROXY" {
			tgt = proxyGroupName()
		}
		if r[3] != "" {
			w("  - %s,%s,%s,%s\n", r[0], r[1], tgt, r[3])
		} else {
			w("  - %s,%s,%s\n", r[0], r[1], tgt)
		}
	}
	w("  - MATCH,漏网之鱼\n")

	return b.String()
}

// ---------------------------------------------------------------- handlers

func userInfoHeader() string {
	used, total, expire, _ := trafficInfo()
	if ledger := readTrafficState(); ledger.Period != "" {
		return fmt.Sprintf("upload=%d; download=%d; total=%d; expire=%d", ledger.PeriodUp, ledger.PeriodDown, total, expire)
	}
	return fmt.Sprintf("upload=0; download=%d; total=%d; expire=%d", used, total, expire)
}

// writeBody 在客户端支持时启用 gzip：订阅 YAML/JSON 是纯文本，压缩率约 8:1，
// 国内到国际带宽有限，压缩后 650KB -> ~80KB，大幅降低超时概率。
// writeBody 输出响应体。
//
// 必须先把 gzip 压进内存再写，而不是 gzip.NewWriter(w) 边压边发：
// 流式写没法设 Content-Length，只能靠 chunked，一旦中途出错（客户端慢、CF 边缘
// 超时、压缩写失败）响应就是半截——客户端看到"连接被重置"，CF 侧直接记 502。
// 订阅最大 4.66MB（sing-box），压完 744KB，多占这点内存换"长度确定"是划算的。
func writeBody(w http.ResponseWriter, r *http.Request, body string) {
	raw := []byte(body)
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") && len(raw) > 1024 {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		_, werr := gz.Write(raw)
		cerr := gz.Close()
		if werr == nil && cerr == nil {
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Set("Vary", "Accept-Encoding")
			w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
			w.Write(buf.Bytes())
			return
		}
		// 压缩失败就退回明文：宁可大一点，也别给客户端半截响应
		w.Header().Del("Content-Encoding")
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
	w.Write(raw)
}

func writeSub(w http.ResponseWriter, r *http.Request, body string, contentType string) {
	used, total, expire, pct := trafficInfo()
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Subscription-Userinfo", userInfoHeader())
	w.Header().Set("Profile-Update-Interval", "12")
	title := profileTitle()
	if isHY29501Profile(r.URL.Query().Get("profile")) {
		title += " · HY2 9501"
	}
	w.Header().Set("Profile-Title", "base64:"+base64.StdEncoding.EncodeToString([]byte(title)))
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("X-Traffic-Used", strconv.FormatInt(used, 10))
	w.Header().Set("X-Traffic-Total", strconv.FormatInt(total, 10))
	w.Header().Set("X-Traffic-Percent", strconv.Itoa(pct))
	w.Header().Set("X-Expire", strconv.FormatInt(expire, 10))
	// Sparkle/Mihomo uses Content-Disposition to name a newly imported
	// remote profile. Keep the RFC 5987 filename equal to the profile title;
	// the ASCII fallback is only for clients that cannot decode filename*.
	w.Header().Set("Content-Disposition", `attachment; filename="VPS-Panel"; filename*=UTF-8''`+url.PathEscape(title))
	writeBody(w, r, body)
}

// publicBase returns the externally reachable base URL for rule-set files.
// Prefers the forwarded host (Worker/Tunnel), falls back to config.
func publicBase(r *http.Request) string {
	host := r.Header.Get("X-Forwarded-Host")
	if host == "" {
		host = r.Host
	}
	if host == "" || strings.HasPrefix(host, "127.0.0.1") || strings.HasPrefix(host, "localhost") {
		return "https://" + config_host()
	}
	return "https://" + host
}

func tokenOK(r *http.Request) bool {
	if len(cfg.Tokens) == 0 {
		return true // no auth configured
	}
	got := r.URL.Query().Get("token")
	if got == "" {
		// also accept token in path: /sub/<token>
		got = strings.TrimPrefix(r.URL.Path, "/sub")
		got = strings.Trim(got, "/")
	}
	for _, t := range cfg.Tokens {
		if t != "" && subtle.ConstantTimeCompare([]byte(got), []byte(t)) == 1 {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- 登录鉴权

const sessionCookieName = "shyvps_session"
const sessionMaxAge = 7 * 24 * 3600 // 7 天

func authEnabled() bool {
	return cfg.AdminPassword != "" || len(cfg.AdminAccounts) > 0
}

func validAdminCredentials(user, password string) bool {
	if cfg.AdminPassword != "" {
		wantUser := cfg.AdminUser
		if wantUser == "" {
			wantUser = "admin"
		}
		if subtle.ConstantTimeCompare([]byte(user), []byte(wantUser)) == 1 &&
			subtle.ConstantTimeCompare([]byte(password), []byte(cfg.AdminPassword)) == 1 {
			return true
		}
	}
	for account, secret := range cfg.AdminAccounts {
		if subtle.ConstantTimeCompare([]byte(user), []byte(account)) == 1 &&
			subtle.ConstantTimeCompare([]byte(password), []byte(secret)) == 1 {
			return true
		}
	}
	return false
}

func sessionSecret() string {
	if cfg.SessionSecret != "" {
		return cfg.SessionSecret
	}
	if cfg.AdminPassword != "" {
		return cfg.AdminPassword
	}
	for _, password := range cfg.AdminAccounts {
		return password
	}
	return ""
}

// signSession 生成带过期时间的签名值：<expiry>.<hmac>
func signSession() string {
	exp := time.Now().Add(sessionMaxAge * time.Second).Unix()
	mac := hmac.New(sha256.New, []byte(sessionSecret()))
	fmt.Fprintf(mac, "%d", exp)
	return strconv.FormatInt(exp, 10) + "." + hex.EncodeToString(mac.Sum(nil))
}

// 已登出的会话令牌黑名单（内存）。subd 重启后清空——重启本身也要求重新登录。
var revokedSessions sync.Map

func revokeSession(v string) {
	if v != "" {
		revokedSessions.Store(v, struct{}{})
	}
}

func isRevoked(v string) bool {
	_, ok := revokedSessions.Load(v)
	return ok
}

func validSession(r *http.Request) bool {
	val := ""
	if c, err := r.Cookie(sessionCookieName); err == nil {
		val = c.Value
	}
	// 回退：查询参数 sk。前置的 Cloudflare Worker 只透传路径+查询串，
	// 不透传 Cookie 和请求体，所以经 CDN 访问时必须靠 URL 上的 sk。
	if val == "" {
		val = r.URL.Query().Get("sk")
	}
	if val == "" || isRevoked(val) {
		return false
	}
	i := strings.LastIndex(val, ".")
	if i <= 0 {
		return false
	}
	expStr, sig := val[:i], val[i+1:]
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	mac := hmac.New(sha256.New, []byte(sessionSecret()))
	fmt.Fprintf(mac, "%d", exp)
	want := hex.EncodeToString(mac.Sum(nil))
	return subtle.ConstantTimeCompare([]byte(sig), []byte(want)) == 1
}

func setSessionCookie(w http.ResponseWriter, r *http.Request) {
	// Secure 仅在 HTTPS 下设置：直连 IP 是 HTTP，带 Secure 的 Cookie 浏览器不会回发。
	secure := r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    signSession(),
		Path:     "/",
		MaxAge:   sessionMaxAge,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
	})
}

func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	secure := r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookieName, Value: "", Path: "/",
		MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secure,
	})
}

// requireAuth 包住需要登录的页面。
// 未登录时**直接渲染登录页（200）而不是 302**：
// 前置的 Cloudflare Worker 只把 2xx/4xx 当成功，3xx 会被判为上游故障返回 502。
func requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !authEnabled() || validSession(r) {
			next(w, r)
			return
		}
		renderRestricted(w, r)
	}
}

// renderRestricted 渲染"需要登录"页（401）。以前这里直接渲染完整看板，
// 未登录看到的是"页面正常但内容像没变"——本服务最典型的误导来源。
func renderRestricted(w http.ResponseWriter, r *http.Request) {
	next := sanitizeNext(r.URL.Path)
	body := strings.NewReplacer(
		"{{CSS}}", swissCSS,
		"{{NAV}}", renderSidenav(r.URL.Path, navSigned(r)),
		"{{PATH}}", htmlEscape(r.URL.Path),
		"{{NEXT}}", htmlEscape(next),
	).Replace(restrictedPageHTML)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store, max-age=0, must-revalidate")
	w.WriteHeader(http.StatusUnauthorized)
	io.WriteString(w, body)
}

// trafficFacts 汇总流量卡片所需数值，登录页（游客）与看板共用同一口径。
func trafficFacts() (usedGB, remainGB float64, pct int, expire string, barCls string) {
	used, total, exp, p := trafficInfo()
	usedGB = float64(used) / 1073741824
	remainGB = float64(total)/1073741824 - usedGB
	pct = p
	expire = time.Unix(exp, 0).Format("2006-01-02")
	// 颜色只表达状态：<60% 中性，60–79% 警告，≥80% 危险
	switch {
	case pct >= 80:
		barCls = "bad"
	case pct >= 60:
		barCls = "warn"
	}
	return
}

func primaryHost() string {
	if strings.TrimSpace(cfg.PublicIPv4) != "" {
		return strings.TrimSpace(cfg.PublicIPv4)
	}
	if len(cfg.Nodes) > 0 && cfg.Nodes[0].Host != "" {
		return cfg.Nodes[0].Host
	}
	return "127.0.0.1"
}

// directHost 返回"IP 直连入口"用的主机部分（含 IPv6 需要的方括号）。
// 配了 public_ipv6 就用它——本线路 IPv4 全端口被阻断，拿 IPv4 拼出来的直连地址
// 客户端只会看到 ETIMEDOUT。没配才退回 IPv4。
func directHost() string {
	if v6 := strings.TrimSpace(cfg.PublicIPv6); v6 != "" {
		return "[" + strings.Trim(v6, "[]") + "]"
	}
	return primaryHost()
}

// 看板一律按北京时间显示。采集脚本写的是 UTC（date -u），这里统一换算成 UTC+8，
// 避免"时间到底是 UTC 还是本地"还要用户自己心算。
var bjLoc = time.FixedZone("CST", 8*3600)

// sparkJS 柱状图悬停脚本，由 dash.html / speed.html 内联引用。
var sparkJS = `/* 柱状图悬停提示：首页与 /speed 共用。
 *
 * 为什么不用原生 title：浏览器有 1~2 秒延迟，拖动时不跟手。
 * 这里自绘，pointerover 立即出现。
 *
 * 约定：容器 .spark，柱子 i[data-v]，提示 .spark-tip。
 *   data-t 时间、data-v 数值、data-h 高度百分比（防空柱无提示）
 */
(function () {
  function init(box) {
    var tip = box.querySelector('.spark-tip');
    if (!tip) return;

    function show(bar) {
      var t = bar.getAttribute('data-t') || '';
      var v = bar.getAttribute('data-v') || '0';
      tip.textContent = t + ' · ' + v + ' Mbps';
      tip.hidden = false;

      // 提示条按容器宽度夹住，避免窄屏顶出视口造成横向滚动
      var bb = bar.getBoundingClientRect();
      var pb = box.getBoundingClientRect();
      var x = bb.left - pb.left + bb.width / 2;
      var half = tip.offsetWidth / 2;
      if (half * 2 > pb.width) {
        // 提示比容器还宽：直接居中
        x = pb.width / 2;
      } else {
        x = Math.max(half + 1, Math.min(x, pb.width - half - 1));
      }
      tip.style.left = x + 'px';
      bar.classList.add('on');
    }

    function hide() {
      tip.hidden = true;
      var on = box.querySelectorAll('i.on');
      for (var i = 0; i < on.length; i++) on[i].classList.remove('on');
    }

    box.addEventListener('pointerover', function (e) {
      var bar = e.target.closest ? e.target.closest('i[data-v]') : null;
      if (bar && box.contains(bar)) show(bar);
    });
    box.addEventListener('pointerout', function (e) {
      var bar = e.target.closest ? e.target.closest('i[data-v]') : null;
      if (bar) hide();
    });
    // 触屏：点一下也能看
    box.addEventListener('click', function (e) {
      var bar = e.target.closest ? e.target.closest('i[data-v]') : null;
      if (bar) show(bar);
    });
  }

  function boot() {
    var boxes = document.querySelectorAll('.spark');
    for (var i = 0; i < boxes.length; i++) init(boxes[i]);
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', boot);
  } else {
    boot();
  }
})();
`

// chartJS 六序列对比图：一张 SVG 里上下两个面板，共享同一条时间轴。
//
//	上 = 带宽（国内上下行 + 国际上下行，线性 Mbps，下行铺淡面积）
//	下 = 延迟（国内 + 国际，对数 ms）
//
// 为什么分带而不是叠成一张：带宽 0~2000 Mbps 与延迟 2~2000 ms 跨三个数量级，
// 硬塞进同一坐标系必然互相压平——线性轴会被延迟尖峰拉爆刻度、把带宽压成贴底
// 直线；早先试过 P95 定轴 + 顶部截断，结果是一串方波平顶。分带后两组各有合适
// 的纵轴，又共用时间轴，"国内 vs 国际"的差距仍然一眼可比。
//
// 数据由后端序列化成 JSON 放在 <script type="application/json" id="sp-chart">，
// 这里只负责把它画出来。
var chartJS = `/* 六序列对比图（首页带宽区块与 /speed 共用） */
(function () {
  var NS = 'http://www.w3.org/2000/svg';

  // 轴上限取"好看的整数"，避免出现 137.4 这种刻度
  function niceMax(v) {
    if (!(v > 0)) return 1;
    var p = Math.pow(10, Math.floor(Math.log(v) / Math.LN10));
    var cands = [1, 1.2, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10];
    for (var i = 0; i < cands.length; i++) {
      if (cands[i] * p >= v) return cands[i] * p;
    }
    return 10 * p;
  }

  function fmt(v) {
    if (!(v > 0)) return '—';
    if (v >= 100) return String(Math.round(v));
    if (v >= 10) return v.toFixed(1);
    return v.toFixed(2);
  }

  // 延迟偶尔有 1~2 秒尖峰（首包慢/重传），国际常年 3~5ms、国内 40~150ms，
  // 跨两个数量级，线性轴必被尖峰拉爆 → 对数轴。
  // 档位从 2 起：上限取到 1 会让 Math.log(1)=0 变成除零。
  var MS_TICKS = [1, 2, 5, 10, 20, 50, 100, 200, 500, 1000, 2000];

  function msMaxOf(v) {
    if (!(v > 0)) return 10;
    for (var i = 1; i < MS_TICKS.length; i++) if (MS_TICKS[i] >= v) return MS_TICKS[i];
    return MS_TICKS[MS_TICKS.length - 1];
  }

  // 延迟轴的对数网格：在对数刻度上等距取 5 个位置，各吸附到最接近的 1/2/5 档。
  // 这样横线在画布上真正等距，中间那条也真的落在正中间——直接按档位抽样会得到
  // 1/10/100/1000/2000，中间那条会飘到 60% 高度，看着就别扭。
  function snap125(v) {
    var best = MS_TICKS[0], bd = 1e9;
    for (var i = 0; i < MS_TICKS.length; i++) {
      var d = Math.abs(Math.log(MS_TICKS[i]) - Math.log(v));
      if (d < bd) { bd = d; best = MS_TICKS[i]; }
    }
    return best;
  }

  function msAxisRows(max) {
    var rows = [], seen = {};
    for (var i = 0; i < 5; i++) {
      var v = snap125(Math.pow(max, i / 4));
      if (seen[v]) continue;
      seen[v] = 1;
      rows.push(v);
    }
    var mid = rows[Math.floor((rows.length - 1) / 2)];
    return rows.map(function (v) {
      return {
        at: Math.log(Math.max(v, 1)) / Math.log(max),
        text: String(v),
        quiet: (v === rows[0] || v === mid || v === rows[rows.length - 1]) ? 0 : 1,
        zero: v === rows[0] ? 1 : 0
      };
    });
  }

  // style 走 CSS 声明才能用 var(--ink-3)：
  // presentation attribute（setAttribute('fill','var(..)')）不解析 var()。
  function el(tag, attrs, style) {
    var e = document.createElementNS(NS, tag);
    if (attrs) for (var k in attrs) {
      if (attrs.hasOwnProperty(k)) e.setAttribute(k, attrs[k]);
    }
    if (style) for (var s in style) {
      if (style.hasOwnProperty(s)) e.style[s] = style[s];
    }
    return e;
  }

  // 把一条序列切成"连续有值"的段：0 表示该时刻没测到，
  // 断线而不是连到下一次采样，否则会凭空出现一段上升斜坡。
  function segments(v, n) {
    var out = [], cur = null;
    for (var i = 0; i < n; i++) {
      if (!(v[i] > 0)) { if (cur) { out.push(cur); cur = null; } continue; }
      if (!cur) cur = [];
      cur.push(i);
    }
    if (cur) out.push(cur);
    return out;
  }

  function mount(box) {
    var node = document.getElementById('sp-chart');
    var doc = null;
    if (node) { try { doc = JSON.parse(node.textContent); } catch (e) { doc = null; } }
    if (!doc || !doc.series || !doc.series.length || !doc.labels || !doc.labels.length) {
      box.innerHTML = '<div class="chart-empty">暂无数据，等待下一轮采集</div>';
      return;
    }

    var hidden = {};   // 图例开关状态，重绘时保留

    function build() {
      var labels = doc.labels, series = doc.series, n = labels.length;
      var H = parseInt(box.getAttribute('data-h'), 10) || 260;
      var W = Math.max(240, box.clientWidth || 680);
      var narrow = W < 620;   // 首页带宽区块只有 ~570px，5 个时间标签在那里会挤

      var visBw = series.filter(function (s) { return s.ax === 0 && !hidden[s.k]; });
      var visMs = series.filter(function (s) { return s.ax === 1 && !hidden[s.k]; });

      // ---- 图例：按"带宽 / 延迟"分组，单位写在组名后面。两组量纲不同，混排会让
      // 人误以为能横向比数值；单位放这里也就不必再挤在左轴上压刻度。
      // 色块实心=铺了面积的下行，空心=纯线的上行，和线上的画法一一对应。
      var legend = document.createElement('div');
      legend.className = 'chart-legend';
      var groups = [
        { n: '带宽', u: 'Mbps', ax: 0 },
        { n: '延迟', u: 'ms', ax: 1 }
      ], drawn = 0;
      groups.forEach(function (grp) {
        var members = series.filter(function (s) { return s.ax === grp.ax; });
        if (!members.length) return;
        // 这里是 HTML 上下文，不能用 el()（它建的是 SVG 元素，
        // width/height/background 这些 CSS 在 SVG 元素上不生效，分隔线会消失）
        if (drawn++ > 0) {
          var sep = document.createElement('span');
          sep.className = 'chart-legend-sep';
          legend.appendChild(sep);
        }
        var tag = document.createElement('span');
        tag.className = 'chart-legend-tag';
        tag.textContent = grp.n + ' · ' + grp.u;
        legend.appendChild(tag);
        members.forEach(function (s) {
          var b = document.createElement('button');
          b.type = 'button';
          b.setAttribute('aria-pressed', hidden[s.k] ? 'false' : 'true');
          var i = document.createElement('i');
          i.style.border = '1.5px solid ' + s.c;
          i.style.background = s.fill ? s.c : 'transparent';
          b.appendChild(i);
          b.appendChild(document.createTextNode(s.n));
          b.addEventListener('click', function () {
            hidden[s.k] = !hidden[s.k];
            build();
          });
          legend.appendChild(b);
        });
      });

      // 右侧不再画轴（原来的 12 档对数刻度全挤在那里），只留呼吸位
      var padL = narrow ? 30 : 36;
      var padR = narrow ? 8 : 12;
      var padT = 4, padB = 8;   // padB 要给最后一档刻度的文字基线和左轴标签留位置
      var iw = Math.max(10, W - padL - padR);

      box.innerHTML = '';
      box.appendChild(legend);
      if (!visBw.length && !visMs.length) {
        var ph = document.createElement('div');
        ph.className = 'chart-empty';
        ph.textContent = '所有序列已隐藏，点上方图例恢复';
        box.appendChild(ph);
        return;
      }

      var plot = document.createElement('div');
      plot.className = 'chart-plot';
      var svg = el('svg', { width: W, height: H, viewBox: '0 0 ' + W + ' ' + H });
      plot.appendChild(svg);
      var tip = document.createElement('div');
      tip.className = 'chart-tip';
      tip.hidden = true;
      plot.appendChild(tip);

      // X 轴标签用 DOM 画（比 SVG text 更好对付窄屏），左右 padding 对齐绘图区，
      // 这样三个刻度正好落在 i=0 / mid / n-1 上。
      var xaxis = document.createElement('div');
      xaxis.className = 'chart-x';
      xaxis.style.paddingLeft = padL + 'px';
      xaxis.style.paddingRight = padR + 'px';
      // 宽屏标 5 个时间点（space-between 等分，正好对上 i=0/¼/½/¾/n-1），
      // 窄屏退回 3 个，否则标签会叠在一起
      var xs = narrow
        ? [0, Math.floor((n - 1) / 2), n - 1]
        : [0, Math.round((n - 1) * 0.25), Math.floor((n - 1) / 2),
           Math.round((n - 1) * 0.75), n - 1];
      xs.forEach(function (i) {
        var sp = document.createElement('span');
        sp.textContent = labels[i] || '';
        xaxis.appendChild(sp);
      });
      box.appendChild(plot);
      box.appendChild(xaxis);

      // 轴范围只按"当前可见"的序列算：关掉国际两条后国内曲线自动放大
      var bwRaw = 0, msRaw = 0;
      visBw.forEach(function (s) { for (var i = 0; i < n; i++) if (s.v[i] > bwRaw) bwRaw = s.v[i]; });
      visMs.forEach(function (s) { for (var i = 0; i < n; i++) if (s.v[i] > msRaw) msRaw = s.v[i]; });
      var bwMax = niceMax(bwRaw);
      var msMax = msMaxOf(msRaw);

      // 两带高度：带宽是主角给 62%，延迟 38%；只剩一组时那一组占满
      var AH = Math.max(40, H - padT - padB);
      var LBL = 8;   // 每带顶部给顶端刻度留的基线空间（单位已并进图例，不用再留一行）
      var gap = (visBw.length && visMs.length) ? 28 : 0;    // 两带间距
      var h1 = visBw.length ? (visMs.length ? (AH - gap) * 0.62 : AH) : 0;
      var h2 = visMs.length ? (visBw.length ? (AH - gap) * 0.38 : AH) : 0;

      var top1 = padT, top2 = padT + h1 + gap;
      var p1 = { t: top1 + LBL, b: top1 + h1 };
      var p2 = { t: top2 + LBL, b: top2 + h2 };

      var X = function (i) { return n === 1 ? padL + iw / 2 : padL + iw * i / (n - 1); };
      var Yb = function (v) {
        var t = (v > 0 ? v : 0) / bwMax;
        if (t > 1) t = 1;
        return p1.b - (p1.b - p1.t) * t;
      };
      var Ym = function (v) {
        var t = Math.log(Math.max(v > 0 ? v : 1, 1)) / Math.log(msMax);
        if (t > 1) t = 1;
        if (t < 0) t = 0;
        return p2.b - (p2.b - p2.t) * t;
      };

      var g = el('g', {});

      // 每带三条横线（顶/中/基线），基线稍深充当零点；数值右对齐在轴外，不压线。
      // 单位不在这里标：它和顶端刻度只差一行字高，挤在一起反而读不清，
      // 已经并进图例的组名里（"带宽 · Mbps"）。
      function bandAxis(p, rows) {
        rows.forEach(function (r) {
          var y = p.b - (p.b - p.t) * r.at;
          g.appendChild(el('line', { x1: padL, y1: y, x2: padL + iw, y2: y },
            { stroke: r.zero ? 'var(--line-strong)' : 'var(--line-soft)',
              strokeWidth: 1, opacity: r.zero ? 1 : 0.8 }));
          if (r.quiet) return;
          var lb = el('text', { x: padL - 7, y: y + 3.4, textAnchor: 'end' },
            { fill: 'var(--ink-3)', fontSize: '10px' });
          lb.textContent = r.text;
          g.appendChild(lb);
        });
      }

      if (visBw.length) {
        bandAxis(p1, [
          { at: 1, text: fmt(bwMax) },
          { at: 0.5, text: fmt(bwMax / 2) },
          { at: 0, text: '0', zero: 1 }
        ]);
      }
      if (visMs.length) {
        bandAxis(p2, msAxisRows(msMax));
      }
      // 两带之间不再画分隔线：带宽的 0 线和延迟的顶端刻度本身就是"换量纲"的分界，
      // 中间再夹一条发丝线会让三条线挤在 10px 内，反而糊成一团。
      //
      // 面积层单独一个 g，保证先铺底再画线；面积只给"下行"，
      // 上下行靠"有面积 / 无面积"区分，比靠颜色深浅更抗色弱。
      var gFill = el('g', {}), gLine = el('g', {});
      g.appendChild(gFill);
      g.appendChild(gLine);

      function draw(s) {
        if (hidden[s.k]) return;
        var yOf = s.ax === 0 ? Yb : Ym;
        var base = s.ax === 0 ? p1.b : p2.b;
        segments(s.v, n).forEach(function (seg) {
          var d = '';
          for (var k = 0; k < seg.length; k++) {
            d += (k ? 'L' : 'M') + X(seg[k]).toFixed(1) + ' ' + yOf(s.v[seg[k]]).toFixed(1);
          }
          if (s.fill && seg.length > 1) {
            var a = 'M' + X(seg[0]).toFixed(1) + ' ' + base.toFixed(1);
            for (var j = 0; j < seg.length; j++) {
              a += 'L' + X(seg[j]).toFixed(1) + ' ' + yOf(s.v[seg[j]]).toFixed(1);
            }
            a += 'L' + X(seg[seg.length - 1]).toFixed(1) + ' ' + base.toFixed(1) + 'Z';
            gFill.appendChild(el('path', { d: a },
              { fill: s.c, fillOpacity: 0.10, stroke: 'none' }));
          }
          // 带宽面板里没铺面积的两条就是上行，再叠一层虚线：上下行数值常常贴得
          // 很近，只靠同色系深浅会看混。延迟面板只有两条线，实线就够。
          var p = el('path', { d: d },
            { fill: 'none', stroke: s.c, strokeWidth: s.fill ? 1.9 : 1.5,
              strokeLinejoin: 'round', strokeLinecap: 'round' });
          if (s.ax === 0 && !s.fill) p.setAttribute('stroke-dasharray', '4 3');
          gLine.appendChild(p);
        });
      }
      series.forEach(draw);
      // 十字线贯穿两带：既然共用一条时间轴，就让它读起来是同一张图
      var cy0 = visBw.length ? p1.t : p2.t;
      var cy1 = visMs.length ? p2.b : p1.b;
      var cursor = el('line', { x1: padL, x2: padL, y1: cy0, y2: cy1 },
        { stroke: 'var(--ink-3)', strokeWidth: 1, opacity: 0 });
      g.appendChild(cursor);
      var dots = el('g', {});
      g.appendChild(dots);
      svg.appendChild(g);

      function hide() { tip.hidden = true; cursor.style.opacity = 0; dots.innerHTML = ''; }

      svg.addEventListener('pointermove', function (ev) {
        var r = svg.getBoundingClientRect();
        var step = iw / Math.max(1, n - 1);
        var i = Math.round(((ev.clientX - r.left) - padL) / step);
        i = Math.max(0, Math.min(n - 1, i));
        var cx = X(i);

        cursor.setAttribute('x1', cx);
        cursor.setAttribute('x2', cx);
        cursor.style.opacity = 0.5;

        dots.innerHTML = '';
        tip.innerHTML = '';
        var hd = document.createElement('b');
        hd.textContent = labels[i] || '';
        tip.appendChild(hd);

        [{ n: '带宽', ax: 0, u: 'Mbps' }, { n: '延迟', ax: 1, u: 'ms' }].forEach(function (grp) {
          var rows = series.filter(function (s) {
            return s.ax === grp.ax && !hidden[s.k] && s.v[i] > 0;
          });
          if (!rows.length) return;
          var gh = document.createElement('div');
          gh.className = 'chart-tip-grp';
          gh.textContent = grp.n + ' · ' + grp.u;
          tip.appendChild(gh);
          rows.forEach(function (s) {
            var yOf = s.ax === 0 ? Yb : Ym;
            dots.appendChild(el('circle', { cx: cx, cy: yOf(s.v[i]), r: 3.2 },
              { fill: s.c, stroke: 'var(--bg)', strokeWidth: 1.4 }));
            var row = document.createElement('span');
            var nm = document.createElement('em');
            nm.textContent = s.n;
            var val = document.createElement('i');
            val.textContent = fmt(s.v[i]);
            row.appendChild(nm);
            row.appendChild(val);
            tip.appendChild(row);
          });
        });

        tip.hidden = false;
        // 横向避让：卡片整体甩到鼠标的另一侧，不压住刚高亮的那一列数据。
        // 纵向固定贴顶，跟着鼠标上下跳会让人眼花。
        var tw = tip.offsetWidth;
        var side = cx > plot.clientWidth / 2 ? -1 : 1;
        var left = cx + side * (tw / 2 + 18);
        left = Math.max(tw / 2 + 2, Math.min(left, plot.clientWidth - tw / 2 - 2));
        tip.style.left = left + 'px';
        tip.style.top = '2px';
      });
      svg.addEventListener('pointerleave', hide);
    }

    build();
    var timer = null;
    window.addEventListener('resize', function () {
      if (timer) clearTimeout(timer);
      timer = setTimeout(build, 180);
    });
  }

  function boot() {
    var boxes = document.querySelectorAll('.chart[data-chart]');
    for (var i = 0; i < boxes.length; i++) mount(boxes[i]);
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', boot);
  } else {
    boot();
  }
})();
`

// humanTS 把采集脚本写入的 RFC3339 时间转成北京时间（如 10-21 10:30）。
func humanTS(s string) string {
	if s == "" {
		return "等待采集"
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.In(bjLoc).Format("01-02 15:04")
	}
	return s
}

// subscribeToken 取当前生效的订阅 token（与 subURLs 同源）。
func subscribeToken() string {
	if len(cfg.Tokens) > 0 {
		return cfg.Tokens[0]
	}
	return ""
}

// 下载格式显式指定；节点业务仍连接配置中的 VPS 地址与端口。
func manualDownloadURL(target string) string {
	q := url.Values{"token": {subscribeToken()}}
	if target != "" {
		q.Set("target", target)
	}
	return "https://" + config_host() + "/sub?" + q.Encode()
}

// 与默认订阅共用节点生成器，避免网页上的离线副本过时。
// 仅从登录态模板插入；Base64 是编码，不是加密。
func manualSubscriptionHTML() string {
	links := strings.Join(allLinks(), "\n")
	encoded := base64.StdEncoding.EncodeToString([]byte(links))
	return `<details class="manual-subscription"><summary>手动导入与订阅内容</summary>
<div class="manual-subscription-body"><p>无法拉取订阅时，可用上方坚果云镜像，或复制节点导入。下载配置与代理业务是两条链路。</p>
<div class="manual-import-actions"><a class="btn quiet" href="` + html.EscapeString(manualDownloadURL("clash")) + `">下载 Clash YAML</a><a class="btn quiet" href="` + html.EscapeString(manualDownloadURL("singbox")) + `">下载 sing-box JSON</a></div>
<label for="manual-subscription-content">当前 Base64 节点清单</label><textarea id="manual-subscription-content" readonly rows="5" spellcheck="false" autocomplete="off">` + encoded + `</textarea>
<div class="manual-import-actions"><button class="btn quiet" type="button" data-copy="` + encoded + `">复制 Base64<span class="copy-hint">复制</span></button><button class="btn quiet" type="button" data-copy="` + html.EscapeString(links) + `">复制节点链接<span class="copy-hint">复制</span></button></div>
<ol><li>Clash／mihomo：将下载的 YAML 导入为本地配置。</li><li>sing-box：将下载的 JSON 导入或粘贴到本地配置。</li><li>v2rayN：复制节点链接，再选“配置项 → 从剪贴板导入分享链接”。Shadowrocket 可用上方引导节点二维码导入 HY2。</li></ol>
<p class="manual-import-note">Base64 只是节点清单，不包含完整分流规则。手动文件和节点不会自动更新；需要更新时，使用上方订阅地址或坚果云镜像。导入成功不等于节点可连接，更换下载入口不会修复节点握手超时。</p><p class="copy-status" role="status" aria-live="polite"></p></div></details>`
}

// resetNote 返回"下次流量重置"的说明。
// 探针账本里的 reset_day 是每月重置日；按 1 号重置也兼容（默认取 1）。
func resetNote() string {
	day := readTrafficState().ResetDay
	if day <= 0 || day > 28 {
		day = 1
	}
	now := time.Now()
	next := time.Date(now.Year(), now.Month(), day, 0, 0, 0, 0, now.Location())
	if !next.After(now) {
		next = next.AddDate(0, 1, 0)
	}
	return next.Format("01-02") + " 重置"
}

// subURLs 返回订阅卡上要展示的全部入口。
// direct 是走 IPv6 的 IP 直连（配了 public_ipv6 时），directV4 是走 IPv4 的直连；
// 没配 IPv6 时 direct 回退为 IPv4，directV4 留空。
func subURLs() (direct, directV4, host, clash, singbox, v2ray string) {
	token := ""
	if len(cfg.Tokens) > 0 {
		token = cfg.Tokens[0]
	}
	q := "/sub?token=" + url.QueryEscape(token)
	host = publicHTTPSURL(config_host()) + q
	lp := subdListenPort()
	if v6 := strings.Trim(strings.TrimSpace(cfg.PublicIPv6), "[]"); v6 != "" {
		direct = "http://[" + v6 + "]:" + lp + q
		directV4 = "http://" + primaryHost() + ":" + lp + q
	} else {
		direct = "http://" + primaryHost() + ":" + lp + q
	}
	clash = host + "&target=clash"
	singbox = host + "&target=singbox"
	v2ray = host + "&target=v2ray"
	return
}

// domainSubURL 域名版订阅入口：经 nginx（apex 443）转发到 subd:9506。
// 给走不通 IP:9506 的客户端兜底用；IP 直连仍是首选。
// domainSubURL 域名版订阅入口。
//
// 🔴 必须带 :9506 端口，不能用 https://example.com/sub（443）。
//
//	订阅统一经 nginx 的 HTTPS 443 无端口入口提供；9506 仅作为本机回源监听。
func domainSubURL() string {
	token := ""
	if len(cfg.Tokens) > 0 {
		token = cfg.Tokens[0]
	}
	if base := strings.TrimRight(strings.TrimSpace(cfg.DirectSubBase), "/"); base != "" {
		return base + "/sub?token=" + url.QueryEscape(token)
	}
	h := strings.TrimSpace(cfg.DirectSubHost)
	if h == "" {
		h = strings.TrimSpace(cfg.NodeDomain)
	}
	if h == "" {
		h = config_host()
	}
	return "https://" + h + "/sub?token=" + url.QueryEscape(token)
}

// maskToken 把 ?token=xxx 里的值换成等长的 *，用于游客态展示：
// 结构（主机、端口、路径）照常可见，只把凭据遮住。
func maskToken(u string) string {
	i := strings.Index(u, "token=")
	if i < 0 {
		return u
	}
	start := i + len("token=")
	end := start
	for end < len(u) && u[end] != '&' {
		end++
	}
	return u[:start] + strings.Repeat("*", end-start) + u[end:]
}

// loginPage 渲染「游客态看板」：流量、测速、解锁、分流、运行状态全都在，
// 只有订阅地址换成登录卡。这样游客看到的信息量与登录态一致，只是少了订阅链接。
func loginPage(w http.ResponseWriter, r *http.Request, errMsg string) {
	renderDashboard(w, r, errMsg)
}

// sanitizeNext 规范化「登录成功后回哪里」。
// 三件事必须拦下，否则会出现"退出后再登录卡在游客页、反复登出"：
//  1. 目标是 /login、/logout、/vpn/logout —— 登录成功又会立刻登出，形成死循环；
//  2. 目标串里还带着 sk= —— 旧会话会被拼在新会话前面，而 Query().Get("sk")
//     只取第一个，取到的永远是已作废的旧串，validSession 必然失败，
//     表现就是"密码没错、却一直停在游客页"；
//  3. 绝对地址 / 协议相对地址（//host）—— 开放重定向。
func sanitizeNext(raw string) string {
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return "/"
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "/"
	}
	p := u.Path
	// 只拦"登录/登出"本身：指向它们会导致登录成功后立刻登出（死循环）。
	// 其它页面（/nps /nas /settings …）必须原样保留，否则登录后永远回首页 ——
	// 曾经把这几页也加进来，表现为"点 /nas 登录完却跳到 ?sk=… 的首页"。
	for _, bad := range []string{"/login", "/logout"} {
		if p == bad || strings.HasPrefix(p, bad+"/") {
			return "/"
		}
	}
	q := u.Query()
	q.Del("sk")
	if enc := q.Encode(); enc != "" {
		return p + "?" + enc
	}
	return p
}

// 登录态专属：订阅地址区块（放右栏）。游客看不到真 token，由 maskToken 打星。
const subSectionHTML = `
<div class="subscription-grid"><div><div class="subscription-rows">
<div class="sub-row"><span class="sub-label">① 域名双栈 <small>直连</small></span><code class="copy-field" data-copy="{{SUB_DOMAIN}}" role="button" tabindex="0"><span class="txt">{{SUB_DOMAIN}}</span><span class="copy-hint">复制</span></code></div>
<div class="sub-row"><span class="sub-label">② Cloudflare</span><code class="copy-field" data-copy="{{SUB_HOST}}" role="button" tabindex="0"><span class="txt">{{SUB_HOST}}</span><span class="copy-hint">复制</span></code></div>
<div class="sub-row"><span class="sub-label">③ IPv4 直连</span><code class="copy-field" data-copy="{{SUB_V4}}" role="button" tabindex="0"><span class="txt">{{SUB_V4}}</span><span class="copy-hint">复制</span></code></div>
<div class="sub-row"><span class="sub-label">④ IPv6 直连</span><code class="copy-field" data-copy="{{SUB_DIRECT}}" role="button" tabindex="0"><span class="txt">{{SUB_DIRECT}}</span><span class="copy-hint">复制</span></code></div>
<div class="sub-row"><span class="sub-label">⑤ 坚果云 · Clash</span><span class="mirror-actions"><a href="{{WD_CLASH}}" rel="noreferrer">下载配置</a><button type="button" data-copy="{{WD_CLASH}}">复制地址</button></span></div>
<div class="sub-row"><span class="sub-label">⑥ 坚果云 · sing-box</span><span class="mirror-actions"><a href="{{WD_SINGBOX}}" rel="noreferrer">下载配置</a><button type="button" data-copy="{{WD_SINGBOX}}">复制地址</button></span></div>
</div><div class="subscription-actions"><a class="btn" href="{{SUB_CLASH}}">下载 Clash 配置</a><a class="btn quiet" href="clash://install-config?url={{IMPORT_CLASH}}">一键导入</a><details class="other-formats"><summary>其他格式</summary><div><a href="{{SUB_SINGBOX}}">下载 sing-box</a><a href="{{SUB_V2RAY}}">下载 v2rayN</a><a href="sing-box://import-remote-profile?url={{IMPORT_SINGBOX}}">导入 sing-box</a></div></details></div></div>
{{PROXY_ACCESS}}
<div class="subscription-qr"><div class="qr-item"><div class="qr-title">订阅二维码</div><div class="box qrbox" data-url="{{QR_URL}}"></div><div class="cap">扫码导入订阅</div></div></div>{{MANUAL_SUBSCRIPTION}}</div>`

func proxyAccessHTML() string {
	mp := mixedProxyPort()
	httpsPort := cfg.HTTPSProxyPort
	if httpsPort <= 0 {
		httpsPort = 9507
	}
	if strings.TrimSpace(cfg.ProxyUsername) == "" || strings.TrimSpace(cfg.ProxyPassword) == "" {
		return fmt.Sprintf(`<section class="proxy-access"><div class="section-head"><h3>代理接入</h3></div><p class="h-sub">%d / %d 的认证信息尚未写入面板配置。</p></section>`, mp, httpsPort)
	}
	host := html.EscapeString(config_host())
	user := html.EscapeString(cfg.ProxyUsername)
	pass := html.EscapeString(cfg.ProxyPassword)
	mpStr := strconv.Itoa(mp)
	httpEndpoint := html.EscapeString(config_host() + ":" + mpStr)
	httpsEndpoint := html.EscapeString(config_host() + ":" + strconv.Itoa(httpsPort))
	return fmt.Sprintf(`<section class="proxy-access" aria-label="代理接入方式">
<div class="section-head"><h3>代理接入</h3><span class="h-sub">独立代理端口</span></div>
<p class="h-sub proxy-access-note">订阅地址用于导入节点；下面三项用于把电脑、浏览器或其他软件直接设置为代理。域名同时有 IPv4 / IPv6。</p>
<div class="tbl-wrap proxy-access-table-wrap"><table class="tbl proxy-access-table">
<thead><tr><th>类型</th><th>地址</th><th>设置</th></tr></thead>
<tbody>
<tr><td>SOCKS5</td><td class="mono">%s</td><td>端口 %d · SOCKS5</td></tr>
<tr><td>HTTP</td><td class="mono">%s</td><td>端口 %d · HTTP / CONNECT</td></tr>
<tr><td>HTTPS</td><td class="mono">%s</td><td>端口 %d · TLS 加密 HTTP / CONNECT</td></tr>
</tbody></table></div>
<div class="proxy-credentials">
<div><span class="sub-label">用户名</span><code class="copy-field" data-copy="%s" role="button" tabindex="0"><span class="txt">%s</span><span class="copy-hint">复制</span></code></div>
<div><span class="sub-label">密码</span><code class="copy-field" data-copy="%s" role="button" tabindex="0"><span class="txt">%s</span><span class="copy-hint">复制</span></code></div>
</div>
<p class="h-sub proxy-access-help"><b>使用方式：</b>在软件的代理设置中填写服务器、端口、用户名和密码。访问 HTTPS 网站时，HTTP %d 使用 CONNECT；如果软件要求“HTTPS 代理”或 TLS 代理，选择 HTTPS 并使用 %s。Sparkle / Clash / sing-box 仍建议使用上面的订阅导入。</p>
</section>`, host+":"+mpStr, mp, httpEndpoint, mp, httpsEndpoint, httpsPort, user, user, pass, pass, mp, host+":"+strconv.Itoa(httpsPort))
}

// subV4ItemHTML 是订阅卡里的「IPv4 直连」项。
// 只有配了 public_ipv6 才单独出现——否则它和 IPv6 那条是同一个地址，纯属重复。
// 因此整块由渲染时决定插不插，模板里只留一个 {{SUB_V4_ITEM}} 占位。
const subV4ItemHTML = `
      <div class="sub-item">
        <div class="k"><span>③ IPv4 直连</span></div>
        <code class="v copyable" data-copy="{{SUB_V4}}" role="button" tabindex="0"
              title="点击复制"><span class="txt">{{SUB_V4}}</span><span class="copy-hint">复制</span></code>
      </div>
`

// guideBlockHTML 是"引导节点"区块：一条 hysteria2:// 链接 + 二维码。
//
// 用途：IP 直连被阻断、订阅（HTTP/TCP）拉不下来时，单节点链接是**手动输入**的、
// 不经过任何网络请求，所以能离线导入；节点网络可达时再连接、更新完整订阅。
// 离线导入不能修复运营商到节点的链路。
// 只在登录态渲染——链接里含 HY2 密码，不能出现在游客页。
const guideBlockHTML = `
      <div class="qr-item">
        <div class="qr-title">引导节点</div>
        <div class="box qrbox" data-url="{{GUIDE_LINK}}"></div>
        <div class="cap"><button class="cp lnk" type="button" data-copy="{{GUIDE_LINK}}">复制节点</button></div>
      </div>
`

// 游客态：同一位置放登录卡，并展示被打码的订阅地址（结构可见、凭据不可用）
const loginSectionHTML = `
    <div class="side-cap">
      <h2>订阅与登录</h2>
      <span class="h-sub">订阅地址登录后可用</span>

      <div class="masked-note">
        <span>token 已打码。登录后替换为真实值，并出现二维码、一键导入与下载。</span>
      </div>

      <div class="sub-item">
        <div class="k"><span>直连入口</span></div>
        <code class="v">{{SUB_DIRECT}}</code>
      </div>
      <div class="sub-item">
        <div class="k"><span>经 Cloudflare</span></div>
        <code class="v">{{SUB_HOST}}</code>
      </div>

      {{ERROR}}
      <form method="post" action="/login" class="panel flat" style="margin-top:var(--s4)">
        <input type="hidden" name="next" value="{{NEXT}}">
        <div class="field">
          <label for="uid">账号</label>
          <input type="text" id="uid" name="username" autocomplete="username" spellcheck="false" required>
        </div>
        <div class="field">
          <label for="pw">密码</label>
          <input type="password" id="pw" name="password" autocomplete="current-password" required>
        </div>
        <button class="btn block filled" type="submit">登录查看完整订阅</button>
      </form>
    </div>`

func loginHandler(w http.ResponseWriter, r *http.Request) {
	if !authEnabled() {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	// 表单走 POST（密码不进 URL）；下面的 GET 分支仅作兼容回退，
	// 供 Cloudflare Worker 尚未透传请求体时应急。
	uid := r.URL.Query().Get("username")
	pw := r.URL.Query().Get("password")
	if pw == "" {
		_ = r.ParseForm()
		if uid == "" {
			uid = r.Form.Get("username")
		}
		pw = r.Form.Get("password")
	}

	if r.Method == http.MethodGet && pw == "" {
		if validSession(r) {
			// 已登录：直接渲染看板，不用 302。
			// 前置 Cloudflare Worker 只放行 2xx/4xx，3xx 会被判为上游故障 → 502。
			renderDashboard(w, r, "")
			return
		}
		loginPage(w, r, "")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// 两个都校验，但不暴露是哪一个错
	if !validAdminCredentials(uid, pw) {
		loginPage(w, r, "账号或密码错误，请重试")
		return
	}
	sess := signSession()
	setSessionCookie(w, r)
	next := r.URL.Query().Get("next")
	if next == "" {
		_ = r.ParseForm()
		next = r.Form.Get("next")
	}
	// 必须过一遍 sanitizeNext：next 若还带着旧 sk 或指向 logout，
	// 就会拼成 /vpn/logout?sk=旧&sk=新 —— 既立刻登出、又让 Query().Get("sk")
	// 取到作废的旧串，表现为"密码正确却永远停在游客页"。
	next = sanitizeNext(next)
	// 直接渲染目标页（或无感前端切换），绝不展示「登录成功，正在跳转…」白屏中间页。
	// 同时保持 200 OK，避免前置 Cloudflare Worker 把 3xx 判为 502。
	if next == "/" {
		q := r.URL.Query()
		q.Set("sk", sess)
		r.URL.Path = "/"
		r.URL.RawQuery = q.Encode()
		renderDashboard(w, r, "")
		return
	}
	sep := "?"
	if strings.Contains(next, "?") {
		sep = "&"
	}
	target := next + sep + "sk=" + url.QueryEscape(sess)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprintf(w, `<!DOCTYPE html><html><head><meta charset="utf-8"><script>location.replace(%q)</script></head><body></body></html>`, target)
}

func logoutHandler(w http.ResponseWriter, r *http.Request) {
	// 同时作废 cookie 与 URL 上的 sk（否则 sk 是无状态 HMAC，登不掉）
	if c, err := r.Cookie(sessionCookieName); err == nil {
		revokeSession(c.Value)
	}
	for _, sk := range r.URL.Query()["sk"] {
		if sk != "" {
			revokeSession(sk)
		}
	}
	clearSessionCookie(w, r)
	// 直接清空 URL 里的 sk 并渲染游客态首页，不展示「已退出，正在返回…」中间页。
	r.URL.Path = "/"
	r.URL.RawQuery = ""
	renderDashboard(w, r, "")
}

// settingsHandler 页面内修改登录账号/密码。
// 写回 /etc/subd/config.json 并同步内存，无需重启（订阅与看板无中断）。
func settingsHandler(w http.ResponseWriter, r *http.Request) {
	if !authEnabled() {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	curUser := cfg.AdminUser
	if curUser == "" {
		curUser = "admin"
	}
	curPass := cfg.AdminPassword

	// 展示用：密码只显示前后各 2 位
	mask := func(s string) string {
		if len(s) <= 4 {
			return "****"
		}
		return s[:2] + strings.Repeat("*", len(s)-4) + s[len(s)-2:]
	}

	q := r.URL.Query()
	_ = r.ParseForm()
	get := func(k string) string {
		if v := q.Get(k); v != "" {
			return v
		}
		return r.Form.Get(k)
	}

	msg := ""
	if get("cur") != "" {
		if subtle.ConstantTimeCompare([]byte(get("cur")), []byte(curPass)) != 1 {
			msg = msgBlock("err", "当前密码不正确，修改未生效")
		} else {
			newUser := strings.TrimSpace(get("username"))
			newPass := get("password")
			newPass2 := get("password2")

			switch {
			case newUser == "" && newPass == "" && newPass2 == "":
				msg = msgBlock("err", "没有要修改的内容")
			case newPass != newPass2:
				msg = msgBlock("err", "两次输入的新密码不一致")
			case newPass != "" && len(newPass) < 6:
				msg = msgBlock("err", "新密码至少 6 位")
			case newUser != "" && len(newUser) < 2:
				msg = msgBlock("err", "新账号至少 2 个字符")
			default:
				applyUser := curUser
				applyPass := curPass
				if newUser != "" {
					applyUser = newUser
				}
				if newPass != "" {
					applyPass = newPass
				}
				if err := persistAdmin(applyUser, applyPass); err != nil {
					msg = msgBlock("err", "写入配置失败："+err.Error())
				} else {
					cfg.AdminUser = applyUser
					cfg.AdminPassword = applyPass
					curUser, curPass = applyUser, applyPass
					msg = msgBlock("ok", "已保存。新账号 "+applyUser+
						"，下次登录请使用新凭据。")
				}
			}
		}
	}

	rep := strings.NewReplacer(
		"{{CSS}}", swissCSS,
		"{{NAV}}", renderSidenav(r.URL.Path, navSigned(r)),
		"{{MSG}}", msg,
		"{{CUR_USER}}", curUser,
		"{{CUR_PASS}}", mask(curPass),
		"{{ACTION}}", r.URL.Path,
	)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write([]byte(rep.Replace(settingsPageHTML)))
}

func msgBlock(kind, text string) string {
	cls := "ok"
	if kind == "err" {
		cls = "err"
	}
	return `<div class="note ` + cls + `" role="status">` + text + `</div>`
}

// persistAdmin 把账号密码写回配置文件（保留其余字段与原权限）
func persistAdmin(user, pass string) error {
	path := "/etc/subd/config.json"
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	ub, _ := json.Marshal(user)
	pb, _ := json.Marshal(pass)
	raw["AdminUser"] = ub
	raw["AdminPassword"] = pb
	out, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return os.Chmod(path, 0600)
}

// serveSubscription 是订阅输出的公共入口（subHandler 与 /vpn?token= 共用）
func serveSubscription(w http.ResponseWriter, r *http.Request) {
	if isHY29501Profile(r.URL.Query().Get("profile")) {
		serveHY29501(w, r)
		return
	}
	ua := r.UserAgent()
	kind := detectUA(ua)
	// explicit override: /sub?target=clash|singbox|v2ray|surge|quanx|loon|shadowrocket
	tgt := strings.ToLower(r.URL.Query().Get("target"))
	if tgt != "" {
		switch tgt {
		case "clash", "mihomo":
			kind = kindClash
		case "singbox", "sing-box":
			kind = kindSingBox
		case "v2ray", "base64":
			kind = kindV2rayN
		case "surge":
			kind = kindSurge
		case "quanx":
			kind = kindQuantumultX
		case "loon":
			kind = kindLoon
		case "shadowrocket", "ss":
			kind = kindShadowrocket
		}
	}
	log.Printf("sub ua=%q kind=%d target=%q", ua, kind, tgt)

	switch kind {
	case kindLegacyClash:
		// 与其让客户端抛 "proxy 0: unsupport proxy type: hysteria2"，不如直接把话说清楚。
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `当前客户端内核过旧，无法使用本订阅。

Clash for Android 2.5.x 用的是 Clash Premium 内核，只支持 ss / vmess / trojan / snell，
不支持 vless+reality，也不支持 hysteria2 —— 而本订阅的节点只有这两种协议。

请改用下面任一客户端（都是 mihomo 内核，原生支持 hysteria2 与 reality）：
  · Clash Meta for Android (CMFA)  https://github.com/MetaCubeX/ClashMetaForAndroid/releases
  · FlClash                        https://github.com/chen08209/FlClash/releases

换好客户端后，从管理面板「订阅地址」重新「复制」完整链接即可。
`)
		return
	case kindClash, kindStash:
		writeSub(w, r, clashYAML(publicBase(r)), "text/yaml; charset=utf-8")
	case kindSingBox:
		b, _ := json.MarshalIndent(singBoxConfig(publicBase(r)), "", "  ")
		writeSub(w, r, string(b), "application/json; charset=utf-8")
	case kindSurge:
		writeSub(w, r, surgeConf(), "text/plain; charset=utf-8")
	case kindQuantumultX, kindLoon, kindShadowrocket, kindV2rayN, kindUnknown:
		links := strings.Join(allLinks(), "\n")
		writeSub(w, r, base64.StdEncoding.EncodeToString([]byte(links)), "text/plain; charset=utf-8")
	}
}

func subHandler(w http.ResponseWriter, r *http.Request) {
	if !tokenOK(r) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte("404 not found\n"))
		return
	}
	serveSubscription(w, r)
}

func surgeConf() string {
	var b strings.Builder
	b.WriteString("[General]\nloglevel = notify\n\n[Proxy]\n")
	for _, n := range cfg.Nodes {
		fmt.Fprintf(&b, "%s-VLESS = vless, %s, %d, username=%s, tls=true, sni=%s, flow=%s, reality-opts=%s,%s, skip-cert-verify=false\n",
			n.Name, n.Host, n.Port, n.UUID, n.SNI, n.Flow, n.RealityPub, n.ShortID)
	}
	b.WriteString("\n[Proxy Group]\n" + proxyGroupName() + " = select, auto, DIRECT\n")
	b.WriteString("auto = url-test, ")
	var ps []string
	for _, n := range cfg.Nodes {
		ps = append(ps, n.Name+"-VLESS")
	}
	b.WriteString(strings.Join(ps, ", "))
	b.WriteString(", url = https://www.gstatic.com/generate_204, interval=300, tolerance=50\n")
	b.WriteString("FINAL," + proxyGroupName() + "\n")
	return b.String()
}

func infoHandler(w http.ResponseWriter, r *http.Request) {
	used, total, expire, pct := trafficInfo()
	base := config_host()
	resp := map[string]any{
		"name":     "VPS-Panel",
		"host":     cfg.Nodes[0].Host,
		"uptime_s": int(time.Since(startAt).Seconds()),
		"traffic": map[string]any{
			"used_bytes":   used,
			"total_bytes":  total,
			"used_gb":      round2(float64(used) / 1073741824),
			"total_gb":     cfg.TrafficGB,
			"percent":      pct,
			"remaining_gb": round2(float64(total-used) / 1073741824),
			"expire_unix":  expire,
			"expire_human": time.Unix(expire, 0).Format("2006-01-02"),
		},
		"subscription": map[string]any{
			"universal": "https://" + base + "/sub",
			"clash":     "https://" + base + "/sub?target=clash",
			"singbox":   "https://" + base + "/sub?target=singbox",
		},
		"nodes": len(cfg.Nodes) * 2,
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Subscription-Userinfo", userInfoHeader())
	json.NewEncoder(w).Encode(resp)
}

func config_host() string {
	if strings.TrimSpace(cfg.SubscribeHost) != "" {
		return strings.TrimSpace(cfg.SubscribeHost)
	}
	if ip := strings.TrimSpace(cfg.PublicIPv4); ip != "" {
		return ip
	}
	if len(cfg.Nodes) > 0 && strings.TrimSpace(cfg.Nodes[0].Host) != "" {
		return strings.TrimSpace(cfg.Nodes[0].Host)
	}
	return "localhost"
}

func round2(f float64) float64 {
	return float64(int(f*100)) / 100
}

// 说明：/info 独立页面已删除 —— 其内容合并进 /login（游客模式），
// 需要 JSON 口径的调用方继续使用 /api/info。
func goneInfoHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNotFound)
	fmt.Fprint(w, "404 not found: /info was merged into /login\n")
}

func healthHandler(w http.ResponseWriter, r *http.Request) {
	used, total, _, pct := trafficInfo()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprintf(w, "ok used=%d total=%d pct=%d nodes=%d\n", used, total, pct, len(cfg.Nodes)*2)
}

// indexHandler 服务入口页：合并后的唯一落地页，罗列所有子服务。
func indexHandler(w http.ResponseWriter, r *http.Request) {
	st := loadLiveStatus()
	authLabel, authDesc, authTag := "登录", "输入管理密码访问受保护的看板", "/login"
	if validSession(r) {
		authLabel, authDesc, authTag = "登出", "结束当前会话，清除登录态", "/logout"
	}
	rep := strings.NewReplacer(
		"{{CSS}}", swissCSS,
		"{{TS}}", func() string {
			if st.TS != "" {
				return st.TS
			}
			return "等待采集"
		}(),
		"{{MONITOR_URL}}", monitorURL(),
		"{{NAV}}", renderSidenav(r.URL.Path, navSigned(r)),
		"{{AUTH_LABEL}}", authLabel,
		"{{AUTH_DESC}}", authDesc,
		"{{AUTH_TAG}}", authTag,
	)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write([]byte(rep.Replace(indexPageHTML)))
}

// ---------- 链路看板 /vpn 与 FRP 说明页 /frp ----------

var statusPath = "/var/lib/shyvps-status/status.json"
const speedPath = "/var/lib/shyvps-status/speedtest.jsonl"
const speedTimerUnit = "shyvps-speedtest.timer"

type speedScheduleState struct {
	Enabled bool
	Known   bool
}

func readSpeedScheduleState() speedScheduleState {
	out, err := exec.Command("systemctl", "is-enabled", speedTimerUnit).Output()
	state := strings.TrimSpace(string(out))
	if err != nil && state == "" {
		return speedScheduleState{}
	}
	switch state {
	case "enabled", "static", "indirect":
		return speedScheduleState{Enabled: true, Known: true}
	case "disabled", "masked":
		return speedScheduleState{Known: true}
	default:
		return speedScheduleState{}
	}
}

func setSpeedSchedule(enabled bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	action := "disable"
	if enabled {
		action = "enable"
	}
	cmd := exec.CommandContext(ctx, "systemctl", action, "--now", speedTimerUnit)
	if out, err := cmd.CombinedOutput(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("systemctl %s %s: timeout", action, speedTimerUnit)
		}
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("systemctl %s %s: %s", action, speedTimerUnit, msg)
	}
	return nil
}

func speedToggleHTML() string {
	schedule := readSpeedScheduleState()
	state, next, ariaChecked, action := "状态未知", "1", "false", "开启测速"
	if schedule.Known && schedule.Enabled {
		state, next, ariaChecked, action = "已开启", "0", "true", "关闭测速"
	} else if schedule.Known {
		state = "已关闭"
	}
	return `<div class="speed-toggle-control">` +
		`<span class="speed-toggle-label">自动测速 · ` + state + `</span>` +
		`<form class="speed-toggle" method="post" action="/api/speed/toggle">` +
		`<input type="hidden" name="enabled" value="` + next + `">` +
		`<button class="speed-switch" type="submit" role="switch" aria-checked="` + ariaChecked + `" aria-label="` + action + `">` +
		`<span class="speed-switch-track"><span class="speed-switch-thumb"></span></span>` +
		`</button></form></div>`
}

type speedRec struct {
	TS   string `json:"ts"`
	Hour int    `json:"hour"`
	// 下行：国内走镜像站，国际走 Cloudflare 就近 PoP
	CNMbps float64 `json:"cn_mbps"`
	HKMbps float64 `json:"hk_mbps"`
	// 上行：国内=POST 阿里云镜像（返回 413 但字节已实际发出），国际=Cloudflare __up。
	// up_mbps 是历史字段名，语义一直是"对 Cloudflare 上传"=国际上行，不要改它。
	CNUpMbps float64 `json:"cn_up_mbps"`
	UpMbps   float64 `json:"up_mbps"`
	// 延迟：两端各一条，取 curl time_connect
	CNMs float64 `json:"cn_ms"`
	HKMs float64 `json:"hk_ms"`
	// 各段 HTTP 状态码；0 表示这一段没有测到（老记录也没有 cn_up_* 字段）
	CNCode   int `json:"cn_code"`
	CNUpCode int `json:"cn_up_code"`
	HKCode   int `json:"hk_code"`
	UpCode   int `json:"up_code"`
	// 单次测速实际传输字节数，用于累计"测速本身花了多少流量"。
	// 老记录没有这些字段，按 0 处理即可。
	CNBytes   int64  `json:"cn_bytes"`
	CNUpBytes int64  `json:"cn_up_bytes"`
	HKBytes   int64  `json:"hk_bytes"`
	UpBytes   *int64 `json:"up_bytes,omitempty"`
	// 国内下行实际命中的镜像源（tuna / bfsu / huawei）
	CNSrc string `json:"cn_src"`
}

// 测速上传每次固定 dd 30MiB（脚本里 count=30），成功则计 30MiB。
const upBytesPerRun = 30 * 1024 * 1024

func loadSpeed() []speedRec {
	var out []speedRec
	f, err := os.Open(speedPath)
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<16), 1<<16)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var r speedRec
		if json.Unmarshal([]byte(line), &r) == nil {
			out = append(out, r)
		}
	}
	return out
}

// tsToBeijing 把 RFC3339 转成 "01-02 15:04"（北京时间）；解析失败时退回截断原串。
func tsToBeijing(s string) string {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.In(bjLoc).Format("01-02 15:04")
	}
	if len(s) >= 16 {
		return s[5:16]
	}
	return s
}

func humanSize(n int64) string {
	const u = 1024.0
	f := float64(n)
	switch {
	case f >= u*u*u*u:
		return fmt.Sprintf("%.2f TB", f/(u*u*u*u))
	case f >= u*u*u:
		return fmt.Sprintf("%.1f GB", f/(u*u*u))
	case f >= u*u:
		return fmt.Sprintf("%.0f MB", f/(u*u))
	case f >= u:
		return fmt.Sprintf("%.0f KB", f/u)
	}
	return fmt.Sprintf("%d B", n)
}

// speedTotals 累计测速本身消耗的流量（只统计已解析出的记录）。
// 上行口径 = 国内上行实际发出字节 + 国际上传每次固定 30MiB。
func speedTotals(recs []speedRec) (down, up, total int64) {
	for _, r := range recs {
		down += r.CNBytes + r.HKBytes
		up += r.CNUpBytes
		if r.UpBytes != nil {
			up += *r.UpBytes
		} else if r.UpCode == 200 {
			up += upBytesPerRun
		}
	}
	return down, up, down + up
}

// numCell 渲染一个数值单元格：这一段没测到（状态码与数值同时为 0）时给破折号，
// 避免把"没测"和"测出 0"混成一堆 0。
func numCell(v float64, code int) string {
	if code == 0 && v == 0 {
		return `<td class="num" style="color:var(--ink-3)">—</td>`
	}
	return fmt.Sprintf(`<td class="num">%.0f</td>`, v)
}

// speedRows 渲染历史明细：时间 + 六组（国内下/上、国内延迟、国际下/上、国际延迟）。
func speedRows(recs []speedRec, n int) string {
	if len(recs) == 0 {
		return `<tr><td colspan="7" style="color:var(--ink-3)">等待首次采集（每日 00:00 / 12:00）</td></tr>`
	}
	lo := len(recs) - n
	if lo < 0 {
		lo = 0
	}
	var b strings.Builder
	for i := len(recs) - 1; i >= lo; i-- {
		r := recs[i]
		// 单位在表头分组标注，窄列里不再重复 Mbps/ms
		b.WriteString(`<tr><td class="mono">` + tsToBeijing(r.TS) + `</td>`)
		b.WriteString(numCell(r.CNMbps, r.CNCode))
		b.WriteString(numCell(r.CNUpMbps, r.CNUpCode))
		b.WriteString(numCell(r.CNMs, r.CNCode))
		b.WriteString(numCell(r.HKMbps, r.HKCode))
		b.WriteString(numCell(r.UpMbps, r.UpCode))
		b.WriteString(numCell(r.HKMs, r.HKCode))
		b.WriteString(`</tr>`)
	}
	return b.String()
}

// ---------------------------------------------------------------- 对比图

// chartSeries 是给前端折线图的一条序列。值数组与 Labels 一一对应，
// 0 表示该时刻没有数据，前端会断开而不是画到 0。
type chartSeries struct {
	K    string    `json:"k"`    // 图例/切换用的稳定 key
	N    string    `json:"n"`    // 显示名
	U    string    `json:"u"`    // 单位
	Ax   int       `json:"ax"`   // 0=带宽面板（Mbps）1=延迟面板（ms）
	C    string    `json:"c"`    // 线色，用 CSS 令牌以便暗色模式自动跟随
	Fill int       `json:"fill"` // 1=在基线以上铺淡面积（只给两条"下行"，用来区分上下行）
	V    []float64 `json:"v"`
}

type chartDoc struct {
	Labels []string      `json:"labels"`
	Series []chartSeries `json:"series"`
}

// chartJSON 把最近 n 条记录打包成六序列：上下行带宽（带宽面板）+ 两端延迟（延迟面板）。
// 后端只负责把数字摆正——分带、轴范围、悬停六值、图例开关全在前端做，
// 这样同一个图首页和 /speed 都能复用。
//
// 颜色写成 CSS 令牌而不是十六进制：暗色模式下同一组线要整体换亮度，
// 令牌是唯一能做到"一处改、两套主题都对"的方式。
func chartJSON(recs []speedRec, n int) string {
	if len(recs) == 0 {
		return "null"
	}
	lo := len(recs) - n
	if lo < 0 {
		lo = 0
	}
	sub := recs[lo:]
	doc := chartDoc{Labels: make([]string, 0, len(sub))}
	for _, r := range sub {
		doc.Labels = append(doc.Labels, tsToBeijing(r.TS))
	}
	col := func(f func(speedRec) float64) []float64 {
		v := make([]float64, 0, len(sub))
		for _, r := range sub {
			v = append(v, round2(f(r)))
		}
		return v
	}
	doc.Series = []chartSeries{
		{K: "cn", N: "国内下行", U: "Mbps", Ax: 0, C: "var(--ch-cn)", Fill: 1, V: col(func(r speedRec) float64 { return r.CNMbps })},
		{K: "cnup", N: "国内上行", U: "Mbps", Ax: 0, C: "var(--ch-cnup)", V: col(func(r speedRec) float64 { return r.CNUpMbps })},
		{K: "hk", N: "国际下行", U: "Mbps", Ax: 0, C: "var(--ch-hk)", Fill: 1, V: col(func(r speedRec) float64 { return r.HKMbps })},
		{K: "hkup", N: "国际上行", U: "Mbps", Ax: 0, C: "var(--ch-hkup)", V: col(func(r speedRec) float64 { return r.UpMbps })},
		{K: "cnms", N: "国内延迟", U: "ms", Ax: 1, C: "var(--ch-cnms)", V: col(func(r speedRec) float64 { return r.CNMs })},
		{K: "hkms", N: "国际延迟", U: "ms", Ax: 1, C: "var(--ch-hkms)", V: col(func(r speedRec) float64 { return r.HKMs })},
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return "null"
	}
	return string(b)
}

type liveStatus struct {
	TS     string `json:"ts"`
	Unlock struct {
		Now   string `json:"now"`
		Total int    `json:"total"`
		Alive int    `json:"alive"`
		IP    string `json:"ip"`
		Loc   string `json:"loc"`
		Colo  string `json:"colo"`
		Top   string `json:"top"`
	} `json:"unlock"`
	OpenAI struct {
		ChatGPT string `json:"chatgpt"`
		CFMit   string `json:"cf_mitigated"`
		API     string `json:"api"`
		Claude  string `json:"claude"`
	} `json:"openai"`
	Direct struct {
		IP string `json:"ip"`
	} `json:"direct"`
	Traffic struct {
		RateBPS int64 `json:"rate_bps"`
		Conns   int   `json:"conns"`
	} `json:"traffic"`
	Services struct {
		Singbox     string `json:"singbox"`
		Frps        string `json:"frps"`
		Nps         string `json:"nps"`
		Nasidx      string `json:"nasidx"`
		Subd        string `json:"subd"`
		Cloudflared string `json:"cloudflared"`
		Monitor     string `json:"monitor"`
		Agentstats  string `json:"agentstats"`
	} `json:"services"`
	NPS struct {
		State     string `json:"state"`
		Clients   int    `json:"clients"`
		Connected int    `json:"connected"`
		Hosts     int    `json:"hosts"`
	} `json:"nps"`
	Resource struct {
		MemUsedMB  int     `json:"mem_used_mb"`
		MemTotalMB int     `json:"mem_total_mb"`
		Load       string  `json:"load"`
		UptimeS    float64 `json:"uptime_s"`
	} `json:"resource"`
}

func loadLiveStatus() liveStatus {
	var s liveStatus
	b, err := os.ReadFile(statusPath)
	if err != nil {
		return s
	}
	_ = json.Unmarshal(b, &s)
	return s
}

func humanBytes(n int64) string {
	const u = 1024
	if n < u {
		return fmt.Sprintf("%d B/s", n)
	}
	div, exp := int64(u), 0
	for m := n / u; m >= u && exp < 3; m /= u {
		div *= u
		exp++
	}
	return fmt.Sprintf("%.1f %cB/s", float64(n)/float64(div), "KMG"[exp])
}

func humanDur(sec float64) string {
	d := int(sec)
	day := d / 86400
	h := (d % 86400) / 3600
	m := (d % 3600) / 60
	if day > 0 {
		return fmt.Sprintf("%d天 %d小时", day, h)
	}
	if h > 0 {
		return fmt.Sprintf("%d小时 %d分", h, m)
	}
	return fmt.Sprintf("%d 分钟", m)
}

func codePill(code string) (cls, note string) {
	switch code {
	case "200", "204", "302", "301":
		return "ok", "可达"
	case "401", "403":
		return "warn", "可达但被挑战/需鉴权"
	case "000", "":
		return "bad", "不可达"
	default:
		return "neu", "状态 " + code
	}
}

func topNodesHTML(top string) string {
	if top == "" {
		return `<span>采集 insufficient</span>`
	}
	var b strings.Builder
	for _, kv := range strings.Split(top, ",") {
		i := strings.LastIndex(kv, ":")
		if i <= 0 {
			continue
		}
		b.WriteString("<span>" + kv[:i] + " · " + kv[i+1:] + "ms</span>")
	}
	if b.Len() == 0 {
		return `<span>暂无数据</span>`
	}
	return b.String()
}

// svcPill 把 systemd 状态串渲染成带文字的标签。
// 采集脚本偶尔写入多行（如 "inactive\ninactive"），只取首行判定，
// 否则标签里会直接出现换行文本。
func svcPill(state string) string {
	raw := state
	if i := strings.IndexAny(raw, "\r\n"); i >= 0 {
		raw = raw[:i]
	}
	cls, label := "bad", "已停止"
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "active":
		cls, label = "ok", "运行中"
	case "activating", "reloading", "deactivating":
		cls, label = "warn", "切换中"
	case "":
		cls, label = "neu", "未知"
	}
	return `<span class="pill ` + cls + `">` + label + `</span>`
}

// vpnPageHandler：
//   - 带有效 token → 当订阅用（向后兼容旧订阅链接，Shadowrocket 等客户端）
//   - 无 token       → 链路看板（受登录保护）
func vpnPageHandler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("token") != "" {
		if tokenOK(r) {
			serveSubscription(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte("404 not found\n"))
		return
	}
	if !authEnabled() || validSession(r) {
		renderDashboard(w, r, "")
		return
	}
	// 未登录：直接给登录页（不 302，原因见 requireAuth 注释）
	loginPage(w, r, "")
}

func renderDashboard(w http.ResponseWriter, r *http.Request, errMsg string) {
	// 登录态决定页面结构：两边内容一致，只有「订阅区块 ↔ 登录卡」和右上工具区不同。
	signed := !authEnabled() || validSession(r)
	errBlock := ""
	if errMsg != "" {
		errBlock = `<div class="note err" role="alert">` + errMsg + `</div>`
	}
	// 登录成功后的回落地址：从 query 的 next 取，否则回到来源页；
	// 一律过 sanitizeNext（剥 sk、禁 login/logout、禁站外）。
	rawNext := r.URL.Query().Get("next")
	if rawNext == "" {
		rawNext = r.URL.Path
		if r.URL.RawQuery != "" {
			rawNext += "?" + r.URL.RawQuery
		}
	}
	next := sanitizeNext(rawNext)

	// 顶部只剩状态标识：导航与账号入口都在左侧栏，避免两处重复。
	toolsHTML := `<span class="tag live auth">已登录</span>`
	subSection := subSectionHTML
	footHTML := `统计口径：主出口网卡实时采集 · 后台指标每 10 秒刷新 · 测速与可达性按插件周期运行<br>
  订阅请用右侧地址（客户端只认 token，不受登录状态影响）`
	if !signed {
		toolsHTML = `<span class="tag live guest">游客模式</span>` +
			`<a class="btn quiet sm" href="/login">登录</a>`
		subSection = loginSectionHTML
		footHTML = `统计口径：主出口网卡实时采集 · 后台指标每 10 秒刷新 · 测速与可达性按插件周期运行<br>
  订阅地址仅登录后可见`
	}

	ov := collectVPSOverview()
	ovState := overviewState(ov)
	svcSnap := withLiveServiceStates(loadLiveStatus())
	serviceStripHTML, activeCount, serviceTotal := renderPluginServiceStrip(svcSnap)
	// 月度流量的详细区块已并入顶部卡片：这里只需要 barCls 与 expire，
	// 其余返回值保留（trafficFacts 同时用于 /api/info），用 _ 丢弃。
	_, _, _, expire, barCls := trafficFacts()

	st := loadLiveStatus()
	spRecs := loadSpeed()
	sp := speedRec{}
	if len(spRecs) > 0 {
		sp = spRecs[len(spRecs)-1]
	}
	// 测速记录里只有时间戳；页面统一按北京时间展示
	spWhen := "暂无数据"
	if sp.TS != "" {
		if t, err := time.Parse(time.RFC3339, sp.TS); err == nil {
			spWhen = t.In(bjLoc).Format("01-02 15:04")
		}
	}
	spDown, spUp, spTotal := speedTotals(spRecs)
	speedToggle := ""
	speedHistoryLink := ""
	speedObsLink := ""
	latency := latencySnapshot{}
	cgCls, _ := codePill(st.OpenAI.ChatGPT)
	apiCls, _ := codePill(st.OpenAI.API)
	clCls, _ := codePill(st.OpenAI.Claude)

	uLoc := st.Unlock.Loc
	if uLoc == "" {
		uLoc = "—"
	}
	uColo := st.Unlock.Colo
	if uColo == "" {
		uColo = "—"
	}
	uIP := st.Unlock.IP
	if uIP == "" {
		uIP = "—"
	}
	uNow := st.Unlock.Now
	if uNow == "" {
		uNow = "—"
	}
	cgMit := st.OpenAI.CFMit
	if cgMit == "" {
		_, cgMit = codePill(st.OpenAI.ChatGPT)
	}
	dIP := st.Direct.IP
	if dIP == "" {
		dIP = primaryHost()
	}
	// 没有新鲜的 status.json 时，更新时间取本机采集时间。
	tsRaw := st.TS
	if !liveStatusFresh(st) && !ov.CollectedAt.IsZero() {
		tsRaw = ov.CollectedAt.UTC().Format(time.RFC3339)
	}
	ts := humanTS(tsRaw)

	// 游客看板把 token 掩码成 *，登录后才是真值：同一份布局，两种可见度。
	subDirect, subV4, subHost, subClash, subSingbox, subV2ray := subURLs()
	subDomain := domainSubURL()
	if !signed {
		subDirect, subV4, subHost, subClash, subSingbox, subV2ray =
			maskToken(subDirect), maskToken(subV4), maskToken(subHost),
			maskToken(subClash), maskToken(subSingbox), maskToken(subV2ray)
		subDomain = maskToken(subDomain)
	}
	// IPv4 直连是可选块：配了 public_ipv6 它才和 IPv6 那条不重复。
	// Replacer 只扫一遍，所以这里先把内层 {{SUB_V4}} 填好，再整体塞进模板。
	v4Item, directLabel := "", "③ IP 直连"
	if subV4 != "" {
		v4Item = strings.Replace(subV4ItemHTML, "{{SUB_V4}}", subV4, -1)
		directLabel = "④ IPv6 直连"
	}
	// 引导节点：只在登录态渲染（链接里含 HY2 密码）。
	// 单独给一份：不需要联网下载即可导入，是否能连接仍取决于节点链路。
	guideBlock := ""
	if signed {
		if eps := nodeEPs(); len(eps) > 0 {
			guideBlock = strings.Replace(guideBlockHTML, "{{GUIDE_LINK}}", eps[0].hy2Link(), -1)
		}
	}
	// 二维码 / 一键导入统一走 Cloudflare 域名：它是唯一同时有 A 和 AAAA 的入口，
	// 手机扫码时不管有没有 IPv6 都能拉到。IP 直连要挑协议族，不适合做二维码。
	qrcodeURL := subHost
	if !signed {
		qrcodeURL = ""
	}
	// 用户要求保留独立于 Cloudflare 的坚果云直链，仅登录后生成。
	wdClash, wdSingbox, manualSub := "", "", ""
	proxyAccess := ""
	if signed {
		wdClash = webdavDirect("clash.yaml")
		wdSingbox = webdavDirect("singbox.json")
	}
	viewCtx := &dashViewCtx{
		Signed:     signed,
		Request:    r,
		Status:     st,
		SpeedRecs:  spRecs,
		LastSpeed:  sp,
		SubDomain:  subDomain,
		SubHost:    subHost,
		SubV4:      subV4,
		SubDirect:  subDirect,
		SubClash:   subClash,
		SubSingbox: subSingbox,
		WDClash:    wdClash,
		WDSingbox:  wdSingbox,
		QRCodeURL:  qrcodeURL,
	}
	dashboardSlotsHTML, extraScriptsHTML := renderDashboardPluginSlots(viewCtx)
	if signed {
		subSection = renderSidebarPluginSlots(viewCtx)
	}
	rep := strings.NewReplacer(
		"{{CSS}}", swissCSS,
		"{{HOST}}", primaryHost(),
		"{{BAR_CLASS}}", barCls,
		"{{SUB_V4}}", subV4,
		"{{SUB_DIRECT}}", subDirect,
		"{{SUB_V4_ITEM}}", v4Item,
		"{{SUB_DIRECT_LABEL}}", directLabel,
		"{{GUIDE_BLOCK}}", guideBlock,
		"{{SUB_HOST}}", subHost,
		"{{SUB_CLASH}}", subClash,
		"{{SUB_SINGBOX}}", subSingbox,
		"{{SUB_V2RAY}}", subV2ray,
		"{{SUB_DOMAIN}}", subDomain,
		"{{QR_URL}}", qrcodeURL,
		"{{QR_ENC}}", url.QueryEscape(qrcodeURL),
		// 一键导入必须带对 target：显式 target 会盖掉 UA 判断，
		// 把 sing-box 的 JSON 塞给 mihomo 内核的客户端是解析不了的。
		"{{IMPORT_CLASH}}", url.QueryEscape(subClash),
		"{{IMPORT_SINGBOX}}", url.QueryEscape(subSingbox),
		"{{TOKEN}}", url.QueryEscape(subscribeToken()),
		"{{WD_CLASH}}", wdClash,
		"{{WD_SINGBOX}}", wdSingbox,
		"{{MANUAL_SUBSCRIPTION}}", manualSub,
		"{{PROXY_ACCESS}}", proxyAccess,
		"{{RESET_NOTE}}", resetNote(),
		"{{TS}}", ts,
		"{{TOTAL_GB}}", strconv.FormatInt(cfg.TrafficGB, 10),
		"{{EXPIRE}}", expire,
		"{{U_NOW}}", uNow,
		"{{U_IP}}", uIP,
		"{{U_LOC}}", uLoc,
		"{{U_COLO}}", uColo,
		"{{REACH_UNKNOWN}}", "—",
		"{{AI_SERVICES}}", aiServicesHTML(),
		"{{DASHBOARD_SLOTS}}", dashboardSlotsHTML,
		"{{EXTRA_SCRIPTS}}", extraScriptsHTML,
		"{{LAST_SPEED_SUMMARY}}", lastSpeedSummaryHTML(sp),
		"{{SPEED_HISTORY_LINK}}", speedHistoryLink,
		"{{SPEED_OBS_LINK}}", speedObsLink,
		"{{SPEED_TOGGLE}}", speedToggle,
		"{{LATENCY_STATUS}}", latencyStatusHTML(latency),
		"{{LATENCY_DATA}}", latencyJSON(latency),
		"{{LATENCY_SUMMARY}}", latencySummaryHTML(latency),
		"{{LATENCY_ECHARTS}}", latencyEchartsJS,
		"{{LATENCY_CHINA}}", latencyChinaJS,
		"{{LATENCY_WORLD}}", latencyWorldJS,
		"{{REACH_BAD}}", strconv.Itoa(max(0, st.Unlock.Total-st.Unlock.Alive)),
		"{{U_ALIVE}}", strconv.Itoa(st.Unlock.Alive),
		"{{U_TOTAL}}", strconv.Itoa(st.Unlock.Total),
		"{{U_TOP}}", topNodesHTML(st.Unlock.Top),
		"{{U_BEST}}", bestNode(st.Unlock.Top),
		"{{CG_CODE}}", st.OpenAI.ChatGPT,
		"{{CG_CLS}}", cgCls,
		"{{CG_MIT}}", cgMit,
		"{{API_CODE}}", st.OpenAI.API,
		"{{API_CLS}}", apiCls,
		"{{CL_CODE}}", st.OpenAI.Claude,
		"{{CL_CLS}}", clCls,
		"{{CL_NOTE}}", func() string {
			if st.OpenAI.Claude == "403" {
				return "被 CF 挑战，浏览器可过"
			}
			return "—"
		}(),
		"{{D_IP}}", dIP,
		"{{N_OPENAI}}", strconv.Itoa(12),
		"{{N_STREAM}}", strconv.Itoa(57),
		"{{RATE}}", humanBytes(st.Traffic.RateBPS),
		"{{CONNS}}", strconv.Itoa(st.Traffic.Conns),
		"{{MEM}}", fmt.Sprintf("%d / %d MB", st.Resource.MemUsedMB, st.Resource.MemTotalMB),
		"{{UPTIME}}", humanDur(st.Resource.UptimeS),
		"{{SP_CN}}", factVal(sp.CNMbps, sp.CNCode, "Mbps"),
		"{{SP_CNUP}}", factVal(sp.CNUpMbps, sp.CNUpCode, "Mbps"),
		"{{SP_CNMS}}", factVal(sp.CNMs, sp.CNCode, "ms"),
		"{{SP_HK}}", factVal(sp.HKMbps, sp.HKCode, "Mbps"),
		"{{SP_HKUP}}", factVal(sp.UpMbps, sp.UpCode, "Mbps"),
		"{{SP_HKMS}}", factVal(sp.HKMs, sp.HKCode, "ms"),
		"{{SP_WHEN}}", spWhen,
		"{{CHART_JS}}", chartJS,
		"{{SP_CHART_JSON}}", chartJSON(spRecs, 48),
		"{{SP_ROWS}}", speedRows(spRecs, 12),
		"{{SP_DOWN_TOTAL}}", humanSize(spDown),
		"{{SP_UP_TOTAL}}", humanSize(spUp),
		"{{SP_ALL_TOTAL}}", humanSize(spTotal),
		"{{SP_RUNS}}", strconv.Itoa(len(spRecs)),
		"{{S_SB}}", svcPill(st.Services.Singbox),
		"{{S_NPS}}", svcPill(st.Services.Nps),
		"{{S_NASIDX}}", svcPill(st.Services.Nasidx),
		"{{S_SUBD}}", svcPill(st.Services.Subd),
		"{{S_CFD}}", svcPill(st.Services.Cloudflared),
		"{{S_MON}}", svcPill(st.Services.Monitor),
		"{{TOOLS}}", toolsHTML,
		"{{OV_STATE}}", ovState.Pill,
		"{{OV_STATE_CLS}}", ovState.Cls,
		"{{OV_REGION}}", ov.Region,
		"{{OV_OS}}", ov.OS,
		"{{OV_KERNEL}}", ov.Kernel,
		"{{OV_CPU}}", ov.CPUModel,
		"{{OV_UPTIME}}", humanDur(float64(ov.UptimeS)),
		"{{OV_CPU_PCT}}", fmt.Sprintf("%.0f%%", ov.CPUPct),
		"{{OV_MEM}}", fmt.Sprintf("%d / %d MB", ov.MemUsedMB, ov.MemTotalMB),
		"{{OV_MEM_PCT}}", fmt.Sprintf("%.0f%%", ov.MemPct),
		"{{OV_DISK}}", fmt.Sprintf("%.1f / %.1f GB", ov.DiskUsedGB, ov.DiskTotalGB),
		"{{OV_DISK_PCT}}", fmt.Sprintf("%.0f%%", ov.DiskPct),
		"{{OV_UP}}", humanRate(ov.NetUpBps),
		"{{OV_DOWN}}", humanRate(ov.NetDownBps),
		"{{OV_MONTH}}", fmt.Sprintf("%s / %d GB", humanGB(ov.MonthUp+ov.MonthDown), cfg.TrafficGB),
		"{{OV_MONTH_PCT}}", fmt.Sprintf("%.0f%%", ov.MonthPct),
		"{{OV_MONTH_UP}}", humanGB(ov.MonthUp),
		"{{OV_MONTH_DOWN}}", humanGB(ov.MonthDown),
		"{{N_ACTIVE}}", strconv.Itoa(activeCount),
		"{{S_STATS}}", svcPill(svcSnap.Services.Agentstats),
		"{{SERVICE_STRIP}}", serviceStripHTML,
		"{{N_TOTAL}}", strconv.Itoa(serviceTotal),
		"{{NAV}}", renderSidenav(r.URL.Path, navSigned(r)),
		"{{FOOT}}", footHTML,
		"{{ERROR}}", errBlock,
		"{{NEXT}}", next,
	)
	// 先把这个位置的区块原文塞进去，再统一替换：区块里自带的 {{SUB_DIRECT}}、
	// {{ERROR}} 等会跟着同一次替换填好（Replacer 只扫一遍，不能反过来做）。
	body := strings.Replace(dashPageHTML(), "{{SUB_SECTION}}", subSection, 1)
	html := rep.Replace(body)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// 页面内容随登录态变化，禁止任何一层缓存（含 Cloudflare 边缘）。
	w.Header().Set("Cache-Control", "no-store, max-age=0, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Write([]byte(html))
}

// legacyRedirect 生成一个"旧地址 → 新地址"的 302 跳转。
// 用 302 不用 301：301 会被浏览器长期缓存，改主意后用户仍被旧地址牵着走。
func legacyRedirect(to string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, to, http.StatusFound)
	}
}

// legacyVPNRedirect 处理 /vpn/* 这些历史路径：按子路径映射到新的一组干净路径。
// 未知子路径回落到看板，避免 404 让旧书签彻底失效。
func legacyVPNRedirect(w http.ResponseWriter, r *http.Request) {
	sub := strings.TrimPrefix(r.URL.Path, "/vpn")
	// 旧订阅链接 /vpn?token=… 必须原样带上 token 转到 /sub，
	// 否则所有老客户端的订阅会"跳转成功但没有 token"而直接失效。
	if sub == "" || sub == "/" {
		if r.URL.Query().Get("token") != "" {
			http.Redirect(w, r, "/sub?"+r.URL.RawQuery, http.StatusFound)
			return
		}
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	switch {
	case strings.HasPrefix(sub, "/rules/"):
		http.Redirect(w, r, "/rules/"+strings.TrimPrefix(sub, "/rules/")+"?"+r.URL.RawQuery, http.StatusFound)
	case sub == "/frp" || sub == "/nps":
		http.Redirect(w, r, "/nps", http.StatusFound)
	case sub == "/settings":
		http.Redirect(w, r, "/settings", http.StatusFound)
	case sub == "/nas":
		http.Redirect(w, r, "/nas", http.StatusFound)
	case sub == "/login":
		http.Redirect(w, r, "/login", http.StatusFound)
	case sub == "/logout":
		http.Redirect(w, r, "/logout", http.StatusFound)
	case sub == "/api/services":
		http.Redirect(w, r, "/api/services", http.StatusFound)
	default:
		// 其余（含带 token 的旧订阅）一律当订阅处理，保住 query
		http.Redirect(w, r, "/sub?"+r.URL.RawQuery, http.StatusFound)
	}
}

// legacyNpsRedirect：旧地址 /vpn/frp、/frp → /nps。
// 用 302 不用 301：301 会被浏览器长期缓存，改主意后用户还被旧地址牵着走。
func npsPageHandler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("view") == "ports" {
		portsHandler(w, r)
		return
	}
	st := loadLiveStatus()
	httpsPortLabel := strconv.Itoa(publicHTTPSPort())
	ep := npsLocalEndpoints()
	rep := strings.NewReplacer(
		"{{CSS}}", swissCSS,
		"{{NAV}}", renderSidenav(r.URL.Path, navSigned(r)),
		"{{S_NPS}}", svcPill(st.Services.Nps),
		"{{S_NASIDX}}", svcPill(st.Services.Nasidx),
		"{{S_SB}}", svcPill(st.Services.Singbox),
		"{{S_SUBD}}", svcPill(st.Services.Subd),
		"{{NPS_CLIENTS}}", strconv.Itoa(st.NPS.Clients),
		"{{NPS_CONNECTED}}", strconv.Itoa(st.NPS.Connected),
		"{{NPS_HOSTS}}", strconv.Itoa(st.NPS.Hosts),
		"{{NPS_UPDATED}}", humanTS(st.TS),
		"{{NPS_ALLOWED_DOMAINS}}", html.EscapeString(npsAllowedDomainSummary()),
		"{{HTTPS_PORT_LABEL}}", html.EscapeString(httpsPortLabel),
		"{{NPS_WEB_ADDR}}", html.EscapeString(ep.WebAddr),
		"{{NPS_WEB_PORT}}", strconv.Itoa(ep.WebPort),
		"{{NPS_HTTP_PORT}}", strconv.Itoa(ep.HTTPProxyPort),
		"{{SUBD_PORT}}", html.EscapeString(subdListenPort()),
	)
	html := rep.Replace(npsPageHTML())
	// 该路径不在 CF Worker 的 SUB_PREFIXES 里，不会被加上 no-store，
	// 显式声明防止 Cloudflare 边缘缓存旧版页面（曾导致登录改造后仍返回旧内容）。
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store, max-age=0, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Write([]byte(html))
}

// agentPageHandler 代理访问统计页。
func agentPageHandler(w http.ResponseWriter, r *http.Request) {
	st := loadAgentStats()
	rt := loadAgentRate()
	rows := agentRows(st)
	rep := strings.NewReplacer(
		"{{AG_TARGETS}}", agentDestinationTableHTML(st),
		"{{CSS}}", swissCSS,
		"{{NAV}}", renderSidenav(r.URL.Path, navSigned(r)),
		"{{SPARK_JS}}", sparkJS,
		"{{AG_LEGEND}}", agentLegendHTML(),
		"{{AG_UPDATED}}", agentUpdatedText(st.Updated),
		"{{AG_ACTIVE}}", itoa(st.Active),
		"{{AG_ACTIVE_IPS}}", itoa(st.ActiveIPs),
		"{{AG_RATE_UP}}", humanRate(rt.UpBps),
		"{{AG_RATE_DOWN}}", humanRate(rt.DownBps),
		"{{AG_UP}}", humanSize(st.Totals.Up),
		"{{AG_DOWN}}", humanSize(st.Totals.Down),
		"{{AG_CONNS}}", itoa(st.Totals.Conns),
		"{{AG_HOURLY}}", agentHourlyHTML(st),
		"{{AG_BARS}}", agentBarsHTML(rows),
		"{{AG_TABLE}}", agentTableHTML(rows),
		"{{AG_HOSTS}}", bucketListHTML(st.Hosts, 12, "domain"),
		"{{AG_CHAINS}}", bucketListHTML(st.Chains, 8, "chain"),
		"{{AG_RULES}}", bucketListHTML(st.Rules, 8, "rule"),
		"{{AG_INBOUNDS}}", bucketListHTML(st.Inbounds, 8, "inbound"),
	)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store, max-age=0, must-revalidate")
	io.WriteString(w, rep.Replace(agentPageHTML()))
}

// factVal 渲染指标卡片的值；这一段没测到时给破折号，别把"没测"显示成 0。
func factVal(v float64, code int, unit string) string {
	if code == 0 && v == 0 {
		return "—"
	}
	if unit == "ms" {
		return fmt.Sprintf("%.0f ms", v)
	}
	return fmt.Sprintf("%.0f Mbps", v)
}

func speedToggleHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	_ = r.ParseForm()
	value := r.Form.Get("enabled")
	if value != "0" && value != "1" {
		http.Error(w, "invalid enabled value", http.StatusBadRequest)
		return
	}
	if err := setSpeedSchedule(value == "1"); err != nil {
		log.Printf("speed schedule update failed: %v", err)
		http.Error(w, "测速开关更新失败，请稍后重试", http.StatusInternalServerError)
		return
	}
	target := "off"
	if value == "1" {
		target = "on"
	}
	http.Redirect(w, r, "/speed?speed="+target, http.StatusSeeOther)
}

// speedPageHandler 网络测速二级页：由已启用的测速类 PanelPlugin 动态装配插槽。
func speedPageHandler(w http.ResponseWriter, r *http.Request) {
	bwOn := pluginEnabled("bandwidth-test", "speed-latency", "speed-latency-web")
	latOn := pluginEnabled("latency-probe", "speed-latency", "speed-latency-web")
	pageTitle := "网络测速"
	pageSub := "带宽与各地延迟观测 · 时间为北京时间"
	if bwOn && !latOn {
		pageTitle = "带宽测速"
		pageSub = "每日 00:00 / 12:00 自动采集 · 时间为北京时间"
	} else if !bwOn && latOn {
		pageTitle = "延迟测速"
		pageSub = "KKCE 每 30 分钟自动观测 · 时间为北京时间"
	}
	sctx := &speedViewCtx{Request: r, BWOn: bwOn, LatOn: latOn}
	var slots []uiSlot
	var scripts strings.Builder
	for _, p := range activePanelPlugins() {
		slots = append(slots, p.SpeedPageSlots(sctx)...)
		if s := p.SpeedPageScripts(sctx); s != "" {
			scripts.WriteString(s)
		}
	}
	rep := strings.NewReplacer(
		"{{CSS}}", swissCSS,
		"{{NAV}}", renderSidenav(r.URL.Path, navSigned(r)),
		"{{SPEED_PAGE_TITLE}}", pageTitle,
		"{{SPEED_PAGE_SUB}}", pageSub,
		"{{SPEED_BW_SECTIONS}}", renderOrderedSlots(slots),
		"{{SPEED_LAT_SECTIONS}}", "",
		"{{SPEED_LAT_SCRIPTS}}", scripts.String(),
		"{{CHART_JS}}", chartJS,
	)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store, max-age=0, must-revalidate")
	io.WriteString(w, rep.Replace(speedPageHTML()))
}

var (
	buildCommit = "dev"
	buildTime   = "unknown"
)

func parseCLIArgs(args []string) (cfgPath string, showVersion bool, err error) {
	cfgPath = "/etc/subd/config.json"
	cfgSet := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--version" || arg == "-version" || arg == "-V":
			showVersion = true
		case arg == "-config" || arg == "--config":
			if i+1 >= len(args) {
				return "", false, fmt.Errorf("missing value for %s", arg)
			}
			val := strings.TrimSpace(args[i+1])
			if val == "" || strings.HasPrefix(val, "-") {
				return "", false, fmt.Errorf("missing value for %s", arg)
			}
			if cfgSet {
				return "", false, fmt.Errorf("duplicate config path: %s", val)
			}
			cfgPath = val
			cfgSet = true
			i++
		case strings.HasPrefix(arg, "-config=") || strings.HasPrefix(arg, "--config="):
			parts := strings.SplitN(arg, "=", 2)
			val := strings.TrimSpace(parts[1])
			if val == "" {
				return "", false, fmt.Errorf("missing value for %s", parts[0])
			}
			if cfgSet {
				return "", false, fmt.Errorf("duplicate config path: %s", val)
			}
			cfgPath = val
			cfgSet = true
		case strings.HasPrefix(arg, "-"):
			return "", false, fmt.Errorf("unknown flag: %s", arg)
		default:
			if cfgSet {
				return "", false, fmt.Errorf("unexpected argument: %s", arg)
			}
			cfgPath = arg
			cfgSet = true
		}
	}
	return cfgPath, showVersion, nil
}

func main() {
	cfgPath, showVersion, err := parseCLIArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "subd: %v\n", err)
		os.Exit(2)
	}
	if showVersion {
		fmt.Printf("subd %s (%s)\n", buildCommit, buildTime)
		return
	}
	if err := loadConfig(cfgPath); err != nil {
		log.Fatalf("load config: %v", err)
	}
	if err := loadInlineSRS(); err != nil {
		log.Fatalf("inline srs: %v", err)
	}
	if err := loadInlineRules(); err != nil {
		log.Fatalf("inline rules: %v", err)
	}
	InitBaseline()
	startOverviewSampler()
	go runAIServices()

	mux := http.NewServeMux()

	// ---- 登录 / 登出 ----
	mux.HandleFunc("/login", loginHandler)
	mux.HandleFunc("/logout", logoutHandler)

	// ---- 核心页面 & 插件路由 ----
	mux.HandleFunc("/favicon.svg", faviconHandler)
	mux.HandleFunc("/favicon.ico", faviconHandler)
	mux.HandleFunc("/", vpnPageHandler)
	mux.HandleFunc("/settings", requireAuth(settingsHandler))
	mux.HandleFunc("/speed", requirePlugin([]string{"bandwidth-test", "latency-probe", "speed-latency", "speed-latency-web"}, requireAuth(speedPageHandler)))
	mux.HandleFunc("/entry", requireAuth(indexHandler))
	mux.HandleFunc("/api/info", requireAuth(infoHandler))
	mux.HandleFunc("/api/ports", requireAuth(portsHandler))
	registerAllPluginRoutes(mux)

	// ---- 订阅 ----
	// 客户端只认 token；带有效会话也放行，方便浏览器里直接看。
	mux.HandleFunc("/sub", func(w http.ResponseWriter, r *http.Request) {
		if tokenOK(r) || !authEnabled() || validSession(r) {
			serveSubscription(w, r)
			return
		}
		// 订阅是机器在读，不是人。返回 HTML 登录页只会让客户端报
		// `cannot unmarshal !!str '<html>' into config.RawConfig`——
		// 完全看不出是 token 的问题。这里必须回纯文本。
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, "401 token 无效或缺失\n\n请到管理面板「订阅地址」点「复制」取完整链接，不要手打。\n完整格式：https://<你的域名>/sub?token=<你的token>\n")
	})

	// 坚果云 WebDAV 订阅镜像：服务端带凭据回源，前端只看到本域路径。
	// 坚果云不支持匿名直链，凭据必须留在 VPS。
	// 坚果云 WebDAV 订阅镜像：服务端带凭据回源，前端只看到本域路径。
	// 🔴 必须校验 token：这个路径原先完全公开，谁知道域名 + 文件名就能把整份
	//    节点配置拉走（含 UUID / 密码 / REALITY 公钥）。和 /sub 同一套校验。
	mux.HandleFunc("/mirror/", func(w http.ResponseWriter, r *http.Request) {
		if !tokenOK(r) && authEnabled() && !validSession(r) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, "401 token 无效或缺失\n")
			return
		}
		mirrorHandler(w, r)
	})
	// 规则集：mihomo 按需拉取，带 token 即放行。
	mux.HandleFunc("/rules/", func(w http.ResponseWriter, r *http.Request) {
		if !tokenOK(r) && authEnabled() && !validSession(r) {
			renderRestricted(w, r)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/rules/")
		b64, ok := inlineSRS[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		data, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			http.Error(w, "bad bundle", 500)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		w.Write(data)
	})

	// ---- 健康检查 ----
	mux.HandleFunc("/healthz", healthHandler)

	// ---- 已删除的页面：显式 404 ----
	// 不能用 3xx：前置 Worker 只放行 2xx/4xx，3xx 会被判为上游故障变 502。
	mux.HandleFunc("/info", goneInfoHandler)

	// ---- 旧路径兼容：全部 302 到新地址 ----
	// /vpn 与 /vpn/* 都交给同一个函数，保证 /vpn?token=… 不会丢 query。
	mux.HandleFunc("/vpn", legacyVPNRedirect)
	mux.HandleFunc("/vpn/", legacyVPNRedirect)

	// 单一监听：0.0.0.0:9506。
	// 同一个 handler 同时服务两条入口：
	//   1) 客户端直连 http://<your-vps-ip>:9506/vpn  （不经 CDN）
	//   2) 反代或隧道回源 http://127.0.0.1:9506/vpn
	addr := cfg.PublicListen
	if addr == "" {
		addr = "0.0.0.0:9506"
	}
	log.Printf("subd listening on %s (host=%s, nodes=%d)", addr, config_host(), len(cfg.Nodes)*2)
	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      60 * time.Second,
	}
	log.Fatal(srv.ListenAndServe())
}
