package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func setupHubTest(t *testing.T) (*hubManager, string, func()) {
	t.Helper()
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	statePath := filepath.Join(tmp, "vps.json")
	initial := hubStateFile{
		SchemaVersion: 1,
		Host: hubHostConfig{
			Name:          "unit-test-vps",
			Domain:        "test.invalid",
			IPv4:          "198.51.100.10",
			MemoryProfile: "tiny",
		},
		Installed: map[string]hubPluginEntry{
			"subd-panel": {Version: "2.0.0", Type: "core", Enabled: true, Config: map[string]any{"listen": "127.0.0.1:9506"}},
			"easytier":   {Version: "1.0.0", Type: "service", Enabled: true, Config: map[string]any{"port": 11010}},
			"static-site": {
				Version: "1.0.0", Type: "service", Enabled: true,
				Config: map[string]any{"domain": "test.invalid", "site_title": "测试随笔"},
			},
		},
	}
	raw, _ := json.MarshalIndent(initial, "", "  ")
	if err := os.WriteFile(statePath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	oldMgr := hubMgr
	oldCfg := cfg
	m := &hubManager{hubDir: repoRoot, statePath: statePath}
	hubMgr = m
	cfg = Config{}
	return m, statePath, func() {
		hubMgr = oldMgr
		cfg = oldCfg
	}
}

func TestHubRegistryMatchesAllDiskPluginsAndSingleCore(t *testing.T) {
	m, _, cleanup := setupHubTest(t)
	defer cleanup()

	list, byID, err := m.loadRegistryManifests()
	if err != nil {
		t.Fatalf("loadRegistryManifests failed: %v", err)
	}
	diskManifests, err := filepath.Glob(filepath.Join(m.hubDir, "plugins", "*", "plugin.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != len(diskManifests) {
		t.Fatalf("registry.json count %d != disk plugin.json count %d", len(list), len(diskManifests))
	}
	if _, legacy := byID["panel-core"]; legacy {
		t.Fatalf("legacy duplicate core panel-core should not exist")
	}
	core, ok := byID["subd-panel"]
	if !ok || core.Type != "core" {
		t.Fatalf("subd-panel must be the single core panel: %+v", core)
	}
	for _, mustHave := range []string{
		"static-site", "static-site-web",
		"firewall-hardening", "firewall-web",
		"backup-sync",
		"frp", "frp-web",
		"swap-zram-tuner",
		"caddy-proxy",
		"notify-bot",
		"acme-multi-dns",
		"ddns-updater",
		"cloudflared-tunnel",
		"journal-viewer-web",
	} {
		if _, exists := byID[mustHave]; !exists {
			t.Fatalf("expected newly added plugin %q in registry", mustHave)
		}
	}
	for _, p := range list {
		for _, dep := range p.Requires {
			if dep == "panel-core" {
				t.Fatalf("plugin %q still requires retired panel-core", p.ID)
			}
			if _, exists := byID[dep]; !exists {
				t.Fatalf("plugin %q requires unknown dependency %q", p.ID, dep)
			}
		}
	}
}

func TestHubDeclarativeConfigBidirectionalSyncAndActionWhitelist(t *testing.T) {
	_, statePath, cleanup := setupHubTest(t)
	defer cleanup()

	mux := http.NewServeMux()
	(vpsHubCenterPlugin{}).RegisterRoutes(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	// 1. Update plugin config with apply=false and verify bidirectional write to vps.json
	payload := map[string]any{
		"apply": false,
		"config": map[string]any{
			"hostname": "mesh-node", "ipv4": "10.88.88.1", "network_name": "net-a",
			"network_secret": "sec", "port": "11011", "ws_port": "11013",
			"enable_kcp_proxy": "false", "relay_all_peer_rpc": true,
		},
	}
	body, _ := json.Marshal(payload)
	req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/plugins/easytier/config", bytes.NewReader(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on config PUT, got %d", resp.StatusCode)
	}

	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var st hubStateFile
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	if int(st.Installed["easytier"].Config["port"].(float64)) != 11011 {
		t.Fatalf("expected port 11011 in vps.json, got %#v", st.Installed["easytier"].Config["port"])
	}

	// 2. Reject undeclared action names (security whitelist)
	for _, path := range []string{
		"/api/plugins/static-site-web/action/arbitrary_shell",
		"/api/plugins/journal-viewer-web/action/arbitrary_exec",
	} {
		req2, _ := http.NewRequest(http.MethodPost, srv.URL+path, nil)
		resp2, err := http.DefaultClient.Do(req2)
		if err != nil {
			t.Fatal(err)
		}
		resp2.Body.Close()
		if resp2.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 404 for undeclared plugin action %s, got %d", path, resp2.StatusCode)
		}
	}
}

func TestNoHardcodedPersonalDomainsOrSecretsGuard(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	forbidden := regexp.MustCompile(`(shw-vpn\.conf|SHW_CF_|SHW_DE5_CF_|tianrunyi|shynas\.de5\.net|shyvps\.cc\.cd|121\.199\.60\.57|82\.108\.199\.112|192\.168\.5\.48|2c3d95ef-0719-43cd-9fd0-1e500bdfcd00|域名必须位于|未配置 Cloudflare zone)`)
	scanRoots := []string{"plugins", "lib", "bin", "core"}
	for _, root := range scanRoots {
		base := filepath.Join(repoRoot, root)
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, werr error) error {
			if werr != nil || d.IsDir() {
				return werr
			}
			name := d.Name()
			if strings.HasSuffix(name, "_test.go") || strings.HasSuffix(name, ".svg") ||
				name == "rules_ikuuu.json" || name == "rules_inline.json" || name == "srs_inline.json" ||
				name == "kkce-china.js" || name == "kkce-world.js" || name == "kkce-echarts.min.js" || name == "qrcode.js" {
				return nil
			}
			raw, rerr := os.ReadFile(path)
			if rerr != nil {
				return rerr
			}
			if loc := forbidden.Find(raw); loc != nil {
				rel, _ := filepath.Rel(repoRoot, path)
				t.Errorf("hardcoding guard triggered in %s: matched %q", rel, string(loc))
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s failed: %v", root, err)
		}
	}
}
