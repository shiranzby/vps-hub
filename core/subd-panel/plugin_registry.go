package main

import (
	"net/http"
	"sort"
	"strings"
)

// uiSlot 表示插件向页面插槽注入的一块有序 HTML。
type uiSlot struct {
	Order int
	HTML  string
}

// svcPillEntry 表示插件向首页底部「后台服务」栏注入的进程状态项。
type svcPillEntry struct {
	Order int
	Label string
	State string
}

// dashViewCtx 传递首页渲染所需的共享只读上下文给各个插件。
type dashViewCtx struct {
	Signed     bool
	Request    *http.Request
	Status     liveStatus
	SpeedRecs  []speedRec
	LastSpeed  speedRec
	SubDomain  string
	SubHost    string
	SubV4      string
	SubDirect  string
	SubClash   string
	SubSingbox string
	WDClash    string
	WDSingbox  string
	QRCodeURL  string
}

// speedViewCtx 传递 /speed 测速二级页的共享只读上下文给测速类插件。
type speedViewCtx struct {
	Request *http.Request
	BWOn    bool
	LatOn   bool
}

// PanelPlugin 是 vps-hub 链路看板的统一插件接口。
// 任意新功能只需新增 1 个实现该接口的文件并在 init() 中调用 registerPanelPlugin 即可接入。
type PanelPlugin interface {
	ID() string
	Aliases() []string
	DefaultEnabled() bool
	NavItems() []navItem
	RegisterRoutes(mux *http.ServeMux)
	DashboardSlots(ctx *dashViewCtx) []uiSlot
	SidebarSlots(ctx *dashViewCtx) []uiSlot
	SpeedPageSlots(ctx *speedViewCtx) []uiSlot
	SpeedPageScripts(ctx *speedViewCtx) string
	ServicePills(snap liveStatus) []svcPillEntry
	ExtraScripts(ctx *dashViewCtx) string
}

// basePanelPlugin 提供默认空实现，具体插件只需覆写自己关心的插槽与路由。
type basePanelPlugin struct{}

func (basePanelPlugin) Aliases() []string                            { return nil }
func (basePanelPlugin) DefaultEnabled() bool                         { return false }
func (basePanelPlugin) NavItems() []navItem                          { return nil }
func (basePanelPlugin) RegisterRoutes(*http.ServeMux)                {}
func (basePanelPlugin) DashboardSlots(*dashViewCtx) []uiSlot         { return nil }
func (basePanelPlugin) SidebarSlots(*dashViewCtx) []uiSlot           { return nil }
func (basePanelPlugin) SpeedPageSlots(*speedViewCtx) []uiSlot        { return nil }
func (basePanelPlugin) SpeedPageScripts(*speedViewCtx) string        { return "" }
func (basePanelPlugin) ServicePills(liveStatus) []svcPillEntry       { return nil }
func (basePanelPlugin) ExtraScripts(*dashViewCtx) string             { return "" }

var registeredPanelPlugins []PanelPlugin

func registerPanelPlugin(p PanelPlugin) {
	registeredPanelPlugins = append(registeredPanelPlugins, p)
}

func isPanelPluginActive(p PanelPlugin) bool {
	ids := append([]string{p.ID()}, p.Aliases()...)
	if pluginEnabled(ids...) {
		return true
	}
	if p.DefaultEnabled() {
		// 若未显式声明 disabled，默认启用（如 ai-reach / subscription 在未禁用时生效）
		for _, raw := range cfg.EnabledPlugins {
			if strings.EqualFold(strings.TrimSpace(raw), "-"+p.ID()) {
				return false
			}
		}
		return true
	}
	return false
}

func activePanelPlugins() []PanelPlugin {
	var out []PanelPlugin
	for _, p := range registeredPanelPlugins {
		if isPanelPluginActive(p) {
			out = append(out, p)
		}
	}
	return out
}

func registerAllPluginRoutes(mux *http.ServeMux) {
	// 启动时向 mux 注册全部已知插件路由，运行时由 requirePlugin 动态校验开关
	for _, p := range registeredPanelPlugins {
		p.RegisterRoutes(mux)
	}
}

func collectPluginNavItems() []navItem {
	seen := map[string]bool{}
	var out []navItem
	for _, p := range activePanelPlugins() {
		for _, it := range p.NavItems() {
			if seen[it.Href] {
				continue
			}
			seen[it.Href] = true
			out = append(out, it)
		}
	}
	return out
}

func renderOrderedSlots(slots []uiSlot) string {
	sort.SliceStable(slots, func(i, j int) bool { return slots[i].Order < slots[j].Order })
	var b strings.Builder
	for _, s := range slots {
		if s.HTML != "" {
			b.WriteString(s.HTML)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func renderDashboardPluginSlots(ctx *dashViewCtx) (sectionsHTML, scriptsHTML string) {
	var slots []uiSlot
	var scripts strings.Builder
	for _, p := range activePanelPlugins() {
		slots = append(slots, p.DashboardSlots(ctx)...)
		if s := p.ExtraScripts(ctx); s != "" {
			scripts.WriteString(s)
		}
	}
	return renderOrderedSlots(slots), scripts.String()
}

func renderSidebarPluginSlots(ctx *dashViewCtx) string {
	var slots []uiSlot
	for _, p := range activePanelPlugins() {
		slots = append(slots, p.SidebarSlots(ctx)...)
	}
	return `<div class="side-stack">` + renderOrderedSlots(slots) + `</div>`
}

func renderPluginServiceStrip(snap liveStatus) (stripHTML string, activeCount, totalCount int) {
	pills := []svcPillEntry{{Order: 1, Label: "subd", State: snap.Services.Subd}}
	seen := map[string]bool{"subd": true}
	for _, p := range activePanelPlugins() {
		for _, sp := range p.ServicePills(snap) {
			if seen[sp.Label] {
				continue
			}
			seen[sp.Label] = true
			pills = append(pills, sp)
		}
	}
	sort.SliceStable(pills, func(i, j int) bool { return pills[i].Order < pills[j].Order })
	var b strings.Builder
	for _, entry := range pills {
		if entry.State == "active" {
			activeCount++
		}
		b.WriteString("<span>" + entry.Label + " " + svcPill(entry.State) + "</span>")
	}
	return b.String(), activeCount, len(pills)
}
