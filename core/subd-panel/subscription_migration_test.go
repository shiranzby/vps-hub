package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSingBoxRootDirectRuleDoesNotSwallowNASSubdomains(t *testing.T) {
	old := cfg
	defer func() { cfg = old }()
	cfg = Config{
		SubscribeHost: "example.com", NodeDomain: "example.com",
		Nodes: []Node{{Host: "192.0.2.10", Port: 9501}},
	}
	body, err := json.Marshal(singBoxConfig("https://example.com"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), `"domain_suffix":["example.com"],"outbound":"DIRECT"`) {
		t.Fatal("root domain DIRECT rule also bypasses proxy for all NAS subdomains")
	}
	if !strings.Contains(string(body), `"domain":["example.com"],"outbound":"DIRECT"`) {
		t.Fatal("root node endpoint still needs an exact DIRECT exception")
	}
}

func TestDualStackFallbackHasUniqueProxyNames(t *testing.T) {
	old := cfg
	defer func() { cfg = old }()
	cfg = Config{
		PublicIPv6: "2001:db8::10",
		Nodes:      []Node{{Name: "JP", Host: "192.0.2.10", Port: 9501}},
	}
	names := map[string]bool{}
	for _, endpoint := range nodeEPs() {
		for _, protocol := range []string{"HY2", "VLESS"} {
			name := endpoint.name(protocol)
			if names[name] {
				t.Fatalf("duplicate proxy name: %q", name)
			}
			names[name] = true
		}
	}
	if len(names) != 4 {
		t.Fatalf("expected distinct IPv4/IPv6 protocol endpoints: %v", names)
	}
	if nodeEPs()[0].ipVersion() != "ipv4" || nodeEPs()[1].ipVersion() != "ipv6" {
		t.Fatal("literal endpoint family lost")
	}
}

func TestDomainProfileKeepsHKGroupStructureAndJPQuota(t *testing.T) {
	old := cfg
	defer func() { cfg = old }()
	cfg = Config{
		SubscribeHost: "vpn.example.test", NodeDomain: "vpn.example.test",
		TrafficGB: 1000, PublicIPv6: "2001:db8::10",
		Nodes: []Node{{Host: "192.0.2.10", Port: 9501}},
	}
	if len(nodeEPs()) != 1 || nodeEPs()[0].name("VLESS") != "VLESS · TCP · v4+v6" {
		t.Fatal("dual-stack domain should produce one endpoint per protocol")
	}
	_, total, _, _ := trafficInfo()
	if total != 1000*1024*1024*1024 {
		t.Fatalf("expected HK-style 1000GB quota, got %d", total)
	}
	body := clashYAML("https://vpn.example.test")
	for _, group := range []string{"📊 账号信息", "VPS-Proxy", "auto", "漏网之鱼"} {
		if !strings.Contains(body, "name: "+group) && !strings.Contains(body, `name: "`+group+`"`) {
			t.Fatalf("missing original strategy group: %s", group)
		}
	}
	if !strings.Contains(body, "DOMAIN-SUFFIX,vpn.example.test,VPS-Proxy") {
		t.Fatal("panel routing still points to HK")
	}
	if strings.Contains(body, "ip-version: ipv6\n") {
		t.Fatal("JP VLESS must also work on IPv4-only clients")
	}
}
