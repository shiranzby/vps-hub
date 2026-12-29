package main

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func approx(a, b float64) bool { return math.Abs(a-b) < 0.01 }

func TestComputeCPUPctCgroupNormalizesByCores(t *testing.T) {
	prev := cpuSample{kind: cpuSampleCgroupUsec, total: 1_000_000}
	cur := cpuSample{kind: cpuSampleCgroupUsec, total: 3_000_000}
	pct, ok := computeCPUPct(prev, cur, 2*time.Second, 2)
	if !ok || !approx(pct, 50) {
		t.Fatalf("2s of CPU over 2s on 2 cores: got %.2f ok=%v, want 50", pct, ok)
	}
	pct, ok = computeCPUPct(prev, cur, 2500*time.Millisecond, 1)
	if !ok || !approx(pct, 80) {
		t.Fatalf("2s of CPU over 2.5s on 1 core: got %.2f ok=%v, want 80", pct, ok)
	}
}

func TestComputeCPUPctProcStatUsesIdleDelta(t *testing.T) {
	prev, ok := parseProcStatCPU([]byte("cpu  500 0 200 700 100 0 0 0 0 0\ncpu0 1 2 3 4\n"))
	if !ok {
		t.Fatal("parseProcStatCPU rejected a valid line")
	}
	cur, ok := parseProcStatCPU([]byte("cpu  560 0 240 780 120 0 0 0 0 0\n"))
	if !ok {
		t.Fatal("parseProcStatCPU rejected a valid line")
	}
	pct, ok := computeCPUPct(prev, cur, 10*time.Second, 64)
	if !ok || !approx(pct, 50) {
		t.Fatalf("100 busy of 200 ticks: got %.2f ok=%v, want 50", pct, ok)
	}
}

func TestComputeCPUPctRejectsMismatchedOrMissingSamples(t *testing.T) {
	cg := cpuSample{kind: cpuSampleCgroupUsec, total: 10}
	ps := cpuSample{kind: cpuSampleProcStat, total: 20, idle: 5}
	if _, ok := computeCPUPct(cpuSample{}, cg, 3*time.Second, 1); ok {
		t.Fatal("no baseline must not produce a value")
	}
	if _, ok := computeCPUPct(cg, ps, 3*time.Second, 1); ok {
		t.Fatal("mixed sample kinds must not produce a value")
	}
}

func TestParseCgroupSources(t *testing.T) {
	s, ok := parseCgroupCPUStat([]byte("usage_usec 123456\nuser_usec 1\nsystem_usec 2\n"))
	if !ok || s.kind != cpuSampleCgroupUsec || s.total != 123456 {
		t.Fatalf("cpu.stat: got %+v ok=%v", s, ok)
	}
	s, ok = parseCgroupCPUAcct([]byte("5000000\n"))
	if !ok || s.kind != cpuSampleCgroupUsec || s.total != 5000 {
		t.Fatalf("cpuacct.usage: got %+v ok=%v", s, ok)
	}
}

func TestCollectVPSOverviewKeepsRatesOnRapidRequests(t *testing.T) {
	ovMu.Lock()
	saved := struct {
		cpu      cpuSample
		at       time.Time
		pct      float64
		hasRate  bool
		up, down int64
	}{prevCPU, prevAtCPU, lastCPUPct, hasCPURate, lastNetUpBps, lastNetDownBps}
	prevCPU = cpuSample{kind: cpuSampleCgroupUsec, total: 42}
	prevAtCPU = time.Now()
	lastCPUPct, hasCPURate, lastNetUpBps, lastNetDownBps = 12.5, true, 2048, 4096
	ovMu.Unlock()
	defer func() {
		ovMu.Lock()
		prevCPU, prevAtCPU, lastCPUPct, hasCPURate, lastNetUpBps, lastNetDownBps = saved.cpu, saved.at, saved.pct, saved.hasRate, saved.up, saved.down
		ovMu.Unlock()
	}()

	o := collectVPSOverview()
	if o.CPUPct != 12.5 || o.NetUpBps != 2048 || o.NetDownBps != 4096 {
		t.Fatalf("rapid request lost cached rates: cpu=%.1f up=%d down=%d", o.CPUPct, o.NetUpBps, o.NetDownBps)
	}
	if o.CollectedAt.IsZero() || time.Since(o.CollectedAt) > time.Minute {
		t.Fatalf("CollectedAt not set: %v", o.CollectedAt)
	}
}

