package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestChainGroupsSubscriptionOutput(t *testing.T) {
	oldCfg := cfg
	defer func() { cfg = oldCfg }()

	cfg = Config{
		SubscribeHost: "hk.example.com",
		ProxyGroup:    "HK-VPS",
		Nodes: []Node{
			{
				Name:        "HK | Main",
				Host:        "203.0.113.10",
				Port:        9501,
				UUID:        "11111111-1111-1111-1111-111111111111",
				Hy2Password: "main-hy2-pass",
				Hy2Obfs:     "obfs-pass",
				ObfsType:    "salamander",
				SNI:         "www.example.com",
				RealityPub:  "pubkey",
				ShortID:     "abcd1234",
				Flow:        "xtls-rprx-vision",
				Fingerprint: "chrome",
			},
		},
		ChainGroups: []ChainGroup{
			{
				Name: "链式代理",
				Proxies: []Node{
					{
						Name:        "JP | Tokyo Residential",
						Hy2Password: "chain-hy2-pass",
						UUID:        "22222222-2222-2222-2222-222222222222",
					},
				},
			},
		},
	}

	yaml := clashYAML("https://hk.example.com")
	for _, want := range []string{
		`name: "JP | Tokyo Residential · HY2 · UDP · v4"`,
		`password: "chain-hy2-pass"`,
		`name: "JP | Tokyo Residential · VLESS · TCP · v4"`,
		`uuid: 22222222-2222-2222-2222-222222222222`,
		`name: "链式代理"`,
		`proxies: ["HK | Main · HY2 · UDP · v4", auto, "HK | Main · VLESS · TCP · v4", "链式代理", DIRECT]`,
	} {
		if !strings.Contains(yaml, want) {
			t.Fatalf("clashYAML missing %q\n%s", want, yaml)
		}
	}

	rawSB, err := json.Marshal(singBoxConfig("https://hk.example.com"))
	if err != nil {
		t.Fatalf("marshal singBoxConfig: %v", err)
	}
	sb := string(rawSB)
	for _, want := range []string{
		`"JP | Tokyo Residential · HY2 · UDP · v4"`,
		`"JP | Tokyo Residential · VLESS · TCP · v4"`,
		`"tag":"链式代理"`,
	} {
		if !strings.Contains(sb, want) {
			t.Fatalf("singBoxConfig missing %q", want)
		}
	}

	links := strings.Join(allLinks(), "\n")
	if !strings.Contains(links, "chain-hy2-pass@203.0.113.10:9501") || !strings.Contains(links, "vless://22222222-2222-2222-2222-222222222222@203.0.113.10:9501") {
		t.Fatalf("allLinks missing chain URIs: %s", links)
	}
}

func TestClashYAMLNeverEmitsDomainInIPCIDR(t *testing.T) {
	oldCfg := cfg
	defer func() { cfg = oldCfg }()

	cfg = Config{
		SubscribeHost: "oregon.example.com",
		ProxyGroup:    "Oregon-VPS",
		PublicIPv4:    "198.51.100.40",
		Nodes: []Node{
			{
				Name:        "US | Oregon",
				Host:        "oregon.example.com",
				Port:        9501,
				UUID:        "11111111-1111-1111-1111-111111111111",
				Hy2Password: "hy2-pass",
				SNI:         "www.example.com",
				RealityPub:  "pubkey",
				ShortID:     "abcd1234",
				Flow:        "xtls-rprx-vision",
				Fingerprint: "chrome",
			},
		},
	}

	yaml := clashYAML("https://oregon.example.com")
	if strings.Contains(yaml, "IP-CIDR,oregon.example.com/32") {
		t.Fatalf("clashYAML emitted invalid domain IP-CIDR rule:\n%s", yaml)
	}
	if !strings.Contains(yaml, "IP-CIDR,198.51.100.40/32,DIRECT,no-resolve") {
		t.Fatalf("clashYAML missing valid PublicIPv4 self IP-CIDR rule:\n%s", yaml)
	}
}
