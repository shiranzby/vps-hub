package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func setupTestApp(t *testing.T) (*App, string) {
	t.Helper()
	// Locate repo root (two levels up from core/panel-core)
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	statePath := filepath.Join(tmp, "vps.json")
	initial := StateFile{
		SchemaVersion: 1,
		Repo:          RepoConfig{URL: "https://example.test/vps-hub.git", Branch: "main"},
		Host:          HostConfig{Name: "test-vps", Domain: "vps.example.test", IPv4: "203.0.113.10", MemoryProfile: "tiny"},
		Installed: map[string]InstalledEntry{
			"panel-core": {
				Version: "1.0.0", Type: "core", Enabled: true,
				Config: map[string]any{"listen": "127.0.0.1:9506", "admin_user": "admin", "admin_password": "", "session_secret": "test-secret"},
			},
			"easytier": {
				Version: "1.0.0", Type: "service", Enabled: true,
				Config: map[string]any{
					"hostname": "vps-et", "ipv4": "10.88.88.1", "network_name": "demo", "network_secret": "sec",
					"port": 11010, "ws_port": 11012, "enable_kcp_proxy": false, "relay_all_peer_rpc": true,
				},
			},
			"easytier-web": {Version: "1.0.0", Type: "web", Enabled: true, Config: map[string]any{}},
		},
	}
	raw, _ := json.MarshalIndent(initial, "", "  ")
	if err := os.WriteFile(statePath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return newApp(repoRoot, statePath), statePath
}

func TestRegistryLoadsAllPluginsAndWebUI(t *testing.T) {
	app, _ := setupTestApp(t)
	list, byID, err := app.loadRegistryManifests()
	if err != nil {
		t.Fatalf("loadRegistryManifests failed: %v", err)
	}
	if len(list) != 18 {
		t.Fatalf("expected 18 plugins in registry, got %d", len(list))
	}
	for _, reqID := range []string{"subd-panel", "nas-index", "agent-stats"} {
		if _, ok := byID[reqID]; !ok {
			t.Fatalf("missing expected plugin %q in registry", reqID)
		}
	}
	etWeb, ok := byID["easytier-web"]
	if !ok || etWeb.TargetService != "easytier" || etWeb.Menu == nil {
		t.Fatalf("easytier-web manifest invalid: %+v", etWeb)
	}
}

func TestDeclarativeConfigBidirectionalSync(t *testing.T) {
	app, statePath := setupTestApp(t)
	srv := httptest.NewServer(app.routes())
	defer srv.Close()

	// 1. Update plugin config via Web API (apply=false to stay OS-independent in unit tests)
	payload := map[string]any{
		"apply": false,
		"config": map[string]any{
			"hostname": "hz-mesh", "ipv4": "10.88.88.1", "network_name": "prod-mesh",
			"network_secret": "s3cr3t", "port": "11011", "ws_port": 11013,
			"enable_kcp_proxy": "false", "relay_all_peer_rpc": true,
		},
	}
	body, _ := json.Marshal(payload)
	req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/plugins/easytier/config", bytes.NewReader(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected HTTP 200, got %d", resp.StatusCode)
	}

	// 2. Verify /etc/vps-hub/vps.json file was updated atomically with coerced types
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var st StateFile
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	cfg := st.Installed["easytier"].Config
	if cfg["hostname"] != "hz-mesh" || cfg["network_name"] != "prod-mesh" || int(cfg["port"].(float64)) != 11011 {
		t.Fatalf("vps.json not synced cleanly: %#v", cfg)
	}

	// 3. Edit vps.json directly on disk and verify GET /api/overview reflects the file edit immediately
	cfg["network_name"] = "edited-from-cli"
	st.Installed["easytier"] = InstalledEntry{Version: "1.0.0", Type: "service", Enabled: true, Config: cfg}
	updatedRaw, _ := json.MarshalIndent(st, "", "  ")
	if err := os.WriteFile(statePath, updatedRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	ovResp, err := http.Get(srv.URL + "/api/overview")
	if err != nil {
		t.Fatal(err)
	}
	defer ovResp.Body.Close()
	var ov struct {
		Plugins []PluginStatusView `json:"plugins"`
	}
	if err := json.NewDecoder(ovResp.Body).Decode(&ov); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range ov.Plugins {
		if p.Manifest.ID == "easytier" && p.Entry != nil && p.Entry.Config["network_name"] == "edited-from-cli" {
			found = true
		}
	}
	if !found {
		t.Fatalf("overview API did not reflect direct vps.json edit")
	}
}

func TestConfigValidationRejectsMissingRequiredField(t *testing.T) {
	app, _ := setupTestApp(t)
	srv := httptest.NewServer(app.routes())
	defer srv.Close()

	body := []byte(`{"apply":false,"config":{"hostname":"","ipv4":"10.88.88.1","network_name":"a","port":11010,"ws_port":11012}}`)
	req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/plugins/easytier/config", bytes.NewReader(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected HTTP 400 for empty required field, got %d", resp.StatusCode)
	}
}