func withStatusFile(t *testing.T, body string) {
	t.Helper()
	old := statusPath
	t.Cleanup(func() { statusPath = old })
	statusPath = filepath.Join(t.TempDir(), "status.json")
	if body != "" {
		if err := os.WriteFile(statusPath, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOverviewStateOnlineFromLocalCollection(t *testing.T) {
	stale := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	for name, body := range map[string]string{"missing": "", "stale": `{"ts":"` + stale + `"}`} {
		t.Run(name, func(t *testing.T) {
			withStatusFile(t, body)
			got := overviewState(vpsOverview{CollectedAt: time.Now()})
			if got.Pill != "在线" || got.Cls != "ok" {
				t.Fatalf("fresh local collection with %s status.json: got %+v", name, got)
			}
			got = overviewState(vpsOverview{CollectedAt: time.Now().Add(-10 * time.Minute)})
			if got.Pill != "数据滞后" || got.Cls != "warn" {
				t.Fatalf("stale local collection with %s status.json: got %+v", name, got)
			}
		})
	}
}

func TestSelectPrimaryNetIfaceFromDefaultRoute(t *testing.T) {
	route := []byte("Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n" +
		"docker0\t000011AC\t00000000\t0001\t0\t0\t0\t0000FFFF\t0\t0\t0\n" +
		"ens4\t00000000\t0100800A\t0003\t0\t0\t100\t00000000\t0\t0\t0\n" +
		"ens4\t0000800A\t00000000\t0001\t0\t0\t100\t00FFFFFF\t0\t0\t0\n")
	dev := []byte("Inter-|   Receive                                                |  Transmit\n" +
		" face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed\n" +
		"    lo: 9999 10 0 0 0 0 0 0 9999 10 0 0 0 0 0 0\n" +
		"docker0: 5 1 0 0 0 0 0 0 7 1 0 0 0 0 0 0\n" +
		"  ens4: 1000 20 0 0 0 0 0 0 2000 30 0 0 0 0 0 0\n")
	if got := selectPrimaryNetIface(route, dev); got != "ens4" {
		t.Fatalf("default route iface: got %q, want ens4", got)
	}
	if got := selectPrimaryNetIface(nil, dev); got != "ens4" {
		t.Fatalf("/proc/net/dev fallback: got %q, want ens4", got)
	}
	rx, tx, ok := readNetDevBytes(dev, "ens4")
	if !ok || rx != 1000 || tx != 2000 {
		t.Fatalf("readNetDevBytes(ens4): rx=%d tx=%d ok=%v", rx, tx, ok)
	}
	if _, _, ok := readNetDevBytes(dev, "eth0"); ok {
		t.Fatal("readNetDevBytes found a missing eth0")
	}
}

func TestResolveSiteFlagCodeSouthCarolina(t *testing.T) {
	old := cfg
	defer func() { cfg = old }()
	cfg = Config{BrandName: "SC-VPS"}
	if got := resolveSiteFlagCode(); got != "US" {
		t.Fatalf("BrandName SC-VPS: got %q, want US", got)
	}
	cfg = Config{SubscribeHost: "sc.shyvps.cc.cd"}
	if got := resolveSiteFlagCode(); got != "US" {
		t.Fatalf("SubscribeHost sc.shyvps.cc.cd: got %q, want US", got)
	}
	if got := defaultRegionName(); got != "United States, US" {
		t.Fatalf("region: got %q", got)
	}
}

func TestWithLiveServiceStatesFillsMissingFieldsWhenFresh(t *testing.T) {
	svcStatesMu.Lock()
	saved := svcStates
	svcStates = map[string]string{
		"subd":       "active",
		"sing-box":   "active",
		"nps":        "active",
		"agentstats": "active",
		"monitor":    "inactive",
	}
	svcStatesMu.Unlock()
	defer func() {
		svcStatesMu.Lock()
		svcStates = saved
		svcStatesMu.Unlock()
	}()

	var st liveStatus
	st.TS = time.Now().UTC().Format(time.RFC3339)
	st.Services.Subd = "active"
	st.Services.Singbox = "active"

	got := withLiveServiceStates(st)
	if got.Services.Agentstats != "active" || got.Services.Monitor != "inactive" {
		t.Fatalf("expected missing fields filled from cached systemd states, got %+v", got.Services)
	}
}

func writeJSONFile(t *testing.T, path, body string, mtime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func TestReadTrafficStateFromDiscoversDynamicMonitorDir(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	writeJSONFile(t, filepath.Join(root, "0b7f1c52-9a4e-4d3b-8f21-6e5d4c3b2a10", "state", "traffic-state.json"),
		`{"period":"2026-11","period_up":1,"period_down":2,"reset_day":3}`, now.Add(-48*time.Hour))
	writeJSONFile(t, filepath.Join(root, "f3e2d1c0-1234-4abc-9def-0123456789ab", "state", "traffic-state.json"),
		`{"period":"2026-12","period_up":100,"period_down":200,"reset_day":5}`, now)

	candidates := append([]string{"", filepath.Join(root, "missing.json")}, newestFirst(filepath.Join(root, "*", "state", "traffic-state.json"))...)
	got := readTrafficStateFrom(candidates, "", false)
	want := trafficState{Period: "2026-12", PeriodUp: 100, PeriodDown: 200, ResetDay: 5}
	if got != want {
		t.Fatalf("dynamic probe ledger: got %+v, want %+v", got, want)
	}
}

func TestReadTrafficStateFromOutboundGuard(t *testing.T) {
	root := t.TempDir()
	ledger := filepath.Join(root, "ledger.json")
	guard := filepath.Join(root, "traffic.json")
	writeJSONFile(t, ledger, `{"period":"2026-12","period_up":100,"period_down":200,"reset_day":5}`, time.Now())
	writeJSONFile(t, guard, `{"used_bytes":7000,"cap_bytes":190000}`, time.Now())
	guardState := trafficState{Period: "outbound-guard", PeriodUp: 7000, ResetDay: 1}

	if got := readTrafficStateFrom([]string{ledger}, guard, true); got != guardState {
		t.Fatalf("enabled outbound-guard must win: got %+v", got)
	}
	if got := readTrafficStateFrom([]string{ledger}, guard, false); got.Period != "2026-12" || got.PeriodUp != 100 {
		t.Fatalf("probe ledger must win without outbound-guard: got %+v", got)
	}
	if got := readTrafficStateFrom([]string{filepath.Join(root, "missing.json")}, guard, false); got != guardState {
		t.Fatalf("guard file is the last fallback: got %+v", got)
	}
	if got := readTrafficStateFrom(nil, "", true); got != (trafficState{}) {
		t.Fatalf("nothing available must be zero: got %+v", got)
	}
}

func TestResolveSiteFlagCodeUsesRegionTokens(t *testing.T) {
	old := cfg
	defer func() { cfg = old }()
	for _, tc := range []struct{ brand, want string }{
		{"Plus-VPS", "UN"},
		{"Cactus Bonus", "UN"},
		{"SC-VPS", "US"},
		{"US-Oregon", "US"},
		{"us.example.com", "US"},
		{"sg.example.com", "SG"},
		{"sg-vps", "SG"},
		{"hk-direct", "HK"},
		{"hz-vps", "CN"},
		{"jp-tokyo", "JP"},
		{"新加坡节点", "SG"},
		{"South Carolina", "US"},
	} {
		cfg = Config{BrandName: tc.brand}
		if got := resolveSiteFlagCode(); got != tc.want {
			t.Errorf("BrandName %q: got %q, want %q", tc.brand, got, tc.want)
		}
	}
}

func TestRefreshServiceStatesSkipsUninstalledPlugins(t *testing.T) {
	old := cfg
	svcStatesMu.Lock()
	saved := svcStates
	svcStatesMu.Unlock()
	defer func() {
		cfg = old
		svcStatesMu.Lock()
		svcStates = saved
		svcStatesMu.Unlock()
	}()

	cfg = Config{EnabledPlugins: []string{"nps"}}
	refreshServiceStates()
	svcStatesMu.RLock()
	got := svcStates
	svcStatesMu.RUnlock()
	for _, unit := range []string{"subd", "nps"} {
		if _, ok := got[unit]; !ok {
			t.Errorf("expected %q to be queried, got %v", unit, got)
		}
	}
	for _, unit := range []string{"sing-box", "agentstats", "monitor"} {
		if _, ok := got[unit]; ok {
			t.Errorf("uninstalled %q must not be queried, got %v", unit, got)
		}
	}
}

func TestIsContainerEnvAndCgroupQuota(t *testing.T) {
	if isContainerEnv(false, false, []byte("PATH=/usr/bin\x00")) {
		t.Fatal("KVM host must not be classified as container")
	}
	if !isContainerEnv(true, false, nil) {
		t.Fatal("dockerenv must be classified as container")
	}
	if !isContainerEnv(false, true, nil) {
		t.Fatal("cgroup v2 cpu.max must be classified as container")
	}
	if !isContainerEnv(false, false, []byte("container=lxc\x00PATH=/usr/bin")) {
		t.Fatal("container=lxc must be classified as container")
	}

	if q, ok := parseCgroupCPUMaxCores([]byte("200000 100000\n")); !ok || !approx(q, 2.0) {
		t.Fatalf("cpu.max 200000/100000: got %.2f ok=%v, want 2.0", q, ok)
	}
	if _, ok := parseCgroupCPUMaxCores([]byte("max 100000\n")); ok {
		t.Fatal("cpu.max max must report no quota")
	}
	if q, ok := parseCgroupV1QuotaCores([]byte("150000\n"), []byte("100000\n")); !ok || !approx(q, 1.5) {
		t.Fatalf("cgroup v1 quota: got %.2f ok=%v, want 1.5", q, ok)
	}
}

func TestFormatCPUPctAndMemUsage(t *testing.T) {
	for _, tc := range []struct {
		in   float64
		want string
	}{
		{-1, "0.0%"},
		{0, "0.0%"},
		{0.13, "0.1%"},
		{0.26, "0.3%"},
		{5.06, "5.1%"},
		{13.26, "13.3%"},
		{99.96, "100%"},
		{120, "100%"},
	} {
		if got := formatCPUPct(tc.in); got != tc.want {
			t.Errorf("formatCPUPct(%.2f) = %q, want %q", tc.in, got, tc.want)
		}
	}

	for _, tc := range []struct {
		used, total int64
		want        string
	}{
		{256, 488, "256 / 488 MB"},
		{340, 960, "340 / 960 MB"},
		{512, 1024, "0.5 / 1.0 GB"},
		{2542, 64313, "2.5 / 62.8 GB"},
		{1536 * 1024, 2 * 1024 * 1024, "1.5 / 2.0 TB"},
	} {
		if got := formatMemUsage(tc.used, tc.total); got != tc.want {
			t.Errorf("formatMemUsage(%d, %d) = %q, want %q", tc.used, tc.total, got, tc.want)
		}
	}
}

func TestResolveSiteFlagCodeAutoAdaptation(t *testing.T) {
	old := cfg
	defer func() { cfg = old }()

	cases := []struct {
		name       string
		cfg        Config
		wantCode   string
		wantRegion string
	}{
		{
			name:       "TW brand and host",
			cfg:        Config{BrandName: "TW-Dev-VPS", SubscribeHost: "tw.example.test"},
			wantCode:   "TW",
			wantRegion: "Taiwan, TW",
		},
		{
			name:       "TW emoji in profile title",
			cfg:        Config{BrandName: "Dev-Server", ProfileTitle: "🇹🇼 | 台湾"},
			wantCode:   "TW",
			wantRegion: "Taiwan, TW",
		},
		{
			name:       "DE emoji in node name",
			cfg:        Config{BrandName: "Dev-Server", Nodes: []Node{{Name: "🇩🇪 | 法兰克福"}}},
			wantCode:   "DE",
			wantRegion: "Germany, DE",
		},
		{
			name:       "KR host prefix",
			cfg:        Config{BrandName: "Node-1", SubscribeHost: "kr-direct.example.test"},
			wantCode:   "KR",
			wantRegion: "South Korea, KR",
		},
		{
			name:       "HK ipv6 host prefix",
			cfg:        Config{BrandName: "Node-2", SubscribeHost: "hk6-direct.example.test"},
			wantCode:   "HK",
			wantRegion: "Hong Kong, HK",
		},
		{
			name:       "MY domain vs English My brand",
			cfg:        Config{BrandName: "My-Server", SubscribeHost: "my.example.test"},
			wantCode:   "MY",
			wantRegion: "Malaysia, MY",
		},
		{
			name:       "English My brand stays UN",
			cfg:        Config{BrandName: "My-Server", SubscribeHost: "app.example.test"},
			wantCode:   "UN",
			wantRegion: "Global",
		},
		{
			name:       "All-caps MY brand matches Malaysia",
			cfg:        Config{BrandName: "MY-VPS", SubscribeHost: "app.example.test"},
			wantCode:   "MY",
			wantRegion: "Malaysia, MY",
		},
		{
			name:       "Emoji flag outside built-in SVG table falls back to ISO code badge",
			cfg:        Config{BrandName: "Ocean-VPS", ProfileTitle: "🇳🇿 | Auckland"},
			wantCode:   "NZ",
			wantRegion: "NZ",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg = tc.cfg
			if got := resolveSiteFlagCode(); got != tc.wantCode {
				t.Fatalf("resolveSiteFlagCode() = %q, want %q", got, tc.wantCode)
			}
			if got := defaultRegionName(); got != tc.wantRegion {
				t.Fatalf("defaultRegionName() = %q, want %q", got, tc.wantRegion)
			}
		})
	}

	if svg := siteFlagSVG("TW"); !strings.Contains(svg, "#000095") || !strings.Contains(svg, "#FE0000") {
		t.Fatalf("TW flag SVG missing expected colors: %s", svg)
	}
	if svg := siteFlagSVG("NZ"); !strings.Contains(svg, ">NZ<") {
		t.Fatalf("NZ fallback SVG should render ISO badge, got: %s", svg)
	}
}
