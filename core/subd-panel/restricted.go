// 受限页：未登录访问需要权限的页面时展示。
// 明确告知"需要登录"，而不是把看板渲染出来让人以为页面正常。

package main

import (
	"html"
)

const restrictedPageHTML = `<!DOCTYPE html><html lang="zh-CN"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>需要登录 · VPS 面板</title>
<style>{{CSS}}</style></head><body>
<div class="app">{{NAV}}<main class="content">
  <header class="masthead">
    <div class="row">
      <div>
        <h1>需要登录</h1>
        <p class="meta">此页面仅登录后可见</p>
      </div>
    </div>
  </header>

  <section class="section first">
    <div class="note err" role="alert">
      你正在访问 <span class="mono">{{PATH}}</span>，该页面需要登录。
    </div>
    <div class="side-cap" style="max-width:440px">
      <h2>登录</h2>
      <span class="h-sub">登录后自动回到刚才要访问的页面</span>
      <form method="post" action="/login" class="panel flat">
        <input type="hidden" name="next" value="{{NEXT}}">
        <div class="field">
          <label for="uid">账号</label>
          <input type="text" id="uid" name="username" autocomplete="username" spellcheck="false" required>
        </div>
        <div class="field">
          <label for="pw">密码</label>
          <input type="password" id="pw" name="password" autocomplete="current-password" required>
        </div>
        <button class="btn block filled" type="submit">登录</button>
      </form>
    </div>
  </section>

  <p class="foot">订阅接口不需要登录（客户端只认 token）：<span class="mono">/sub?token=…</span></p>
</main></div>
</body></html>`

// htmlEscape 供模板占位符使用（path / next 可能含特殊字符）。
func htmlEscape(s string) string {
	return html.EscapeString(s)
}
