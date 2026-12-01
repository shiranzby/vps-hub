package main

import (
	"encoding/json"
	"io"
	"net/http"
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
	sans := map[string]bool{"example.com": true, "*.example.com": true}
	for host, want := range map[string]bool{
		"example.com":     true,
		"op.example.com":  true,
		"qm.example.com":  true,
		"a.b.example.com": false,
		"example.net":       false,
	} {
		if got := certificateCovers(sans, host); got != want {
			t.Fatalf("certificateCovers(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestNPSCertificateDomainsPreferWildcardZones(t *testing.T) {
	current := map[string]bool{
		"example.com": true, "*.example.com": true,
		"example.net": true, "*.example.net": true,
		panelAliasHost: true,
	}
	names, changed := npsCertificateDomains(current, []string{
		"op.example.com", "qm.example.net", "new.example.com",
	})
	if changed || len(names) != 5 {
		t.Fatalf("wildcard certificate should cover current and future tunnel names: %v changed=%v", names, changed)
	}
}

func TestNPSCloudflareZonesUseDomainBoundaries(t *testing.T) {
	for host, want := range map[string]string{
		"op.example.net":         cloudflareZoneName,
		"openlist.example.com": de5CloudflareZone,
		"EXAMPLE.COM.":         de5CloudflareZone,
		"x.example.com.evil":   "",
		"evilexample.com":      "",
	} {
		got, err := npsCloudflareZone(host)
		if got != want || (err == nil) != (want != "") {
			t.Fatalf("zone for %q = %q, %v; want %q", host, got, err, want)
		}
	}
}

type cloudflareTestTransport func(*http.Request) (*http.Response, error)

func (f cloudflareTestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestNPSDNSSelectsSeparateAccountForEachZone(t *testing.T) {
	oldConfig, oldClient := cfg, http.DefaultClient
	defer func() { cfg, http.DefaultClient = oldConfig, oldClient }()
	cfg = Config{Nodes: []Node{{Host: "192.0.2.10"}}, PublicIPv6: "2001:db8::10"}
	for prefix, email := range map[string]string{"SHW_CF_": "cc@example.test", "SHW_DE5_CF_": "de5@example.test"} {
		t.Setenv(prefix+"API_EMAIL", email)
		t.Setenv(prefix+"API_KEY", "fixture-"+email)
		t.Setenv(prefix+"API_TOKEN", "")
		t.Setenv(prefix+"AUTH_MODE", "global")
	}
	created := map[string]bool{}
	http.DefaultClient = &http.Client{Transport: cloudflareTestTransport(func(r *http.Request) (*http.Response, error) {
		zone := cloudflareZoneName
		if r.URL.Query().Get("name") == de5CloudflareZone || strings.Contains(r.URL.Path, "/zones/de5-id/") {
			zone = de5CloudflareZone
		}
		email, id := "cc@example.test", "cc-id"
		if zone == de5CloudflareZone {
			email, id = "de5@example.test", "de5-id"
		}
		if r.Header.Get("X-Auth-Email") != email || r.Header.Get("X-Auth-Key") != "fixture-"+email {
			t.Fatalf("incorrect account selected for %s", r.URL.Path)
		}
		result := "[]"
		if r.URL.Path == "/client/v4/zones" {
			result = `[{"id":"` + id + `"}]`
		}
		if r.Method == http.MethodPost {
			var record struct {
				Name, Type, Content string
				Proxied             bool
			}
			if err := json.NewDecoder(r.Body).Decode(&record); err != nil {
				t.Fatal(err)
			}
			if record.Proxied || (record.Type == "A" && record.Content != "192.0.2.10") ||
				(record.Type == "AAAA" && record.Content != "2001:db8::10") {
				t.Fatalf("incorrect direct DNS record for %s", record.Name)
			}
			key := record.Name + "/" + record.Type
			if created[key] {
				t.Fatalf("duplicate DNS creation for %s", key)
			}
			created[key] = true
			result = "{}"
		}
		return &http.Response{
			StatusCode: 200, Header: make(http.Header),
			Body: io.NopCloser(strings.NewReader(`{"success":true,"result":` + result + `}`)),
		}, nil
	})}
	if err := syncNPSCloudflareDNS([]string{"op.example.net", "OpenList.example.com.", "openlist.example.com"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"op.example.net/A", "op.example.net/AAAA", "openlist.example.com/A", "openlist.example.com/AAAA"} {
		if !created[name] {
			t.Fatalf("missing dual-stack DNS record %s", name)
		}
	}
}

func TestSavingNPSHostsPreservesMigratedPanelAndNPSAliases(t *testing.T) {
	current := ""
	for _, marker := range []string{
		"return 301 https://$host$request_uri;",
		"proxy_pass http://127.0.0.1:9506;",
		"proxy_pass http://127.0.0.1:9402;",
		"proxy_pass http://127.0.0.1:9403;",
	} {
		current += "server {\n server_name stale.example.test;\n location / { " + marker + " }\n}\n"
	}
	got, err := npsNginxConfig(current, []string{"ol.example.com", "qm.example.net"})
	if err != nil {
		t.Fatal(err)
	}
	blocks := strings.Split(got, "\n}\n")
	for _, host := range []string{"example.com", "home.example.com", "vps-sub.example.com", "panel.example.com", "vpn.example.net"} {
		if !strings.Contains(blocks[0], host) || !strings.Contains(blocks[1], host) {
			t.Fatalf("saving a tunnel lost panel alias %s", host)
		}
	}
	if !strings.Contains(blocks[2], "nps.example.com") || !strings.Contains(blocks[3], "ol.example.com") {
		t.Fatal("migrated NPS and NAS hosts were sent to the wrong backend")
	}
}

func TestNASRenamePreservesPrimaryDomainAndAvoidsAliasDuplicates(t *testing.T) {
	previous := []npsTunnelView{
		{ID: 3, Host: "qm.example.net", Target: "127.0.0.1:12333", Scheme: "http", Location: "/", Remark: "qMediaSync", Enabled: true},
		{ID: 8, Host: "qmediasync.example.com", Target: "127.0.0.1:12333", Scheme: "http", Location: "/", Remark: "qMediaSync", Enabled: true},
	}
	tunnels := append([]npsTunnelView{}, previous...)
	tunnels[1].Host = "qm.example.com"
	services := []nasService{
		{Name: "qMediaSync", URL: "https://qmediasync.example.com", Desc: "媒体同步", On: true, ManagedBy: "nps"},
		{Name: "nps 面板", URL: "https://nps.example.com", On: true},
	}
	got := reconcileNASServices(services, tunnels, previous)
	if len(got) != 2 || got[0].URL != "https://qm.example.com" ||
		got[0].Desc != "媒体同步" || got[1].URL != services[1].URL {
		t.Fatalf("rename changed the primary service or duplicated an alias: %+v", got)
	}
}

func TestDeletingTunnelRemovesItsManagedIndexButKeepsOtherServices(t *testing.T) {
	previous := []npsTunnelView{{ID: 8, Host: "qm.example.com"}}
	services := []nasService{
		{Name: "qMediaSync", URL: "https://qm.example.com", ManagedBy: "nps"},
		{Name: "nps 面板", URL: "https://nps.example.com"},
	}
	got := reconcileNASServices(services, nil, previous)
	if len(got) != 1 || got[0].URL != services[1].URL {
		t.Fatalf("deleted tunnel left a stale index: %+v", got)
	}
}
