package main

import "testing"

func TestAIProbeDoesNotClaimAuthenticationAsUnlock(t *testing.T) {
	ep := aiEndpoint{Name: "API", API: true}
	for _, row := range []struct {
		code               int
		body, label, state string
	}{
		{401, `{"error":"missing api key"}`, "接口可达 · 需密钥", "warn"},
		{403, `{"error":{"code":"unsupported_country_region_territory"}}`, "地区受限", "bad"},
		{403, "cf-mitigated: challenge", "人机验证", "warn"},
		{403, `{"error":"Method doesn't allow unregistered callers"}`, "接口可达 · 需密钥", "warn"},
		{0, "", "连接失败", "bad"},
	} {
		got := classifyAI(ep, row.code, row.body)
		if got.Label != row.label || got.State != row.state {
			t.Fatalf("incorrect probe semantics: %+v", got)
		}
	}
}
