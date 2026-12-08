package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseCertificateSANsIncludesFirstDNSEntry(t *testing.T) {
	got := parseCertificateSANs(`X509v3 Subject Alternative Name:
    DNS:emby.example.net, DNS:nps.example.net, DNS:vpn.example.net`)
	for _, name := range []string{"emby.example.net", "nps.example.net", "vpn.example.net"} {
		if !got[name] {
			t.Fatalf("certificate SAN %q was not parsed: %#v", name, got)
		}
	}
}

func TestCertificateCoversWildcardOnlyOneLabel(t *testing.T) {
	sans := map[string]bool{"example.net": true, "*.example.net": true}
	for host, want := range map[string]bool{
		"example.net":     true,
		"op.example.net":  true,
		"qm.example.net":  true,
		"a.b.example.net": false,
		"other.net":       false,
	} {
		if got := certificateCovers(sans, host); got != want {
			t.Fatalf("certificateCovers(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestDynamicZoneMatchingUsesLongestBoundary(t *testing.T) {
	zones := []cloudflareZoneEntry{
		{Name: "example.net", ID: "z1"},
		{Name: "sub.example.net", ID: "z2"},
		{Name: "demo.cn", ID: "z3"},
	}
	for host, wantID := range map[string]string{
		"op.example.net":     "z1",
		"a.sub.example.net":  "z2",
		"DEMO.CN.":           "z3",
		"music.demo.cn":      "z3",
		"x.example.net.evil": "",
		"evilexample.net":    "",
	} {
		got, ok := matchCloudflareZone(zones, host)
		if (wantID != "") != ok || (ok && got.ID != wantID) {
			t.Fatalf("matchCloudflareZone(%q) = (%q, %v), want %q", host, got.ID, ok, wantID)
		}
	}
}

func TestDynamicNginxDiscoveryParsesWildcardsAndAdminHost(t *testing.T) {
	conf := `
server {
    listen 443 ssl;
    server_name nps.panel.example.org;
    location / { proxy_pass http://127.0.0.1:9402; }
}
server {
    listen 443 ssl;
    server_name alpha.example.net *.alpha.example.net;
    location / { proxy_pass http://127.0.0.1:9403; }
}
server {
    listen 443 ssl;
    server_name beta.example.cn *.beta.example.cn;
    location / { proxy_pass http://127.0.0.1:9403; }
}
`
	tunnelDomains := parseNginxProxyDomains(conf, "proxy_pass http://127.0.0.1:9403")
	for _, host := range []string{"music.alpha.example.net", "emby.beta.example.cn"} {
		if !nginxPatternsCover(tunnelDomains, host) {
			t.Fatalf("expected nginx 9403 patterns %v to cover %s", tunnelDomains, host)
		}
	}
	if nginxPatternsCover(tunnelDomains, "other.unknown.org") {
		t.Fatalf("unexpected match for uncovered host")
	}
	adminDomains := parseNginxProxyDomains(conf, "proxy_pass http://127.0.0.1:9402")
	if len(adminDomains) != 1 || adminDomains[0] != "nps.panel.example.org" {
		t.Fatalf("unexpected admin domains: %v", adminDomains)
	}
}

type cloudflareTestTransport func(*http.Request) (*http.Response, error)

func (f cloudflareTestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestDynamicMultiAccountCloudflareDNSSyncAndWildcardSkip(t *testing.T) {
	oldConfig, oldClient, oldSecrets, oldSites, oldFallback := cfg, http.DefaultClient, npsSecretsDir, npsNginxSitesDir, npsNginxFallbackDir
	defer func() {
		cfg, http.DefaultClient, npsSecretsDir, npsNginxSitesDir, npsNginxFallbackDir = oldConfig, oldClient, oldSecrets, oldSites, oldFallback
	}()

	tmpDir := t.TempDir()
	npsSecretsDir = tmpDir
	npsNginxSitesDir = filepath.Join(tmpDir, "nginx")
	npsNginxFallbackDir = ""
	if err := os.WriteFile(filepath.Join(tmpDir, "cloudflare-a.ini"), []byte("dns_cloudflare_api_token = tok-a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "cloudflare-b.ini"), []byte("dns_cloudflare_email = b@example.test\ndns_cloudflare_api_key = key-b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg = Config{PublicIPv4: "192.0.2.10"}

	created := map[string]bool{}
	http.DefaultClient = &http.Client{Transport: cloudflareTestTransport(func(r *http.Request) (*http.Response, error) {
		auth := r.Header.Get("Authorization")
		email := r.Header.Get("X-Auth-Email")
		key := r.Header.Get("X-Auth-Key")
		result := "[]"
		switch {
		case r.URL.Path == "/client/v4/zones":
			if auth == "Bearer tok-a" {
				result = `[{"id":"zone-a","name":"alpha.example.net"}]`
			} else if email == "b@example.test" && key == "key-b" {
				result = `[{"id":"zone-b","name":"beta.example.cn"}]`
			} else {
				t.Fatalf("unexpected credentials: auth=%q email=%q", auth, email)
			}
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/dns_records"):
			name := r.URL.Query().Get("name")
			if name == "*.alpha.example.net" {
				result = `[{"id":"wc1","type":"A","name":"*.alpha.example.net","content":"192.0.2.10","proxied":false}]`
			}
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/dns_records"):
			var record struct {
				Name, Type, Content string
				Proxied             bool
			}
			if err := json.NewDecoder(r.Body).Decode(&record); err != nil {
				t.Fatal(err)
			}
			if record.Proxied || record.Content != "192.0.2.10" {
				t.Fatalf("unexpected record payload: %+v", record)
			}
			created[record.Name+"/"+record.Type] = true
			result = "{}"
		}
		return &http.Response{
			StatusCode: 200, Header: make(http.Header),
			Body: io.NopCloser(strings.NewReader(`{"success":true,"result":` + result + `}`)),
		}, nil
	})}

	zones, err := syncNPSCloudflareDNS([]string{"music.alpha.example.net", "emby.beta.example.cn"})
	if err != nil {
		t.Fatal(err)
	}
	if len(zones) != 2 {
		t.Fatalf("expected 2 discovered zones, got %d", len(zones))
	}
	if created["music.alpha.example.net/A"] {
		t.Fatalf("wildcard-covered host should not create redundant exact record")
	}
	if !created["emby.beta.example.cn/A"] {
		t.Fatalf("expected exact A record creation for uncovered zone host")
	}
}

func TestNASRenamePreservesPrimaryDomainAndAvoidsAliasDuplicates(t *testing.T) {
	previous := []npsTunnelView{
		{ID: 3, Host: "qm.example.org", Target: "127.0.0.1:12333", Scheme: "http", Location: "/", Remark: "qMediaSync", Enabled: true},
		{ID: 8, Host: "qmediasync.example.net", Target: "127.0.0.1:12333", Scheme: "http", Location: "/", Remark: "qMediaSync", Enabled: true},
	}
	tunnels := append([]npsTunnelView{}, previous...)
	tunnels[1].Host = "qm.example.net"
	services := []nasService{
		{Name: "qMediaSync", URL: "https://qmediasync.example.net", Desc: "媒体同步", On: true, ManagedBy: "nps"},
		{Name: "nps 面板", URL: "https://nps.example.net", On: true},
	}
	got := reconcileNASServices(services, tunnels, previous)
	if len(got) != 2 || got[0].URL != "https://qm.example.net" ||
		got[0].Desc != "媒体同步" || got[1].URL != services[1].URL {
		t.Fatalf("rename changed the primary service or duplicated an alias: %+v", got)
	}
}

func TestDeletingTunnelRemovesItsManagedIndexButKeepsOtherServices(t *testing.T) {
	previous := []npsTunnelView{{ID: 8, Host: "qm.example.net"}}
	services := []nasService{
		{Name: "qMediaSync", URL: "https://qm.example.net", ManagedBy: "nps"},
		{Name: "nps 面板", URL: "https://nps.example.net"},
	}
	got := reconcileNASServices(services, nil, previous)
	if len(got) != 1 || got[0].URL != services[1].URL {
		t.Fatalf("deleted tunnel left a stale index: %+v", got)
	}
}

func TestPublicHTTPSPortFormattingAndReconcile(t *testing.T) {
	oldCfg := cfg
	defer func() { cfg = oldCfg }()

	cfg.HTTPSPort = 0
	if got := publicHTTPSURL("emby.example.net"); got != "https://emby.example.net" {
		t.Fatalf("default port url = %q", got)
	}
	cfg.HTTPSPort = 443
	if got := publicHTTPSURL("emby.example.net"); got != "https://emby.example.net" {
		t.Fatalf("443 port url = %q", got)
	}
	cfg.HTTPSPort = 18443
	if got := publicHTTPSURL("emby.example.net"); got != "https://emby.example.net:18443" {
		t.Fatalf("high port url = %q", got)
	}
	tunnels := []npsTunnelView{{ID: 1, Host: "emby.example.net", Target: "127.0.0.1:8095", Remark: "Emby", Enabled: true}}
	services := []nasService{{Name: "Emby", URL: "https://emby.example.net", ManagedBy: "nps"}}
	got := reconcileNASServices(services, tunnels, tunnels)
	if len(got) != 1 || got[0].URL != "https://emby.example.net:18443" {
		t.Fatalf("reconcile with high port failed: %+v", got)
	}
}
