package main

import (
	"encoding/base64"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestHY29501MigrationAlias(t *testing.T) {
	old := cfg
	defer func() { cfg = old }()
	cfg = Config{Tokens: []string{"migration-test"}, PublicIPv6: "2001:db8::1", NodeDomain: "example.invalid",
		Nodes: []Node{{Host: "192.0.2.1", Port: 9501, Hy2Password: "auth", ObfsType: "salamander", Hy2Obfs: "obfs", SNI: "tls.example.invalid"}}}
	for _, profile := range []string{"hy2-9501", "hy2-9520"} {
		if !isHY29501Profile(profile) {
			t.Fatal("profile alias not recognized")
		}
		for _, target := range []string{"shadowrocket", "clash", "singbox"} {
			w := httptest.NewRecorder()
			serveSubscription(w, httptest.NewRequest("GET", "/sub?token=migration-test&profile="+profile+"&target="+target, nil))
			if w.Code != 200 || strings.Contains(w.Body.String(), "9520") {
				t.Fatal("retired port in output")
			}
			if target == "shadowrocket" {
				body, err := base64.StdEncoding.DecodeString(w.Body.String())
				if err != nil {
					t.Fatal(err)
				}
				for _, link := range strings.Split(string(body), "\n") {
					node, err := url.Parse(link)
					if err != nil || node.Port() != "9501" {
						t.Fatal("alias did not migrate port")
					}
				}
			}
		}
	}
	if isHY29501Profile("hy2-arbitrary") {
		t.Fatal("unexpected profile")
	}
}
