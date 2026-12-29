package main

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSidenavDecoupledWhenNoOptionalPluginsInstalled(t *testing.T) {
	old := cfg
	defer func() { cfg = old }()
	cfg = Config{
		BrandName:      "Clean-VPS",
		SubscribeHost:  "clean.example.test",
		EnabledPlugins: []string{"subd-panel", "sing-box"},
	}

	nav := renderSidenav("/", true)
	if !strings.Contains(nav, `href="/"`) || !strings.Contains(nav, `href="/settings"`) {
		t.Fatalf("core nav items missing: %s", nav)
	}
	for _, forbidden := range []string{`href="/nps"`, `href="/nas"`, `href="/speed"`, `href="/agent"`} {
		if strings.Contains(nav, forbidden) {
			t.Fatalf("uninstalled plugin nav item %s leaked into sidenav: %s", forbidden, nav)
		}
	}
}

func TestSidenavMountsOnlyInstalledServicePlugins(t *testing.T) {
	old := cfg
	defer func() { cfg = old }()

	cases := []struct {
		name    string
		plugins []string
		want    []string
		absent  []string
	}{
		{
			name:    "nps only",
			plugins: []string{"subd-panel", "nps"},
			want:    []string{`href="/"`, `href="/nps"`, `href="/settings"`},
			absent:  []string{`href="/nas"`, `href="/speed"`, `href="/agent"`},
		},
		{
			name:    "nas-index and speed-latency",
			plugins: []string{"subd-panel", "nas-index", "speed-latency"},
			want:    []string{`href="/"`, `href="/nas"`, `href="/speed"`, `href="/settings"`},
			absent:  []string{`href="/nps"`, `href="/agent"`},
		},
		{
			name:    "all optional plugins",
			plugins: []string{"subd-panel", "nps", "nas-index", "speed-latency", "agent-stats"},
			want:    []string{`href="/"`, `href="/nps"`, `href="/nas"`, `href="/speed"`, `href="/agent"`, `href="/settings"`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg = Config{
				BrandName:      "Test-VPS",
				SubscribeHost:  "test.example.test",
				EnabledPlugins: tc.plugins,
			}
			nav := renderSidenav("/", true)
			for _, w := range tc.want {
				if !strings.Contains(nav, w) {
					t.Fatalf("expected %s in sidenav, got: %s", w, nav)
				}
			}
			for _, a := range tc.absent {
				if strings.Contains(nav, a) {
					t.Fatalf("did not expect %s in sidenav, got: %s", a, nav)
				}
			}
		})
	}
}

func TestSidenavReadsVPSStateFile(t *testing.T) {
	old := cfg
	defer func() { cfg = old }()

	tmp := filepath.Join(t.TempDir(), "vps.json")
	state := `{"installed":{"subd-panel":{"enabled":true},"nps":{"enabled":true},"nas-index":{"enabled":false}}}`
	if err := os.WriteFile(tmp, []byte(state), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg = Config{
		BrandName:    "State-VPS",
		VpsStateFile: tmp,
	}
	nav := renderSidenav("/", true)
	if !strings.Contains(nav, `href="/nps"`) {
		t.Fatalf("expected enabled nps from state file in sidenav: %s", nav)
	}
	if strings.Contains(nav, `href="/nas"`) {
		t.Fatalf("disabled nas-index must not appear in sidenav: %s", nav)
	}
}

func TestRequirePluginReturns404WhenNotInstalled(t *testing.T) {
	old := cfg
	defer func() { cfg = old }()
	cfg = Config{EnabledPlugins: []string{"subd-panel"}}

	h := requirePlugin([]string{"nas-index"}, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/nas", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for uninstalled plugin route, got %d", rec.Code)
	}

	cfg.EnabledPlugins = []string{"subd-panel", "nas-index"}
	rec2 := httptest.NewRecorder()
	h(rec2, httptest.NewRequest(http.MethodGet, "/nas", nil))
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 for installed plugin route, got %d", rec2.Code)
	}
}

func TestNASProxyHostnamesGatedByPlugin(t *testing.T) {
	old := cfg
	defer func() { cfg = old }()
	cfg = Config{EnabledPlugins: []string{"subd-panel"}}
	if got := nasProxyHostnames(); len(got) != 0 {
		t.Fatalf("expected no NAS proxy hostnames when nas-index is not installed, got %v", got)
	}
}

func TestClashMinimalistGroupsAndProfileTitle(t *testing.T) {
	old := cfg
	defer func() { cfg = old }()
	cfg = Config{
		BrandName:      "US-VPS",
		ProfileTitle:   "🇺🇸 | 美国",
		SubscribeHost:  "us.example.test",
		TrafficGB:      190,
		EnabledPlugins: []string{"subd-panel", "sing-box"},
		Nodes:          []Node{{Host: "192.0.2.10", Port: 9501}},
	}
	body := clashYAML("https://us.example.test")
	if !strings.Contains(body, "name: auto\n    type: url-test\n    hidden: true\n") {
		t.Fatal("auto group must have hidden: true")
	}
	if !strings.Contains(body, "name: 漏网之鱼\n    type: select\n    hidden: true\n") {
		t.Fatal("fallback group must have hidden: true")
	}

	rec := httptest.NewRecorder()
	writeSub(rec, httptest.NewRequest(http.MethodGet, "/sub", nil), body, "text/yaml; charset=utf-8")
	wantTitle := "base64:" + base64.StdEncoding.EncodeToString([]byte("🇺🇸 | 美国"))
	if got := rec.Header().Get("Profile-Title"); got != wantTitle {
		t.Fatalf("Profile-Title = %q, want %q", got, wantTitle)
	}
}

func TestSidenavAlwaysInlineNoFloatingDrawer(t *testing.T) {
	old := cfg
	defer func() { cfg = old }()
	cfg = Config{
		BrandName:      "TW-Dev-VPS",
		SubscribeHost:  "tw.example.test",
		EnabledPlugins: []string{"subd-panel", "sing-box", "latency-probe"},
	}

	nav := renderSidenav("/", true)
	if !strings.Contains(nav, "<svg ") {
		t.Fatalf("expected server-rendered nav icons in sidenav: %s", nav)
	}
	if !strings.Contains(nav, "#000095") {
		t.Fatalf("expected auto-adapted TW flag in sidenav brand: %s", nav)
	}
	for _, forbidden := range []string{"mobile-navigation", "showModal", "页面导航"} {
		if strings.Contains(chartJS, forbidden) {
			t.Fatalf("dashboard.js must not inject floating modal drawer (%q)", forbidden)
		}
	}
	for _, forbidden := range []string{"#mobile-navigation", ".mobile-menu-toggle", "content:'JP'"} {
		if strings.Contains(swissCSS, forbidden) {
			t.Fatalf("swiss.css must not keep floating modal nav or hardcoded JP (%q)", forbidden)
		}
	}
}
