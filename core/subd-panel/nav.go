// 侧边导航：由服务端按当前路径生成，五个页面共用同一份。
// 只在这里维护菜单结构，避免各页面各写一套导致高亮不一致。

package main

import (
	"net/http"
	"strings"
)

type navItem struct {
	Href  string
	Label string
	Note  string // 右侧等宽小注记（路径提示）
	Auth  bool   // 是否需要登录
}

// 菜单结构：分组 + 条目。加页面只改这里。
var navGroups = []struct {
	Cap   string
	Items []navItem
}{
	{"看板", []navItem{
		{Href: "/", Label: "链路看板", Note: "/", Auth: false},
		{Href: "/nps", Label: "内网穿透", Note: "/nps", Auth: true},
		{Href: "/nas", Label: "NAS 服务索引", Note: "/nas", Auth: true},
		{Href: "/speed", Label: "带宽测速", Note: "/speed", Auth: true},
		{Href: "/agent", Label: "代理访问统计", Note: "/agent", Auth: true},
	}},
	{"系统", []navItem{
		{Href: "/settings", Label: "账号设置", Note: "/set", Auth: true},
	}},
}

// isActive 判断当前路径是否命中菜单项。首页要求精确匹配，
// 否则所有以 "/" 开头的路径都会把首页点亮。
func isActive(href, path string) bool {
	if href == "/" {
		return path == "/" || path == "/index.html"
	}
	return path == href || strings.HasPrefix(path, href+"/")
}

// renderSidenav 生成 <aside class="sidenav">…</aside>。
// signed 决定底部显示"已登录 + 退出"还是"登录"。
func renderSidenav(path string, signed bool) string {
	var b strings.Builder
	b.WriteString(`<aside class="sidenav">`)
	b.WriteString(`<div class="brand"><b>` + htmlEscape(brandName()) + `</b><span>` + htmlEscape(primaryHost()) + `</span></div>`)

	for _, g := range navGroups {
		b.WriteString(`<div class="nav-group"><span class="cap">` + g.Cap + `</span>`)
		for _, it := range g.Items {
			cur := ""
			if isActive(it.Href, path) {
				cur = ` aria-current="page"`
			}
			b.WriteString(`<a class="nav-item" href="` + it.Href + `"` + cur + `>` +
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
