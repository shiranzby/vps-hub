// 侧边导航：由服务端按当前路径与已安装插件动态生成。
// 链路看板 (/) 与账号设置 (/settings) 属于核心底座，其余二级页面必须安装对应插件后才挂载显示。

package main

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
)

const defaultVPSStatePath = "/etc/vps-hub/vps.json"

type navItem struct {
	Href    string
	Label   string
	Note    string   // 右侧等宽小注记（路径提示）
	Auth    bool     // 是否需要登录
	Plugins []string // 任一插件已安装即显示；为空表示核心常驻菜单
}

// 菜单结构：分组 + 条目。二级导航与对应服务插件严格解耦。
var navGroups = []struct {
	Cap   string
	Items []navItem
}{
	{"看板", []navItem{
		{Href: "/", Label: "链路看板", Note: "/", Auth: false},
		{Href: "/nps", Label: "内网穿透", Note: "/nps", Auth: true, Plugins: []string{"nps", "nps-web"}},
		{Href: "/nas", Label: "NAS 服务索引", Note: "/nas", Auth: true, Plugins: []string{"nas-index"}},
		{Href: "/speed", Label: "网络测速", Note: "/speed", Auth: true, Plugins: []string{"bandwidth-test", "latency-probe", "speed-latency", "speed-latency-web"}},
		{Href: "/agent", Label: "代理访问统计", Note: "/agent", Auth: true, Plugins: []string{"agent-stats"}},
	}},
	{"系统", []navItem{
		{Href: "/settings", Label: "账号设置", Note: "/set", Auth: true},
	}},
}

type vpsStateInstalled struct {
	Installed map[string]struct {
		Enabled *bool `json:"enabled"`
	} `json:"installed"`
}

// enabledPluginSet 返回当前主机已启用的服务插件集合。
// 优先级：
//  1. 显式配置了 cfg.EnabledPlugins（哪怕是空数组 []）时，以其为基线；
//  2. 若配置了 cfg.VpsStateFile，或未显式声明 EnabledPlugins 且默认 /etc/vps-hub/vps.json 存在，
//     同步合并 vps.json 中 installed 键（自动过滤 enabled=false 的项）。
func enabledPluginSet() map[string]bool {
	set := map[string]bool{}
	for _, id := range cfg.EnabledPlugins {
		if norm := strings.ToLower(strings.TrimSpace(id)); norm != "" {
			set[norm] = true
		}
	}
	statePath := strings.TrimSpace(cfg.VpsStateFile)
	if statePath == "" && cfg.EnabledPlugins == nil {
		if _, err := os.Stat(defaultVPSStatePath); err == nil {
			statePath = defaultVPSStatePath
		}
	}
	if statePath != "" {
		if raw, err := os.ReadFile(statePath); err == nil {
			var st vpsStateInstalled
			if json.Unmarshal(raw, &st) == nil {
				for id, meta := range st.Installed {
					if meta.Enabled != nil && !*meta.Enabled {
						continue
					}
					if norm := strings.ToLower(strings.TrimSpace(id)); norm != "" {
						set[norm] = true
					}
				}
			}
		}
	}
	return set
}

// pluginEnabled 判断给定插件 ID 中是否至少有一个已安装启用。
func pluginEnabled(ids ...string) bool {
	if len(ids) == 0 {
		return true
	}
	set := enabledPluginSet()
	for _, id := range ids {
		if set[strings.ToLower(strings.TrimSpace(id))] {
			return true
		}
	}
	return false
}

// requirePlugin 保护按需挂载的二级页面与接口：未安装对应插件时直接返回 404，
// 避免未装服务却暴露空页面或失效接口。
func requirePlugin(plugins []string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !pluginEnabled(plugins...) {
			http.NotFound(w, r)
			return
		}
		next(w, r)
	}
}

// isActive 判断当前路径是否命中菜单项。首页要求精确匹配，
// 否则所有以 "/" 开头的路径都会把首页点亮。
func isActive(href, path string) bool {
	if href == "/" {
		return path == "/" || path == "/index.html"
	}
	return path == href || strings.HasPrefix(path, href+"/")
}

func navItemIconSVG(href string) string {
	paths := map[string]string{
		"/":         "M4 4h16v16H4zM4 10h16",
		"/nps":      "M3 4h7v6H3zM14 14h7v6h-7zM7 10v7h7",
		"/nas":      "M3 7h18v13H3zM3 7V4h7l3 3",
		"/speed":    "M4 19V9m5 10V5m5 14v-7m5 7V3",
		"/agent":    "M3 19h18M5 14l5-6 4 4 6-8",
		"/hub":      "M4 4h7v7H4zM13 4h7v7h-7zM4 13h7v7H4zM13 13h7v7h-7z",
		"/settings": "M4 5h16M4 12h16M4 19h16M8 3v4m8 3v4m-6 3v4",
	}
	p, ok := paths[href]
	if !ok {
		p = "M4 4h16v16H4z"
	}
	return `<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="` + p + `"/></svg>`
}

// renderSidenav 生成 <aside class="sidenav">…</aside>。
// 核心常驻菜单为「链路看板 (/)」与「账号设置 (/settings)」，其余二级导航由已启用的 PanelPlugin 动态注册注入。
func renderSidenav(path string, signed bool) string {
	boardItems := append([]navItem{{Href: "/", Label: "链路看板", Note: "/", Auth: false}}, collectPluginNavItems()...)
	groups := []struct {
		Cap   string
		Items []navItem
	}{
		{"看板", boardItems},
		{"系统", []navItem{{Href: "/settings", Label: "账号设置", Note: "/set", Auth: true}}},
	}

	var b strings.Builder
	b.WriteString(`<aside class="sidenav">`)
	b.WriteString(`<div class="brand"><b style="display:inline-flex;align-items:center;">` + brandFlagHTML() + `` + htmlEscape(brandName()) + `</b><span>` + htmlEscape(primaryHost()) + `</span></div>`)

	for _, g := range groups {
		visible := g.Items
		if len(visible) == 0 {
			continue
		}
		b.WriteString(`<div class="nav-group"><span class="cap">` + g.Cap + `</span>`)
		for _, it := range visible {
			cur := ""
			if isActive(it.Href, path) {
				cur = ` aria-current="page"`
			}
			b.WriteString(`<a class="nav-item" href="` + it.Href + `"` + cur + `>` +
				navItemIconSVG(it.Href) +
				`<span>` + it.Label + `</span>` +
				`<span class="kbd">` + it.Note + `</span></a>`)
		}
		b.WriteString(`</div>`)
	}

	b.WriteString(`<div class="nav-foot">`)
	if signed {
		b.WriteString(`<div class="who">已登录 · <b>` + htmlEscape(navUser()) + `</b></div>`)
		b.WriteString(`<a class="btn quiet sm block" href="/logout">退出</a>`)
	} else {
		b.WriteString(`<div class="who">游客模式</div>`)
		b.WriteString(`<a class="btn quiet sm block" href="/login">登录</a>`)
	}
	b.WriteString(`</div></aside>`)
	return b.String()
}

// navUser 返回当前登录账号名（未配置时给个占位）。
func navUser() string {
	if cfg.AdminUser != "" {
		return cfg.AdminUser
	}
	return "admin"
}

// navSigned 判定用于导航栏的真实登录态。
// 注意不能只看 validSession：退出后 URL 上可能还挂着已作废的 sk，
// 直接渲染会出现"顶栏游客模式、侧栏却写着已登录"的自相矛盾。
func navSigned(r *http.Request) bool {
	if !authEnabled() {
		return true
	}
	return validSession(r)
}
