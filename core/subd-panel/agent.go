// 代理访问统计：读取 /var/lib/agentstats/agent-stats.json（常驻采集器每 15 秒累积）。
//
// 口径（页面文案必须与此一致）：
//   · 数据来自 sing-box Clash API 的 /connections 快照，是**连接级**统计
//   · 来源 = VPS实际观察到的客户端/上游中继IP；IP不等于用户或物理设备
//   · 域名来自连接的 host 字段（DNS 域名）；IP 直连的流量归到「（IP 直连）」
//   · 看不到完整 URL、看不到 HTTPS 内容 —— 这需要 TLS 中间人，不做

package main

import (
	"encoding/json"
	"fmt"
	"html"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	agentStatsPath = "/var/lib/agentstats/agent-stats.json"
	agentRatePath  = "/var/lib/agentstats/rate.json"
)

type agentBucket struct {
	N    int   `json:"n"`
	Up   int64 `json:"up"`
	Down int64 `json:"down"`
}

type agentRec struct {
	Up       int64          `json:"up"`
	Down     int64          `json:"down"`
	Conns    int            `json:"conns"`
	First    string         `json:"first"`
	Last     string         `json:"last"`
	Active   int            `json:"active"`
	Hosts    map[string]int `json:"hosts"`
	Inbounds map[string]int `json:"inbounds"`
}

type agentStats struct {
	Version   int                 `json:"version"`
	Updated   string              `json:"updated"`
	Started   string              `json:"started"`
	Active    int                 `json:"active"`
	ActiveIPs int                 `json:"active_ips"`
	IPs       map[string]agentRec `json:"ips"`
	Totals    struct {
		Up    int64 `json:"up"`
		Down  int64 `json:"down"`
		Conns int   `json:"conns"`
	} `json:"totals"`
	Hosts    map[string]agentBucket `json:"hosts"`
	Rules    map[string]agentBucket `json:"rules"`
	Chains   map[string]agentBucket `json:"chains"`
	Inbounds map[string]agentBucket `json:"inbounds"`
	Hourly   map[string]agentBucket `json:"hourly"`
}

type agentRate struct {
	TS        string `json:"ts"`
	UpBps     int64  `json:"up_bps"`
	DownBps   int64  `json:"down_bps"`
	Active    int    `json:"active"`
	ActiveIPs int    `json:"active_ips"`
}

func loadAgentStats() agentStats {
	var s agentStats
	b, err := os.ReadFile(agentStatsPath)
	if err != nil {
		return s
	}
	_ = json.Unmarshal(b, &s)
	return s
}

func loadAgentRate() agentRate {
	var r agentRate
	b, err := os.ReadFile(agentRatePath)
	if err != nil {
		return r
	}
	_ = json.Unmarshal(b, &r)
	return r
}

func parseBJ(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, false
	}
	return t.In(bjLoc), true
}

// maskIP 对 IP 打码，避免截图外传时暴露完整地址。
func maskIP(ip string) string {
	if strings.Contains(ip, ":") {
		parts := strings.Split(ip, ":")
		if len(parts) > 2 {
			return parts[0] + ":" + parts[1] + ":…"
		}
		return ip
	}
	parts := strings.Split(ip, ".")
	if len(parts) == 4 {
		return parts[0] + "." + parts[1] + "." + parts[2] + ".x"
	}
	return ip
}

type ipRow struct {
	IP       string
	Up       int64
	Down     int64
	Total    int64
	Conns    int
	Active   int
	Last     time.Time
	First    time.Time
	Geo      sourceGeo
	Inbounds map[string]int
	Hosts    []hostRow
}

type hostRow struct {
	Name  string
	Count int
}

