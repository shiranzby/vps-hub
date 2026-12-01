package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
)

type hy29501Node struct {
	Name string
	Host string
	URI  *url.URL
}

// Explicit address-family profile; the old 9520 profile is a compatibility alias.
func hy29501Nodes() ([]hy29501Node, error) {
	if len(cfg.Nodes) != 1 {
		return nil, fmt.Errorf("9501 test profile requires the configured single VPS")
	}
	var template *url.URL
	for _, link := range allLinks() {
		u, err := url.Parse(link)
		if err == nil && u.Scheme == "hysteria2" && u.User != nil {
			template = u
			break
		}
	}
	v4 := strings.Trim(cfg.Nodes[0].Host, "[]")
	v6 := strings.Trim(cfg.PublicIPv6, "[]")
	if template == nil || net.ParseIP(v4).To4() == nil || net.ParseIP(v6) == nil || !strings.Contains(v6, ":") {
		return nil, fmt.Errorf("9501 test profile addresses are unavailable")
	}
	var nodes []hy29501Node
	for i, host := range []string{v4, v6} {
		name := []string{"HY2 9501 IPv4测试", "HY2 9501 IPv6测试"}[i]
		u := *template
		u.Host = net.JoinHostPort(host, "9501")
		u.Fragment = name
		nodes = append(nodes, hy29501Node{Name: name, Host: host, URI: &u})
	}
	return nodes, nil
}

func hy29501Clash(nodes []hy29501Node) string {
	var b strings.Builder
	b.WriteString("# Isolated HY2 9501 test profile\nmixed-port: 7890\nallow-lan: false\nmode: rule\nlog-level: info\nipv6: true\nproxies:\n")
	for _, node := range nodes {
		q := node.URI.Query()
		fmt.Fprintf(&b, "  - name: %q\n    type: hysteria2\n    server: %q\n    port: 9501\n    password: %q\n    sni: %q\n    skip-cert-verify: %t\n",
			node.Name, node.Host, node.URI.User.Username(), q.Get("sni"), q.Get("insecure") == "1")
		if q.Get("obfs") != "" {
			fmt.Fprintf(&b, "    obfs: %q\n    obfs-password: %q\n", q.Get("obfs"), q.Get("obfs-password"))
		}
		alpn, _ := json.Marshal(strings.Split(q.Get("alpn"), ","))
		fmt.Fprintf(&b, "    alpn: %s\n", alpn)
	}
	fmt.Fprintf(&b, "proxy-groups:\n  - name: \"HY2 9501测试\"\n    type: select\n    proxies: [%q, %q]\nrules:\n  - \"MATCH,HY2 9501测试\"\n", nodes[0].Name, nodes[1].Name)
	return b.String()
}

func hy29501SingBox(nodes []hy29501Node) string {
	outs := []any{map[string]any{"type": "selector", "tag": "PROXY", "outbounds": []string{nodes[0].Name, nodes[1].Name}, "default": nodes[0].Name}}
	for _, node := range nodes {
		q := node.URI.Query()
		o := map[string]any{"type": "hysteria2", "tag": node.Name, "server": node.Host, "server_port": 9501, "password": node.URI.User.Username(),
			"tls": map[string]any{"enabled": true, "server_name": q.Get("sni"), "insecure": q.Get("insecure") == "1", "alpn": strings.Split(q.Get("alpn"), ",")}}
		if q.Get("obfs") != "" {
			o["obfs"] = map[string]any{"type": q.Get("obfs"), "password": q.Get("obfs-password")}
		}
		outs = append(outs, o)
	}
	b, _ := json.MarshalIndent(map[string]any{"log": map[string]any{"level": "info"}, "inbounds": []any{map[string]any{"type": "mixed", "tag": "mixed-in", "listen": "127.0.0.1", "listen_port": 7890}}, "outbounds": outs, "route": map[string]any{"final": "PROXY", "auto_detect_interface": true}}, "", "  ")
	return string(b)
}

func serveHY29501(w http.ResponseWriter, r *http.Request) {
	if !tokenOK(r) {
		http.NotFound(w, r)
		return
	}
	nodes, err := hy29501Nodes()
	if err != nil {
		http.Error(w, "9501 test subscription unavailable", http.StatusServiceUnavailable)
		return
	}
	target := strings.ToLower(r.URL.Query().Get("target"))
	kind := detectUA(r.UserAgent())
	if target == "clash" || target == "mihomo" {
		kind = kindClash
	} else if target == "singbox" || target == "sing-box" {
		kind = kindSingBox
	} else if target != "" {
		kind = kindShadowrocket
	}
	w.Header().Set("Cache-Control", "no-store")
	switch kind {
	case kindClash, kindStash:
		writeSub(w, r, hy29501Clash(nodes), "text/yaml; charset=utf-8")
	case kindSingBox:
		writeSub(w, r, hy29501SingBox(nodes), "application/json; charset=utf-8")
	default:
		links := []string{nodes[0].URI.String(), nodes[1].URI.String()}
		writeSub(w, r, base64.StdEncoding.EncodeToString([]byte(strings.Join(links, "\n"))), "text/plain; charset=utf-8")
	}
}

func isHY29501Profile(value string) bool { return value == "hy2-9501" || value == "hy2-9520" }
