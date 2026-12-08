package main

import (
	"net/http"
	"strconv"
)

// 1. 订阅与代理右侧栏插件（sing-box）
type singBoxPlugin struct{ basePanelPlugin }

func (singBoxPlugin) ID() string           { return "sing-box" }
func (singBoxPlugin) Aliases() []string    { return []string{"sing-box-web"} }
func (singBoxPlugin) DefaultEnabled() bool { return true }
func (singBoxPlugin) SidebarSlots(ctx *dashViewCtx) []uiSlot {
	if !ctx.Signed {
		return nil
	}
	var slots []uiSlot
	if html := renderSubscriptionCard(ctx.SubDomain, ctx.SubHost, ctx.SubV4, ctx.SubDirect, ctx.SubClash, ctx.SubSingbox, ctx.WDClash, ctx.WDSingbox); html != "" {
		slots = append(slots, uiSlot{Order: 10, HTML: html})
	}
	if html := renderProxyLinksCard(); html != "" {
		slots = append(slots, uiSlot{Order: 20, HTML: html})
	}
	if html := renderProxyCredentialsCard(); html != "" {
		slots = append(slots, uiSlot{Order: 30, HTML: html})
	}
	if html := renderQRCard(ctx.QRCodeURL); html != "" {
		slots = append(slots, uiSlot{Order: 40, HTML: html})
	}
	return slots
}
func (singBoxPlugin) ServicePills(snap liveStatus) []svcPillEntry {
	return []svcPillEntry{{Order: 10, Label: "sing-box", State: snap.Services.Singbox}}
}

// 2. 带宽测速插件（bandwidth-test）
type bandwidthTestPlugin struct{ basePanelPlugin }

func (bandwidthTestPlugin) ID() string        { return "bandwidth-test" }
func (bandwidthTestPlugin) Aliases() []string { return []string{"speed-latency", "speed-latency-web"} }
func (bandwidthTestPlugin) NavItems() []navItem {
	return []navItem{{Href: "/speed", Label: "网络测速", Note: "/speed", Auth: true, Plugins: []string{"bandwidth-test", "latency-probe", "speed-latency", "speed-latency-web"}}}
}
func (bandwidthTestPlugin) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/speed/toggle", requirePlugin([]string{"bandwidth-test", "speed-latency", "speed-latency-web"}, requireAuth(speedToggleHandler)))
}
func (bandwidthTestPlugin) DashboardSlots(ctx *dashViewCtx) []uiSlot {
	html := `<section class="section bandwidth-trend"><div class="section-head"><h2>带宽趋势</h2><div class="bandwidth-actions"><a class="quiet-link" href="/speed">查看测速历史</a>` + speedToggleHTML() + `</div></div><div class="last-speed-summary">` + lastSpeedSummaryHTML(ctx.LastSpeed) + `</div><script type="application/json" id="sp-chart">` + chartJSON(ctx.SpeedRecs, 24) + `</script><div class="chart" data-chart data-h="250"></div></section>`
	return []uiSlot{{Order: 20, HTML: html}}
}
func (bandwidthTestPlugin) SpeedPageSlots(ctx *speedViewCtx) []uiSlot {
	recs := loadSpeed()
	sp := speedRec{}
	if len(recs) > 0 {
		sp = recs[len(recs)-1]
	}
	down, up, total := speedTotals(recs)
	speedMessage := ""
	switch ctx.Request.URL.Query().Get("speed") {
	case "on":
		speedMessage = "已开启自动测速"
	case "off":
		speedMessage = "已关闭自动测速"
	}
	speedMessageBlock := ""
	if speedMessage != "" {
		speedMessageBlock = `<p class="note speed-toggle-message" aria-live="polite">` + speedMessage + `</p>`
	}
	spSrc := sp.CNSrc
	if spSrc == "" {
		spSrc = "—"
	}
	html := `<section class="section first">
    <div class="section-head">
      <h2>最新一轮</h2>
      <span class="h-sub">国内=镜像站 ` + htmlEscape(spSrc) + ` · 国际=Cloudflare 就近 PoP · 最近一轮 ` + htmlEscape(humanTS(sp.TS)) + `</span>
    </div>
    <div class="facts tight">
      <div class="fact"><div class="k">国内下行</div><div class="v">` + factVal(sp.CNMbps, sp.CNCode, "Mbps") + `</div></div>
      <div class="fact"><div class="k">国内上行</div><div class="v">` + factVal(sp.CNUpMbps, sp.CNUpCode, "Mbps") + `</div></div>
      <div class="fact"><div class="k">国内延迟</div><div class="v">` + factVal(sp.CNMs, sp.CNCode, "ms") + `</div></div>
      <div class="fact"><div class="k">国际下行</div><div class="v">` + factVal(sp.HKMbps, sp.HKCode, "Mbps") + `</div></div>
      <div class="fact"><div class="k">国际上行</div><div class="v">` + factVal(sp.UpMbps, sp.UpCode, "Mbps") + `</div></div>
      <div class="fact"><div class="k">国际延迟</div><div class="v">` + factVal(sp.HKMs, sp.HKCode, "ms") + `</div></div>
    </div>
  </section>
  <section class="section speed-usage-section">
    <div class="section-head speed-usage-head"><h2>测速自身消耗</h2>` + speedToggleHTML() + `</div>` + speedMessageBlock + `
    <div class="facts tight">
      <div class="fact"><div class="k">累计下载</div><div class="v">` + humanSize(down) + `</div></div>
      <div class="fact"><div class="k">累计上传</div><div class="v">` + humanSize(up) + `</div></div>
      <div class="fact"><div class="k">合计</div><div class="v">` + humanSize(total) + `</div></div>
      <div class="fact"><div class="k">轮次</div><div class="v">` + strconv.Itoa(len(recs)) + ` 次</div></div>
    </div>
  </section>
  <section class="section">
    <div class="section-head"><h2>趋势对比</h2><span class="h-sub">近 48 轮 · 上=带宽 Mbps / 下=延迟 ms · 点图例可单独开关</span></div>
    <script type="application/json" id="sp-chart">` + chartJSON(recs, 48) + `</script>
    <div class="chart" data-chart data-h="320"></div>
  </section>
  <section class="section">
    <div class="section-head"><h2>历史明细</h2><span class="h-sub">最近 48 轮 · 带宽 Mbps / 延迟 ms · 保留 30 天</span></div>
    <div class="tbl-wrap"><table class="tbl"><thead><tr><th>时间（北京）</th><th class="num">国内下行</th><th class="num">国内上行</th><th class="num">国内延迟</th><th class="num">国际下行</th><th class="num">国际上行</th><th class="num">国际延迟</th></tr></thead><tbody>` + speedRows(recs, 48) + `</tbody></table></div>
  </section>`
	return []uiSlot{{Order: 10, HTML: html}}
}

