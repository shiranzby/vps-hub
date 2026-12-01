// 坚果云 WebDAV 订阅镜像。
//
// 登录态直链直接访问坚果云，独立于 VPS 与 Cloudflare；包含 WebDAV 应用凭据。
// /mirror/{file} 服务端带 Basic Auth 回源，作为兼容入口保留。
//
// 配置：/etc/subd/webdav.json  {"url":"...","user":"...","pass":"..."}
// 缺失时 /mirror 返回 404，不影响其它功能。

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const webdavConfPath = "/etc/subd/webdav.json"

type webdavConf struct {
	URL  string `json:"url"`
	User string `json:"user"`
	Pass string `json:"pass"`
}

// 文件名白名单：只允许镜像这两个配置，避免被当成通用代理。
var mirrorAllowed = map[string]bool{
	"clash.yaml":   true,
	"singbox.json": true,
}

func loadWebdavConf() webdavConf {
	var c webdavConf
	b, err := os.ReadFile(webdavConfPath)
	if err != nil {
		return c
	}
	_ = json.Unmarshal(b, &c)
	return c
}

// 仅在登录态调用。凭据放入 URL，供订阅客户端直接从坚果云更新。
func webdavDirect(name string) string {
	if !mirrorAllowed[name] {
		return ""
	}
	c := loadWebdavConf()
	if c.URL == "" || c.User == "" {
		return ""
	}
	u, err := url.Parse(strings.TrimRight(c.URL, "/") + "/" + name)
	if err != nil {
		return ""
	}
	u.User = url.UserPassword(c.User, c.Pass)
	return u.String()
}

// webdavTarget 生成回源用的真实 URL（不带凭据，凭据走 Basic Auth 头）。
func webdavTarget(name string) (string, webdavConf) {
	c := loadWebdavConf()
	if c.URL == "" || c.User == "" {
		return "", c
	}
	return strings.TrimRight(c.URL, "/") + "/" + name, c
}

func mirrorHandler(w http.ResponseWriter, r *http.Request) {
	name := filepath.Base(strings.TrimPrefix(r.URL.Path, "/mirror/"))
	if !mirrorAllowed[name] {
		http.NotFound(w, r)
		return
	}
	target, conf := webdavTarget(name)
	if target == "" {
		http.Error(w, "mirror not configured", http.StatusNotFound)
		return
	}

	// 中文路径交给 http.NewRequest 处理，它会把 u.Path 正确百分号编码。
	// 不要再手动 PathEscape —— 那会把 %E6 二次编码成 %25E6，
	// 坚果云收到错误路径返回 409 Conflict，表现为"下载 502"。
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		http.Error(w, "mirror request error", http.StatusBadGateway)
		return
	}
	req.SetBasicAuth(conf.User, conf.Pass)

	cli := &http.Client{Timeout: 30 * time.Second}
	resp, err := cli.Do(req)
	if err != nil {
		http.Error(w, "mirror upstream unavailable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		http.Error(w, "mirror upstream "+resp.Status, http.StatusBadGateway)
		return
	}

	// 直接当附件下载，客户端拿到就能导入
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	io.Copy(w, resp.Body)
}
