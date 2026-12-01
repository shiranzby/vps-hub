package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestHY29501Profile(t *testing.T) {
	old := cfg
	defer func() { cfg = old }()
	cfg = Config{Tokens: []string{"test-token"}, PublicIPv6: "2001:db8::1", NodeDomain: "example.invalid",
		Nodes: []Node{{Host: "192.0.2.1", Port: 9501, Hy2Password: "auth+/%@", ObfsType: "salamander", Hy2Obfs: "obfs+/%@", SNI: "tls.example.invalid"}}}
	before := strings.Join(allLinks(), "\n")
	for _, target := range []string{"shadowrocket", "clash", "singbox"} {
		r := httptest.NewRequest("GET", "/sub?token=test-token&profile=hy2-9501&target="+target, nil)
		w := httptest.NewRecorder()
		serveHY29501(w, r)
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: unexpected response %d", target, w.Code)
		}
		if target == "shadowrocket" {
			body, err := base64.StdEncoding.DecodeString(w.Body.String())
			if err != nil {
				t.Fatal(err)
			}
			links := strings.Split(string(body), "\n")
			if len(links) != 2 {
				t.Fatal("expected two explicit address families")
			}
			for i, link := range links {
				u, err := url.Parse(link)
				if err != nil || u.Port() != "9501" || u.User.Username() != "auth+/%@" || u.Query().Get("obfs-password") != "obfs+/%@" {
					t.Fatal("URI parameters changed")
				}
				if u.Hostname() != []string{"192.0.2.1", "2001:db8::1"}[i] {
					t.Fatal("address family changed")
				}
			}
		} else if target == "singbox" {
			var value map[string]any
			if json.Unmarshal(w.Body.Bytes(), &value) != nil {
				t.Fatal("invalid JSON")
			}
		}
	}
	if strings.Join(allLinks(), "\n") != before || cfg.Nodes[0].Port != 9501 {
		t.Fatal("default profile mutated")
	}
	w := httptest.NewRecorder()
	serveHY29501(w, httptest.NewRequest("GET", "/sub?profile=hy2-9501&token=wrong", nil))
	if w.Code != 404 || strings.Contains(w.Body.String(), "hysteria2") {
		t.Fatal("invalid token exposed profile")
	}
}