// 3. 延迟测速插件（latency-probe）
type latencyProbePlugin struct{ basePanelPlugin }

func (latencyProbePlugin) ID() string        { return "latency-probe" }
func (latencyProbePlugin) Aliases() []string { return []string{"speed-latency", "speed-latency-web"} }
func (latencyProbePlugin) NavItems() []navItem {
	return []navItem{{Href: "/speed", Label: "网络测速", Note: "/speed", Auth: true, Plugins: []string{"bandwidth-test", "latency-probe", "speed-latency", "speed-latency-web"}}}
}
func (latencyProbePlugin) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/latency/latest", requirePlugin([]string{"latency-probe", "speed-latency", "speed-latency-web"}, latencyLatestHandler))
	mux.HandleFunc("/api/latency/run", requirePlugin([]string{"latency-probe", "speed-latency", "speed-latency-web"}, requireAuth(latencyRunHandler)))
}
func renderLatencySectionHTML(latency latencySnapshot, title, linkHref, linkLabel, extraCls string) string {
	return `<section class="section latency-section` + extraCls + `" id="latency" aria-labelledby="latency-title">
 <div class="section-head"><h2 id="latency-title">` + title + `</h2><div class="section-head-actions"><span class="h-sub" id="latency-stamp">` + latencyStatusHTML(latency) + `</span><button type="button" class="plain latency-run-button" data-latency-run>立即测试</button><a class="quiet-link" href="` + linkHref + `">` + linkLabel + `</a></div></div>
 <div class="filter-bar latency-filterbar">
  <div class="carrier-filter latency-filters" role="group" aria-label="延迟观测运营商筛选">
   <button type="button" class="filter latency-filter active" data-carrier="all" aria-pressed="true">全部</button>
   <button type="button" class="filter latency-filter" data-carrier="电信" aria-pressed="false">电信</button>
   <button type="button" class="filter latency-filter" data-carrier="联通" aria-pressed="false">联通</button>
   <button type="button" class="filter latency-filter" data-carrier="移动" aria-pressed="false">移动</button>
   <button type="button" class="filter latency-filter" data-carrier="其他" aria-pressed="false">其他</button>
  </div>
  <div class="summary-tabs latency-scope-tabs" role="tablist" aria-label="观测范围">
   <button class="filter active" role="tab" id="latency-china-tab" aria-controls="latency-summary-results" aria-selected="true" data-scope="china">中国地区</button>
   <button class="filter" role="tab" id="latency-overseas-tab" aria-controls="latency-summary-results" aria-selected="false" tabindex="-1" data-scope="overseas">海外地区</button>
  </div>
 </div>
 <script type="application/json" id="latency-data">` + latencyJSON(latency) + `</script>
 <div class="latency-layout">
  <div class="map-panel">
   <div class="map-stage" id="latency-map" aria-label="各地区延迟地图"><div id="myEchart" role="img" aria-label="各地区延迟地图"></div></div>
   <p class="module-note">地图按当前线路的地区平均延迟着色；灰色表示没有观测结果。鼠标悬浮显示 KKCE 风格明细，切换中国/海外时地图同步切换。</p>
  </div>
  <div class="summary-panel">
   <div class="probe-progress latency-progress" id="latency-progress" hidden><span id="latency-progress-label"></span><div class="progress-meter"><progress id="latency-progress-bar" max="100" value="0" aria-label="监测点结果返回进度"></progress><span id="latency-progress-value">0%</span></div><span class="progress-detail" id="latency-progress-detail"></span></div>
   <div class="table-scroll" id="latency-summary-results" role="tabpanel" tabindex="0" aria-labelledby="latency-china-tab">
    <table class="summary-table latency-summary-table"><thead><tr><th id="latency-summary-label">地区 / 运营商</th><th>最快</th><th>最慢</th><th>平均</th></tr></thead><tbody id="latency-summary-body">` + latencySummaryHTML(latency) + `</tbody></table>
   </div>
   <div class="probe-count" id="latency-summary-count">—</div>
   <p class="module-note" id="latency-note">只显示 Worker 最近一次已返回的真实结果；未返回、超时和无观测区域单独保留，不会伪装成 0ms。</p>
  </div>
 </div>
</section>`
}
func latencyMapScriptsHTML() string {
	return `<div class="map-tooltip" id="latency-tooltip" role="dialog" aria-label="地区观测明细" hidden><div id="latency-tooltip-content"></div><button class="plain" id="latency-close-tooltip" type="button" hidden>关闭明细</button></div><script>` + latencyEchartsJS + `</script><script>` + latencyChinaJS + `</script><script>` + latencyWorldJS + `</script>`
}
func (latencyProbePlugin) DashboardSlots(ctx *dashViewCtx) []uiSlot {
	return []uiSlot{{Order: 30, HTML: renderLatencySectionHTML(loadLatencyMonitor(), "各地延迟", "/speed", "查看完整观测结果", "")}}
}
func (latencyProbePlugin) ExtraScripts(*dashViewCtx) string { return latencyMapScriptsHTML() }
func (latencyProbePlugin) SpeedPageSlots(ctx *speedViewCtx) []uiSlot {
	cls := ""
	if !ctx.BWOn {
		cls = " first"
	}
	return []uiSlot{{Order: 20, HTML: renderLatencySectionHTML(loadLatencyMonitor(), "各地延迟观测结果", "/", "返回链路看板", cls)}}
}
func (latencyProbePlugin) SpeedPageScripts(*speedViewCtx) string { return latencyMapScriptsHTML() }