func agentRows(st agentStats) []ipRow {
	rows := make([]ipRow, 0, len(st.IPs))
	geo := loadSourceGeo()
	for ip, r := range st.IPs {
		row := ipRow{IP: ip, Up: r.Up, Down: r.Down, Total: r.Up + r.Down,
			Conns: r.Conns, Active: r.Active, Geo: geo.Entries[ip], Inbounds: r.Inbounds}
		if t, ok := parseBJ(r.First); ok {
			row.First = t
		}
		if t, ok := parseBJ(r.Last); ok {
			row.Last = t
		}
		for h, c := range r.Hosts {
			row.Hosts = append(row.Hosts, hostRow{Name: h, Count: c})
		}
		sort.Slice(row.Hosts, func(i, j int) bool {
			if row.Hosts[i].Count != row.Hosts[j].Count {
				return row.Hosts[i].Count > row.Hosts[j].Count
			}
			return row.Hosts[i].Name < row.Hosts[j].Name
		})
		if len(row.Hosts) > 8 {
			row.Hosts = row.Hosts[:8]
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Active != rows[j].Active {
			return rows[i].Active > rows[j].Active
		}
		return rows[i].Total > rows[j].Total
	})
	return rows
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// agentTableHTML 只展示实际接入来源，不把目的地址混入来源定位。
func agentTableHTML(rows []ipRow) string {
	if len(rows) == 0 {
		return `<tr><td colspan="9" class="h-sub empty-note">暂无接入记录；采集器按实际连接快照记录。</td></tr>`
	}
	var b strings.Builder
	for _, r := range rows {
		first, last := "—", "—"
		if !r.First.IsZero() {
			first = r.First.Format("01-02 15:04")
		}
		if !r.Last.IsZero() {
			last = r.Last.Format("01-02 15:04")
		}
		state := `<span class="pill neu">当前无连接</span>`
		if r.Active > 0 {
			state = fmt.Sprintf(`<span class="pill ok">在线 %d</span>`, r.Active)
		}
		protocols := make([]string, 0, len(r.Inbounds))
		for p := range r.Inbounds {
			protocols = append(protocols, p)
		}
		sort.Strings(protocols)
		ingress := strings.Join(protocols, " / ")
		if ingress == "" {
			ingress = "历史未记录"
		}
		fmt.Fprintf(&b, `<tr><td class="mono">%s<small class="source-meta">%s</small></td><td>%s</td><td class="source-location">%s</td><td class="h-sub">%s</td><td class="mono">%s</td><td class="num mono up">%s</td><td class="num mono down">%s</td><td class="num">%d</td><td class="mono">%s<small class="source-meta">首次 %s</small></td></tr>`, html.EscapeString(r.IP), sourceAddressFamily(r.IP), state, sourceGeoHTML(r.IP, r.Geo), html.EscapeString(ingress), html.EscapeString(sourceNetwork(r.IP, r.Geo)), humanSize(r.Up), humanSize(r.Down), r.Conns, last, first)
	}
	return b.String()
}

// agentDestinationTableHTML 将访问目标与来源分开，旧快照次数不是HTTP请求数。
func agentDestinationTableHTML(st agentStats) string {
	type target struct {
		Name    string
		Bucket  agentBucket
		Sources []string
	}
	items := make([]target, 0, len(st.Hosts))
	for name, bucket := range st.Hosts {
		row := target{Name: name, Bucket: bucket}
		for ip, rec := range st.IPs {
			if rec.Hosts[name] > 0 {
				row.Sources = append(row.Sources, ip)
			}
		}
		sort.Strings(row.Sources)
		items = append(items, row)
	}
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i].Bucket.Up+items[i].Bucket.Down, items[j].Bucket.Up+items[j].Bucket.Down
		if a != b {
			return a > b
		}
		return items[i].Name < items[j].Name
	})
	if len(items) == 0 {
		return `<tr><td colspan="5" class="h-sub empty-note">暂无访问目标记录。</td></tr>`
	}
	var b strings.Builder
	for i, row := range items {
		if i >= 100 {
			break
		}
		sources := "—"
		if len(row.Sources) > 0 {
			sources = html.EscapeString(strings.Join(row.Sources, " · "))
			if len(row.Sources) > 3 {
				sources = `<details><summary>` + strconv.Itoa(len(row.Sources)) + ` 个来源</summary><span class="mono source-ips">` + sources + `</span></details>`
			}
		}
		fmt.Fprintf(&b, `<tr><td class="mono source-target">%s</td><td class="num mono up">%s</td><td class="num mono down">%s</td><td class="num">%d</td><td class="mono source-ips">%s</td></tr>`, html.EscapeString(row.Name), humanSize(row.Bucket.Up), humanSize(row.Bucket.Down), row.Bucket.N, sources)
	}
	return b.String()
}

// agentBarsHTML 流量排行：上行为暖色、下行为冷色，堆叠显示。
func agentBarsHTML(rows []ipRow) string {
	if len(rows) == 0 {
		return `<p class="h-sub">暂无数据</p>`
	}
	var max int64
	for _, r := range rows {
		if r.Total > max {
			max = r.Total
		}
	}
	if max == 0 {
		return `<p class="h-sub">暂无流量</p>`
	}
	var b strings.Builder
	for i, r := range rows {
		if i >= 10 {
			break
		}
		wTotal := float64(r.Total) / float64(max) * 100
		wUp := 0.0
		if r.Total > 0 {
			wUp = wTotal * float64(r.Up) / float64(r.Total)
		}
		fmt.Fprintf(&b, `<div class="ab-row">
			<span class="ab-k mono" title="%s">%s</span>
			<span class="ab-bar"><i class="up" style="width:%.2f%%"></i><i class="down" style="width:%.2f%%"></i></span>
			<span class="ab-v mono">%s</span>
		</div>`, html.EscapeString(r.IP), html.EscapeString(r.IP),
			wUp, wTotal-wUp, humanSize(r.Total))
	}
	return b.String()
}

