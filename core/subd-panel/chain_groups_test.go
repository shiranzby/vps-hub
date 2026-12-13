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

func TestRenderSubscriptionCardPublicVsLoopback(t *testing.T) {
	oldCfg := cfg
	defer func() { cfg = oldCfg }()

	// 1. PublicListen 0.0.0.0:9506 + dual-stack -> IPv4 直连, IPv6 直连, Cloudflare 加速, 折叠域名兜底
	cfg = Config{PublicListen: "0.0.0.0:9506", PublicIPv6: "2001:db8::1"}
	h1 := renderSubscriptionCard(
		"https://hk-direct.example.com/sub?token=t",
		"https://hk.example.com/sub?token=t",
		"http://203.0.113.10:9506/sub?token=t",
		"http://[2001:db8::1]:9506/sub?token=t",
		"https://hk.example.com/sub?token=t&target=clash",
		"https://hk.example.com/sub?token=t&target=singbox",
		"", "",
	)
	for _, want := range []string{"IPv4 直连", "IPv6 直连", "Cloudflare 加速", "域名直连备用入口", "http://203.0.113.10:9506/sub?token=t"} {
		if !strings.Contains(h1, want) {
			t.Fatalf("publicDirect card missing %q:\n%s", want, h1)
		}
	}

	// 2. PublicListen 127.0.0.1:9506 + DirectOnly -> 域名直连为主区, 不下发死链 :9506
	cfg = Config{PublicListen: "127.0.0.1:9506", DirectOnly: true}
	h2 := renderSubscriptionCard(
		"https://oregon.example.com/sub?token=t",
		"https://oregon.example.com/sub?token=t",
		"",
		"http://198.51.100.40:9506/sub?token=t",
		"https://oregon.example.com/sub?token=t&target=clash",
		"https://oregon.example.com/sub?token=t&target=singbox",
		"", "",
	)
	if strings.Contains(h2, ":9506/sub") || strings.Contains(h2, "Cloudflare 加速") {
		t.Fatalf("loopback DirectOnly card should not expose :9506 or Cloudflare:\n%s", h2)
	}
	if !strings.Contains(h2, "https://oregon.example.com/sub?token=t") {
		t.Fatalf("loopback DirectOnly card missing domain subscription URL:\n%s", h2)
	}
}
