package main

import (
	"fmt"
	"html"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func siteHasIPv6() bool {
	if strings.TrimSpace(cfg.PublicIPv6) != "" {
		return true
	}
	for _, n := range cfg.Nodes {
		if strings.TrimSpace(n.Host6) != "" {
			return true
		}
	}
	return false
}

func epFamilyLabel(ep nodeEP) string {
	if ep.Suffix == "-v6" {
		return "IPv6"
	}
	if ip := net.ParseIP(ep.Host); ip != nil {
		if ip.To4() != nil {
			return "IPv4"
		}
		return "IPv6"
	}
	if siteHasIPv6() {
		return "双栈"
	}
	return "IPv4"
}

func directProxyHost() string {
	if base := strings.TrimSpace(cfg.DirectSubBase); base != "" {
		if u, err := url.Parse(base); err == nil && u.Hostname() != "" {
			return u.Hostname()
		}
	}
	if h := strings.TrimSpace(cfg.DirectSubHost); h != "" {
		return h
	}
	if h := strings.TrimSpace(cfg.NodeDomain); h != "" {
		return h
	}
	return config_host()
}

func renderSideCopyField(val, title string) string {
	escVal := html.EscapeString(val)
	escTitle := html.EscapeString(title)
	return fmt.Sprintf(
		`<code class="copy-field sb-copy" data-copy="%s" role="button" tabindex="0" title="%s"><span class="txt">%s</span><span class="copy-hint">复制</span></code>`,
		escVal, escTitle, escVal,
	)
}

// renderProxyLinksCard 合并所有协议直连链接（HY2 / VLESS / SOCKS5 / HTTP / HTTPS）到同一张「代理链接」卡片。
func renderProxyLinksCard() string {
	eps := nodeEPs()
	user := strings.TrimSpace(cfg.ProxyUsername)
	pass := strings.TrimSpace(cfg.ProxyPassword)
	hasProxyPorts := user != "" && pass != ""
	if len(eps) == 0 && !hasProxyPorts {
		return ""
	}

	var rowsHTML strings.Builder

	if len(eps) > 0 {
		var v4EP, v6EP *nodeEP
		for i := range eps {
			ep := eps[i]
			if epFamilyLabel(ep) == "IPv6" {
				if v6EP == nil {
					v6EP = &ep
				}
			} else if v4EP == nil {
				v4EP = &ep
			}
		}
		if v4EP == nil {
			v4EP = &eps[0]
		}

		dualHost := directProxyHost()
		hasDualDomain := dualHost != "" && net.ParseIP(dualHost) == nil
		mergedEP := *v4EP
		famLabel := "IPv4"
		if siteHasIPv6() {
			if hasDualDomain {
				mergedEP = nodeEP{Node: v4EP.Node, Host: dualHost}
				famLabel = "双栈"
			} else if v6EP != nil {
				famLabel = "双栈"
			}
		}

		hy2Main := mergedEP.hy2Link()
		vlessMain := mergedEP.vlessLink()

		renderFamPills := func(v4Link, v6Link string) string {
			if v6EP == nil || v4Link == v6Link {
				return ""
			}
			return fmt.Sprintf(
				`<span class="fam-pills"><button type="button" class="fam-pill" data-copy="%s" title="复制纯 IPv4 节点">v4<span class="copy-hint">v4</span></button><button type="button" class="fam-pill" data-copy="%s" title="复制纯 IPv6 节点">v6<span class="copy-hint">v6</span></button></span>`,
				html.EscapeString(v4Link), html.EscapeString(v6Link),
			)
		}

		hy2Pills := ""
		vlessPills := ""
		if v6EP != nil {
			hy2Pills = renderFamPills(v4EP.hy2Link(), v6EP.hy2Link())
			vlessPills = renderFamPills(v4EP.vlessLink(), v6EP.vlessLink())
		}

		rowsHTML.WriteString(`<div class="sb-proto-row">`)
		rowsHTML.WriteString(fmt.Sprintf(
			`<div class="sb-proto-top"><span class="sb-proto-left"><span class="proto-badge proto-hy2">HY2</span><span class="proto-meta">UDP · %s · :%d</span></span>%s</div>`,
			html.EscapeString(famLabel), mergedEP.Node.Port, hy2Pills,
		))
		rowsHTML.WriteString(renderSideCopyField(hy2Main, "点击复制 HY2 节点链接"))
		rowsHTML.WriteString(`</div>`)

		rowsHTML.WriteString(`<div class="sb-proto-row">`)
		rowsHTML.WriteString(fmt.Sprintf(
			`<div class="sb-proto-top"><span class="sb-proto-left"><span class="proto-badge proto-vless">VLESS</span><span class="proto-meta">TCP Reality · %s · :%d</span></span>%s</div>`,
			html.EscapeString(famLabel), mergedEP.Node.Port, vlessPills,
		))
		rowsHTML.WriteString(renderSideCopyField(vlessMain, "点击复制 VLESS 节点链接"))
		rowsHTML.WriteString(`</div>`)
	}

	if hasProxyPorts {
		mp := mixedProxyPort()
		mpStr := strconv.Itoa(mp)
		httpsPort := cfg.HTTPSProxyPort
		host := directProxyHost()
		auth := url.UserPassword(user, pass).String()
		socksURI := fmt.Sprintf("socks5://%s@%s:%d", auth, host, mp)
		httpURI := fmt.Sprintf("http://%s@%s:%d", auth, host, mp)

		portRows := []struct{ cls, label, meta, uri string }{
			{"proto-socks5", "SOCKS5", "端口 " + mpStr + " · TCP/UDP", socksURI},
			{"proto-http", "HTTP", "端口 " + mpStr + " · HTTP / CONNECT", httpURI},
		}
		if httpsPort > 0 {
			httpsURI := fmt.Sprintf("https://%s@%s:%d", auth, host, httpsPort)
			portRows = append(portRows, struct{ cls, label, meta, uri string }{
				"proto-https", "HTTPS", "端口 " + strconv.Itoa(httpsPort) + " · TLS 加密", httpsURI,
			})
		}
		for _, r := range portRows {
			rowsHTML.WriteString(`<div class="sb-proto-row">`)
			rowsHTML.WriteString(fmt.Sprintf(
				`<div class="sb-proto-top"><span class="sb-proto-left"><span class="proto-badge %s">%s</span><span class="proto-meta">%s</span></span></div>`,
				r.cls, r.label, html.EscapeString(r.meta),
			))
			rowsHTML.WriteString(renderSideCopyField(r.uri, "点击复制 "+r.label+" 代理链接"))
			rowsHTML.WriteString(`</div>`)
		}
	}

	var b strings.Builder
	b.WriteString(`<section class="sb-card" aria-label="代理链接">`)
	b.WriteString(`<div class="sb-head"><h3>代理链接</h3><span class="sb-sub">点击单项一键复制</span></div><div class="sb-proto-list">`)
	b.WriteString(rowsHTML.String())
	b.WriteString(`</div></section>`)
	return b.String()
}

// renderProxyCredentialsCard 独立展示「服务器 / 端口 / 用户名 / 密码」方便手动填写。
func renderProxyCredentialsCard() string {
	user := strings.TrimSpace(cfg.ProxyUsername)
	pass := strings.TrimSpace(cfg.ProxyPassword)
	if user == "" || pass == "" {
		return ""
	}
	host := directProxyHost()
	mpStr := strconv.Itoa(mixedProxyPort())
	portLabel := mpStr
	if cfg.HTTPSProxyPort > 0 {
		portLabel = mpStr + " / " + strconv.Itoa(cfg.HTTPSProxyPort)
	}
	var b strings.Builder
	b.WriteString(`<section class="sb-card" aria-label="代理凭据">`)
	b.WriteString(`<div class="sb-head"><h3>代理凭据</h3><span class="sb-sub">手动配置用</span></div>`)
	b.WriteString(`<div class="cred-grid" style="padding-top:0;border-top:0">`)
	creds := []struct{ k, v, cp string }{
		{"服务器", host, host},
		{"端口", portLabel, mpStr},
		{"用户名", user, user},
		{"密码", pass, pass},
	}
	for _, c := range creds {
		b.WriteString(fmt.Sprintf(
			`<button type="button" class="cred-pill" data-copy="%s" title="点击复制%s"><span class="cred-k">%s</span><span class="cred-v">%s</span><span class="copy-hint">复制</span></button>`,
			html.EscapeString(c.cp), html.EscapeString(c.k), html.EscapeString(c.k), html.EscapeString(c.v),
		))
	}
	b.WriteString(`</div></section>`)
	return b.String()
}

func renderQRCard(subURL string) string {
	type qrOpt struct {
		label string
		url   string
		cap   string
	}
	var opts []qrOpt
	if subURL != "" {
		opts = append(opts, qrOpt{"订阅", subURL, "Clash / Shadowrocket / sing-box 扫码导入订阅"})
	}
	if eps := nodeEPs(); len(eps) > 0 {
		opts = append(opts, qrOpt{"HY2", eps[0].hy2Link(), "扫码直接导入 Hysteria2 节点"})
		opts = append(opts, qrOpt{"VLESS", eps[0].vlessLink(), "扫码直接导入 VLESS Reality 节点"})
	}
	if len(opts) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString(`<section class="sb-card sb-qr-card" aria-label="扫码导入">`)
	b.WriteString(`<div class="sb-head"><h3>扫码导入</h3><div class="qr-tabs" role="tablist">`)
	for i, o := range opts {
		active := "false"
		cls := "qr-tab"
		if i == 0 {
			active = "true"
			cls = "qr-tab active"
		}
		b.WriteString(fmt.Sprintf(
			`<button type="button" class="%s" data-qr-url="%s" data-qr-cap="%s" aria-pressed="%s">%s</button>`,
			cls, html.EscapeString(o.url), html.EscapeString(o.cap), active, html.EscapeString(o.label),
		))
	}
	b.WriteString(`</div></div>`)
	b.WriteString(`<div class="sb-qr-body">`)
	b.WriteString(fmt.Sprintf(`<div class="box qrbox" id="sb-qr-box" data-url="%s"></div>`, html.EscapeString(opts[0].url)))
	b.WriteString(fmt.Sprintf(`<div class="sb-qr-cap" id="sb-qr-cap">%s</div>`, html.EscapeString(opts[0].cap)))
	b.WriteString(`</div></section>`)
	return b.String()
}

type outboundGuardState struct {
	UsedBytes      int64   `json:"used_bytes"`
	CapBytes       int64   `json:"cap_bytes"`
	RemainingBytes int64   `json:"remaining_bytes"`
	Percent        float64 `json:"percent"`
	Action         string  `json:"action"`
	NextResetAt    string  `json:"next_reset_at"`
	Timezone       string  `json:"timezone"`
}

func renderOutboundGuardCard() string {
	if !pluginEnabled("outbound-guard") {
		return ""
	}
	st, ok := readOutboundGuardState(outboundGuardStatePath())
	if !ok {
		return ""
	}
	const gib = 1024.0 * 1024.0 * 1024.0
	capGiB := float64(st.CapBytes) / gib
	usedGiB := float64(st.UsedBytes) / gib
	remGiB := float64(st.RemainingBytes) / gib
	if remGiB < 0 {
		remGiB = 0
	}
	pct := st.Percent
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	statusLabel := "保护运行中"
	statusCls := "proto-hy2"
	if st.Action != "" && st.Action != "monitoring" && st.Action != "ok" {
		statusLabel = "已触发保护"
		statusCls = "proto-http"
	}
	resetStr := "每月 1 日"
	if t, err := time.Parse(time.RFC3339, st.NextResetAt); err == nil {
		resetStr = t.In(bjLoc).Format("2006-01-02")
	}
	return fmt.Sprintf(`<section class="sb-card" aria-label="出站保护">
<div class="sb-head"><h3>出站保护</h3><span class="proto-badge %s">%s</span></div>
<div class="guard-meter-row"><b>%.2f</b><span> / %.0f GiB（剩余 %.2f GiB）</span></div>
<div class="meter"><i style="width:%.2f%%"></i></div>
<div class="guard-meta-grid"><span>达到上限自动暂停代理</span><span>下次重置 %s</span></div>
</section>`, statusCls, statusLabel, usedGiB, capGiB, remGiB, pct, html.EscapeString(resetStr))
}

func hasPublicDirectPort() bool {
	addr := strings.TrimSpace(cfg.PublicListen)
	if addr == "" {
		return false
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	host = strings.Trim(host, "[]")
	return host != "127.0.0.1" && host != "localhost" && host != "::1"
}

func renderSubscriptionCard(subDomain, subHost, subV4, subDirect, subClash, subSingbox, wdClash, wdSingbox string) string {
	var b strings.Builder

	// 当本机 PublicListen 对外开放（如 0.0.0.0:9506 / 1106）时，主区直接下发 IPv4 / IPv6 直连地址，
	// 避免节点域名（如 node.example.com）A/AAAA 落在 Cloudflare 分片引起双栈摇摆；
	// 当仅监听回环 127.0.0.1（如经 Nginx 443 反代的节点）时，主区保留域名直连与 Cloudflare 入口，
	// 避免下发不可达的 :9506 裸 IP 链接。
	publicDirect := hasPublicDirectPort()
	v4URL, v6URL := "", ""
	if publicDirect {
		switch {
		case subV4 != "" && subDirect != "" && subV4 != subDirect:
			v4URL, v6URL = subV4, subDirect
		case subDirect != "":
			v4URL = subDirect
		}
	}

	b.WriteString(`<section class="sb-card" aria-label="客户端订阅">`)
	b.WriteString(`<div class="sb-head"><h3>客户端订阅</h3><span class="sb-sub">Clash · sing-box 自适应</span></div>`)
	b.WriteString(`<div class="sb-proto-list">`)
	if publicDirect {
		if v4URL != "" {
			b.WriteString(`<div class="sb-proto-row"><div class="sb-proto-top"><span class="sub-chip">IPv4 直连</span></div>` +
				renderSideCopyField(v4URL, "点击复制 IPv4 直连订阅地址") + `</div>`)
		}
		if v6URL != "" {
			b.WriteString(`<div class="sb-proto-row"><div class="sb-proto-top"><span class="sub-chip">IPv6 直连</span></div>` +
				renderSideCopyField(v6URL, "点击复制 IPv6 直连订阅地址") + `</div>`)
		}
		if subHost != "" && !cfg.DirectOnly {
			b.WriteString(`<div class="sb-proto-row"><div class="sb-proto-top"><span class="sub-chip sub-chip-cf">Cloudflare 加速</span></div>` +
				renderSideCopyField(subHost, "点击复制 Cloudflare 加速订阅地址") + `</div>`)
		}
		if v4URL == "" && v6URL == "" && subHost == "" && subDomain != "" {
			b.WriteString(`<div class="sb-proto-row"><div class="sb-proto-top"><span class="sub-chip">订阅地址</span></div>` +
				renderSideCopyField(subDomain, "点击复制订阅地址") + `</div>`)
		}
	} else {
		directLabel := "域名直连"
		if siteHasIPv6() {
			directLabel = "域名双栈直连"
		}
		primaryDomain := subDomain
		if primaryDomain == "" {
			primaryDomain = subHost
		}
		if primaryDomain != "" {
			b.WriteString(`<div class="sb-proto-row"><div class="sb-proto-top"><span class="sub-chip">` + directLabel + `</span></div>` +
				renderSideCopyField(primaryDomain, "点击复制"+directLabel+"订阅地址") + `</div>`)
		}
		if subHost != "" && !cfg.DirectOnly && subHost != primaryDomain {
			b.WriteString(`<div class="sb-proto-row"><div class="sb-proto-top"><span class="sub-chip sub-chip-cf">Cloudflare 加速</span></div>` +
				renderSideCopyField(subHost, "点击复制 Cloudflare 加速订阅地址") + `</div>`)
		}
	}
	b.WriteString(`</div>`)

	b.WriteString(`<div class="sb-actions">`)
	b.WriteString(fmt.Sprintf(`<a class="btn sb-btn" href="clash://install-config?url=%s">一键导入 Clash</a>`, url.QueryEscape(subClash)))
	b.WriteString(fmt.Sprintf(`<a class="btn quiet sb-btn" href="%s">Clash YAML</a>`, html.EscapeString(subClash)))
	b.WriteString(fmt.Sprintf(`<a class="btn quiet sb-btn" href="%s">sing-box</a>`, html.EscapeString(subSingbox)))
	b.WriteString(`</div>`)

	// 坚果云镜像：Clash 与 sing-box 同一行并排
	if wdClash != "" || wdSingbox != "" {
		b.WriteString(`<div class="sb-mirror-bar"><span class="sb-backup-k">坚果云</span><div class="sb-mirror-pills">`)
		if wdClash != "" {
			b.WriteString(fmt.Sprintf(`<span class="sb-mirror-chip"><b>Clash</b><a href="%s" rel="noreferrer">下载</a><button type="button" data-copy="%s">复制<span class="copy-hint">复制</span></button></span>`, html.EscapeString(wdClash), html.EscapeString(wdClash)))
		}
		if wdSingbox != "" {
			b.WriteString(fmt.Sprintf(`<span class="sb-mirror-chip"><b>sing-box</b><a href="%s" rel="noreferrer">下载</a><button type="button" data-copy="%s">复制<span class="copy-hint">复制</span></button></span>`, html.EscapeString(wdSingbox), html.EscapeString(wdSingbox)))
		}
		b.WriteString(`</div></div>`)
	}

	// 备用入口（折叠）：主区已经给出 IP 直连时，这里保留域名入口做兜底。
	// 仅在 publicDirect 模式且跟主区任何一条都不同时才出现，避免重复占位。
	var backups []string
	if publicDirect && subDomain != "" && subDomain != v4URL && subDomain != v6URL && subDomain != subHost {
		backups = append(backups, `<div class="sb-backup-row"><span class="sb-backup-k">域名直连</span>`+
			renderSideCopyField(subDomain, "复制域名直连订阅（IP 直连不通时兜底）")+`</div>`)
	}
	if len(backups) > 0 {
		b.WriteString(`<details class="sb-fold"><summary>域名直连备用入口</summary><div class="sb-fold-body">`)
		for _, item := range backups {
			b.WriteString(item)
		}
		b.WriteString(`</div></details>`)
	}
	b.WriteString(`</section>`)
	return b.String()
}