// agentHourlyHTML 近 24 小时流量柱状图，hover 出数值。
func agentHourlyHTML(st agentStats) string {
	if len(st.Hourly) == 0 {
		return `<p class="h-sub">暂无数据</p>`
	}
	now := time.Now().In(bjLoc)
	keys := make([]string, 0, 24)
	vals := make([]agentBucket, 0, 24)
	for i := 23; i >= 0; i-- {
		k := now.Add(-time.Duration(i) * time.Hour).Format("01-02 15")
		keys = append(keys, k)
		vals = append(vals, st.Hourly[k])
	}
	var max, min int64
	min = -1
	for _, v := range vals {
		t := v.Up + v.Down
		if t > max {
			max = t
		}
		if min < 0 || t < min {
			min = t
		}
	}
	if max == 0 {
		return `<p class="h-sub">最近 24 小时没有流量</p>`
	}
	if min < 0 {
		min = 0
	}
	// 基线取「最小值的 70%」：真实流量的最小值往往远大于 0，
	// 若从 0 起算，各柱高度几乎一样、看不出起伏。
	// 从 min*0.7 起算能把差异放大，同时不会让低峰贴地。
	base := float64(min) * 0.7
	span := float64(max) - base
	if span <= 0 {
		span = float64(max)
		base = 0
	}
	var b strings.Builder
	b.WriteString(`<div class="spark hourly">`)
	for i, v := range vals {
		tot := v.Up + v.Down
		h := 6
		if tot > 0 {
			h = 6 + int((float64(tot)-base)/span*94)
			if h < 6 {
				h = 6
			}
			if h > 100 {
				h = 100
			}
		}
		b.WriteString(fmt.Sprintf(
			`<i style="height:%d%%" data-t="%s" data-v="%s" title="%s · %s"></i>`,
			h, keys[i], humanSize(tot), keys[i], humanSize(tot)))
	}
	b.WriteString(`<b class="spark-tip" hidden></b></div>`)
	fmt.Fprintf(&b, `<div class="spark-x"><span>%s</span><span class="h-sub">峰值 %s</span><span>%s</span></div>`,
		keys[0], humanSize(max), keys[len(keys)-1])
	return b.String()
}

// bucketListHTML 通用分布列表（域名/规则/出口/入站）。
// 用不同色相区分"入口"类与"出口"类，避免同类信息视觉上糊成一片。
func bucketListHTML(m map[string]agentBucket, limit int, tone string) string {
	if len(m) == 0 {
		return `<p class="h-sub">暂无数据</p>`
	}
	type kv struct {
		K string
		B agentBucket
	}
	list := make([]kv, 0, len(m))
	var maxV int64
	for k, v := range m {
		list = append(list, kv{k, v})
		if t := v.Up + v.Down; t > maxV {
			maxV = t
		}
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i].B.Up+list[i].B.Down, list[j].B.Up+list[j].B.Down
		if a != b {
			return a > b
		}
		return list[i].K < list[j].K
	})
	if len(list) > limit {
		list = list[:limit]
	}
	var b strings.Builder
	b.WriteString(`<ul class="blist tone-` + tone + `">`)
	for _, x := range list {
		tot := x.B.Up + x.B.Down
		w := 1.0
		if maxV > 0 {
			w = float64(tot) / float64(maxV) * 100
		}
		if w < 1 {
			w = 1
		}
		fmt.Fprintf(&b, `<li>
			<span class="bl-name" title="%s">%s</span>
			<span class="bl-bar"><i style="width:%.1f%%"></i></span>
			<span class="bl-n">%d</span>
			<span class="bl-v mono">%s</span>
		</li>`, html.EscapeString(x.K), html.EscapeString(truncate(x.K, 30)),
			w, x.B.N, humanSize(tot))
	}
	b.WriteString(`</ul>`)
	return b.String()
}

// agentLegendHTML 上下行图例
func agentLegendHTML() string {
	return `<span class="legend"><i class="up"></i>上行</span><span class="legend"><i class="down"></i>下行</span>`
}

// agentIPCount / agentActiveText 等小工具
func agentUpdatedText(s string) string {
	if t, ok := parseBJ(s); ok {
		return t.Format("01-02 15:04")
	}
	return "—"
}

func itoa(n int) string { return strconv.Itoa(n) }