// 4. AI 服务可达性插件（ai-reach）
type aiReachPlugin struct{ basePanelPlugin }

func (aiReachPlugin) ID() string           { return "ai-reach" }
func (aiReachPlugin) DefaultEnabled() bool { return true }
func (aiReachPlugin) DashboardSlots(ctx *dashViewCtx) []uiSlot {
	html := `<section class="section connectivity"><div class="section-head"><h2>AI 服务可达性</h2><span class="h-sub">由 ` + htmlEscape(brandName()) + ` 直接检测 · 每5分钟刷新</span></div><div class="ai-service-list">` + aiServicesHTML() + `</div></section>`
	return []uiSlot{{Order: 40, HTML: html}}
}

// 5. 出站保护插件（outbound-guard，用于 GCP 190 GiB/月等限额保护）
type outboundGuardPlugin struct{ basePanelPlugin }

func (outboundGuardPlugin) ID() string { return "outbound-guard" }
func (outboundGuardPlugin) SidebarSlots(ctx *dashViewCtx) []uiSlot {
	if !ctx.Signed {
		return nil
	}
	if html := renderOutboundGuardCard(); html != "" {
		return []uiSlot{{Order: 50, HTML: html}}
	}
	return nil
}

// 6. NPS 内网穿透插件（nps）
type npsPlugin struct{ basePanelPlugin }

func (npsPlugin) ID() string        { return "nps" }
func (npsPlugin) Aliases() []string { return []string{"nps-web"} }
func (npsPlugin) NavItems() []navItem {
	return []navItem{{Href: "/nps", Label: "内网穿透", Note: "/nps", Auth: true, Plugins: []string{"nps", "nps-web"}}}
}
func (npsPlugin) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/nps", requirePlugin([]string{"nps", "nps-web"}, requireAuth(npsPageHandler)))
	mux.HandleFunc("/api/nps/tunnels", requirePlugin([]string{"nps", "nps-web"}, requireAuth(npsTunnelsAPIHandler)))
	mux.HandleFunc("/api/nps/restart", requirePlugin([]string{"nps", "nps-web"}, requireAuth(npsRestartAPIHandler)))
	mux.HandleFunc("/frp", requirePlugin([]string{"nps", "nps-web"}, legacyRedirect("/nps")))
}
func (npsPlugin) ServicePills(snap liveStatus) []svcPillEntry {
	return []svcPillEntry{{Order: 20, Label: "nps", State: snap.Services.Nps}}
}

// 7. NAS 服务索引插件（nas-index）
type nasIndexPlugin struct{ basePanelPlugin }

func (nasIndexPlugin) ID() string { return "nas-index" }
func (nasIndexPlugin) NavItems() []navItem {
	return []navItem{{Href: "/nas", Label: "NAS 服务索引", Note: "/nas", Auth: true, Plugins: []string{"nas-index"}}}
}
func (nasIndexPlugin) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/nas", requirePlugin([]string{"nas-index"}, requireAuth(nasPageHandler)))
	mux.HandleFunc("/api/services", requirePlugin([]string{"nas-index"}, nasAPIHandler))
}

// 8. 代理访问统计插件（agent-stats）
type agentStatsPlugin struct{ basePanelPlugin }

func (agentStatsPlugin) ID() string { return "agent-stats" }
func (agentStatsPlugin) NavItems() []navItem {
	return []navItem{{Href: "/agent", Label: "代理访问统计", Note: "/agent", Auth: true, Plugins: []string{"agent-stats"}}}
}
func (agentStatsPlugin) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/agent", requirePlugin([]string{"agent-stats"}, requireAuth(agentPageHandler)))
}
func (agentStatsPlugin) ServicePills(snap liveStatus) []svcPillEntry {
	return []svcPillEntry{{Order: 30, Label: "访问统计", State: snap.Services.Agentstats}}
}

// 9. 探针监控插件（shypanel-agent）
type shypanelAgentPlugin struct{ basePanelPlugin }

func (shypanelAgentPlugin) ID() string        { return "shypanel-agent" }
func (shypanelAgentPlugin) Aliases() []string { return []string{"shypanel-agent-web"} }
func (shypanelAgentPlugin) ServicePills(snap liveStatus) []svcPillEntry {
	return []svcPillEntry{{Order: 40, Label: "监控", State: snap.Services.Monitor}}
}

func init() {
	registerPanelPlugin(singBoxPlugin{})
	registerPanelPlugin(npsPlugin{})
	registerPanelPlugin(nasIndexPlugin{})
	registerPanelPlugin(bandwidthTestPlugin{})
	registerPanelPlugin(latencyProbePlugin{})
	registerPanelPlugin(agentStatsPlugin{})
	registerPanelPlugin(aiReachPlugin{})
	registerPanelPlugin(outboundGuardPlugin{})
	registerPanelPlugin(shypanelAgentPlugin{})
	registerPanelPlugin(vpsHubCenterPlugin{})
}
