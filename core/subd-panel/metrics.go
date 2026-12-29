// 首页「VPS 概览」用的本机指标采集。
// 原则：全部读本机，不依赖 Cloudflare 面板接口 —— 面板是展示层，不该成为首页的数据依赖。

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// vpsOverview 首页顶部展示的一组指标。
type vpsOverview struct {
	Node        string  // 节点名
	Region      string  // 地区
	OS          string  // 系统
	Kernel      string  // 内核版本
	CPUModel    string  // CPU 型号
	CPUPct      float64 // CPU 使用率（%）
	MemUsedMB   int64
	MemTotalMB  int64
	MemPct      float64
	DiskUsedGB  float64
	DiskTotalGB float64
	DiskPct     float64
	MonthUp     int64   // 月度上行字节
	MonthDown   int64   // 月度下行字节
	MonthPct    float64 // 月度流量占配额百分比
	QuotaGB     int64
	NetUpBps    int64 // 实时上行 B/s
	NetDownBps  int64
	UptimeS     int64
	IP          string
	CollectedAt time.Time // 本次本机采集时间
}

// trafficState 对应探针写的账本文件，只取需要的字段。
type trafficState struct {
	Period     string `json:"period"`
	PeriodUp   int64  `json:"period_up"`
	PeriodDown int64  `json:"period_down"`
	ResetDay   int    `json:"reset_day"`
}

// 差值指标（CPU、网速）由后台采样器每 10 秒更新一次，页面渲染只读缓存。
var (
	ovMu           sync.Mutex
	prevCPU        cpuSample
	prevAtCPU      time.Time
	lastCPUPct     float64
	hasCPURate     bool
	prevNet        netSample
	prevAt         time.Time
	lastNetUpBps   int64
	lastNetDownBps int64
)

// liveFreshWindow 内有过采集就算在线。
const liveFreshWindow = 3 * time.Minute

type cpuSampleKind int

const (
	cpuSampleNone       cpuSampleKind = iota
	cpuSampleCgroupUsec               // total：cgroup 累计 CPU 微秒
	cpuSampleProcStat                 // total/idle：/proc/stat 累计 tick
)

type cpuSample struct {
	kind        cpuSampleKind
	idle, total uint64
}

type netSample struct{ up, down uint64 }

// isContainerEnv 判断当前是否运行在容器（LXC/Docker 等）中。
// KVM/物理机上 /proc/stat 是真实的整机 CPU；容器里 /proc/stat 可能暴露宿主机全部核心，需优先读 cgroup。
func isContainerEnv(hasDockerEnv, hasCgroupCPUMax bool, pid1Environ []byte) bool {
	if hasDockerEnv || hasCgroupCPUMax {
		return true
	}
	return strings.Contains(string(pid1Environ), "container=")
}

func isContainerized() bool {
	_, dockerErr := os.Stat("/.dockerenv")
	_, maxErr := os.Stat("/sys/fs/cgroup/cpu.max")
	envBytes, _ := os.ReadFile("/proc/1/environ")
	return isContainerEnv(dockerErr == nil, maxErr == nil, envBytes)
}

// parseCgroupCPUMaxCores 解析 cgroup v2 cpu.max（如 "200000 100000" -> 2.0 核；"max 100000" -> 无配额）。
func parseCgroupCPUMaxCores(b []byte) (float64, bool) {
	f := strings.Fields(strings.TrimSpace(string(b)))
	if len(f) < 2 || f[0] == "max" {
		return 0, false
	}
	quota, qerr := strconv.ParseFloat(f[0], 64)
	period, perr := strconv.ParseFloat(f[1], 64)
	if qerr != nil || perr != nil || quota <= 0 || period <= 0 {
		return 0, false
	}
	return quota / period, true
}

// parseCgroupV1QuotaCores 解析 cgroup v1 cpu.cfs_quota_us / cpu.cfs_period_us。
func parseCgroupV1QuotaCores(quotaBytes, periodBytes []byte) (float64, bool) {
	quota, qerr := strconv.ParseFloat(strings.TrimSpace(string(quotaBytes)), 64)
	period, perr := strconv.ParseFloat(strings.TrimSpace(string(periodBytes)), 64)
	if qerr != nil || perr != nil || quota <= 0 || period <= 0 {
		return 0, false
	}
	return quota / period, true
}

// effectiveCPUCores 返回用于归一化 cgroup CPU 时间的有效核数（容器有配额时取配额，不误除宿主机总核数）。
func effectiveCPUCores() float64 {
	cores := float64(max(1, runtime.NumCPU()))
	if b, err := os.ReadFile("/sys/fs/cgroup/cpu.max"); err == nil {
		if q, ok := parseCgroupCPUMaxCores(b); ok && q < cores {
			return q
		}
	}
	qb, qerr := os.ReadFile("/sys/fs/cgroup/cpu/cpu.cfs_quota_us")
	pb, perr := os.ReadFile("/sys/fs/cgroup/cpu/cpu.cfs_period_us")
	if qerr == nil && perr == nil {
		if q, ok := parseCgroupV1QuotaCores(qb, pb); ok && q < cores {
			return q
		}
	}
	return cores
}

// readCPUSample 在容器中优先读 cgroup 累计 CPU 时间（避免读到宿主机全部核心）；
// 在 KVM / 独立主机上优先读 /proc/stat（涵盖内核/中断/steal 且口径与 top/vmstat 一致）。
func readCPUSample() cpuSample {
	if isContainerized() {
		if b, err := os.ReadFile("/sys/fs/cgroup/cpu.stat"); err == nil {
			if s, ok := parseCgroupCPUStat(b); ok {
				return s
			}
		}
		if b, err := os.ReadFile("/sys/fs/cgroup/cpuacct/cpuacct.usage"); err == nil {
			if s, ok := parseCgroupCPUAcct(b); ok {
				return s
			}
		}
	}
	if b, err := os.ReadFile("/proc/stat"); err == nil {
		if s, ok := parseProcStatCPU(b); ok {
			return s
		}
	}
	if b, err := os.ReadFile("/sys/fs/cgroup/cpu.stat"); err == nil {
		if s, ok := parseCgroupCPUStat(b); ok {
			return s
		}
	}
	if b, err := os.ReadFile("/sys/fs/cgroup/cpuacct/cpuacct.usage"); err == nil {
		if s, ok := parseCgroupCPUAcct(b); ok {
			return s
		}
	}
	return cpuSample{}
}

// parseCgroupCPUStat 解析 cgroup v2 cpu.stat 的 usage_usec。
func parseCgroupCPUStat(b []byte) (cpuSample, bool) {
	for _, ln := range strings.Split(string(b), "\n") {
		if v, found := strings.CutPrefix(ln, "usage_usec "); found {
			n, err := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
			return cpuSample{kind: cpuSampleCgroupUsec, total: n}, err == nil
		}
	}
	return cpuSample{}, false
}

// parseCgroupCPUAcct 解析 cgroup v1 cpuacct.usage（纳秒），换算成微秒。
func parseCgroupCPUAcct(b []byte) (cpuSample, bool) {
	n, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	if err != nil {
		return cpuSample{}, false
	}
	return cpuSample{kind: cpuSampleCgroupUsec, total: n / 1000}, true
}

// parseProcStatCPU 解析 /proc/stat 首行：total 取 user..steal，idle 取 idle+iowait。
// guest/guest_nice 已计入 user/nice，不重复累加。
func parseProcStatCPU(b []byte) (cpuSample, bool) {
	line, _, _ := strings.Cut(string(b), "\n")
	f := strings.Fields(line)
	if len(f) < 5 || f[0] != "cpu" {
		return cpuSample{}, false
	}
	s := cpuSample{kind: cpuSampleProcStat}
	for i, v := range f[1:min(len(f), 9)] {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return cpuSample{}, false
		}
		s.total += n
		if i == 3 || i == 4 {
			s.idle += n
		}
	}
	return s, true
}

// computeCPUPct 用两次同源采样算 CPU 使用率（0..100）。
// cgroup：CPU 微秒 / 墙钟毫秒，再按有效核数归一；/proc/stat：非空闲 tick 占总 tick 的比例。
func computeCPUPct(prev, cur cpuSample, elapsed time.Duration, cores float64) (float64, bool) {
	if prev.kind == cpuSampleNone || prev.kind != cur.kind || cur.total < prev.total {
		return 0, false
	}
	var pct float64
	switch cur.kind {
	case cpuSampleProcStat:
		deltaTotal := cur.total - prev.total
		if deltaTotal == 0 || cur.idle < prev.idle {
			return 0, false
		}
		deltaIdle := min(cur.idle-prev.idle, deltaTotal)
		pct = float64(deltaTotal-deltaIdle) / float64(deltaTotal) * 100
	case cpuSampleCgroupUsec:
		elapsedMs := float64(elapsed.Milliseconds())
		if elapsedMs <= 0 {
			return 0, false
		}
		if cores <= 0 {
			cores = 1
		}
		pct = float64(cur.total-prev.total) / 1000.0 / elapsedMs * 100 / cores
	}
	return min(max(pct, 0), 100), true
}

// formatCPUPct 格式化 CPU 百分比，保留 1 位小数避免多核低负载被四舍五入成 0%。
func formatCPUPct(pct float64) string {
	pct = min(max(pct, 0), 100)
	if pct >= 99.95 {
		return "100%"
	}
	return fmt.Sprintf("%.1f%%", pct)
}

// formatMemUsage 自动换算内存展示单位：小于 1 GiB 显示 MB，>= 1 GiB 显示 GB，>= 1 TiB 显示 TB。
func formatMemUsage(usedMB, totalMB int64) string {
	if totalMB >= 1024*1024 {
		return fmt.Sprintf("%.1f / %.1f TB", float64(usedMB)/(1024*1024), float64(totalMB)/(1024*1024))
	}
	if totalMB >= 1024 {
		return fmt.Sprintf("%.1f / %.1f GB", float64(usedMB)/1024.0, float64(totalMB)/1024.0)
	}
	return fmt.Sprintf("%d / %d MB", usedMB, totalMB)
}

func readNetSample() netSample {
	dev, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return netSample{}
	}
	route, _ := os.ReadFile("/proc/net/route")
	rx, tx, _ := readNetDevBytes(dev, selectPrimaryNetIface(route, dev))
	return netSample{up: tx, down: rx}
}

// isVirtualIface 排除回环、隧道、容器与组网网卡，只留物理出口。
func isVirtualIface(name string) bool {
	if name == "lo" {
		return true
	}
	for _, p := range []string{"tun", "tap", "docker", "veth", "br-", "virbr", "wg", "tailscale"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	// EasyTier 的 et0 / et_xxx；不能误伤 eth0。
	return len(name) > 2 && strings.HasPrefix(name, "et") && (name[2] == '_' || name[2] >= '0' && name[2] <= '9')
}

// selectPrimaryNetIface 选出口网卡：先取 /proc/net/route 里 metric 最小的默认路由，
// 没有就取 /proc/net/dev 里累计流量最大的物理网卡。
func selectPrimaryNetIface(routeData, netDevData []byte) string {
	best, bestMetric := "", uint64(1<<63)
	for _, ln := range strings.Split(string(routeData), "\n") {
		f := strings.Fields(ln)
		if len(f) < 7 || f[1] != "00000000" || isVirtualIface(f[0]) {
			continue
		}
		if metric, err := strconv.ParseUint(f[6], 10, 64); err == nil && metric < bestMetric {
			best, bestMetric = f[0], metric
		}
	}
	if best != "" {
		return best
	}
	var bestBytes uint64
	for _, row := range netDevRows(netDevData) {
		if isVirtualIface(row.name) {
			continue
		}
		if best == "" || row.rx+row.tx > bestBytes {
			best, bestBytes = row.name, row.rx+row.tx
		}
	}
	return best
}

// readNetDevBytes 取某张网卡的累计收发字节。
func readNetDevBytes(netDevData []byte, iface string) (rx, tx uint64, ok bool) {
	for _, row := range netDevRows(netDevData) {
		if row.name == iface {
			return row.rx, row.tx, true
		}
	}
	return 0, 0, false
}

type netDevRow struct {
	name   string
	rx, tx uint64
}

func netDevRows(netDevData []byte) []netDevRow {
	var rows []netDevRow
	for _, ln := range strings.Split(string(netDevData), "\n") {
		name, rest, found := strings.Cut(ln, ":")
		if !found {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		rx, rerr := strconv.ParseUint(f[0], 10, 64)
		tx, terr := strconv.ParseUint(f[8], 10, 64)
		if rerr != nil || terr != nil {
			continue
		}
		rows = append(rows, netDevRow{name: strings.TrimSpace(name), rx: rx, tx: tx})
	}
	return rows
}

func readMem() (usedMB, totalMB int64) {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	var total, avail int64
	for _, ln := range strings.Split(string(b), "\n") {
		f := strings.Fields(ln)
		if len(f) < 2 {
			continue
		}
		v, _ := strconv.ParseInt(f[1], 10, 64)
		switch f[0] {
		case "MemTotal:":
			total = v
		case "MemAvailable:":
			avail = v
		}
	}
	return (total - avail) / 1024, total / 1024
}

// readDisk 读根分区容量。实现放在 disk_linux.go（跨平台编译时用 mock），
// 这样在本机（Windows）做语法检查也能过。

// newestFirst 按修改时间从新到旧列出匹配 pattern 的文件。
func newestFirst(pattern string) []string {
	paths, _ := filepath.Glob(pattern)
	mtime := make(map[string]time.Time, len(paths))
	for _, p := range paths {
		if fi, err := os.Stat(p); err == nil {
			mtime[p] = fi.ModTime()
		}
	}
	sort.SliceStable(paths, func(i, j int) bool { return mtime[paths[i]].After(mtime[paths[j]]) })
	return paths
}

// outboundGuardStatePath 优先用显式配置；未配置但启用了 outbound-guard 时，取最新的 /var/lib/*-monitor/traffic.json。
func outboundGuardStatePath() string {
	if p := strings.TrimSpace(cfg.OutboundGuardStateFile); p != "" {
		return p
	}
	if !pluginEnabled("outbound-guard") {
		return ""
	}
	if paths := newestFirst("/var/lib/*-monitor/traffic.json"); len(paths) > 0 {
		return paths[0]
	}
	return ""
}

func readOutboundGuardState(path string) (outboundGuardState, bool) {
	var gs outboundGuardState
	if path == "" {
		return gs, false
	}
	raw, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(raw, &gs) != nil || gs.CapBytes <= 0 {
		return gs, false
	}
	return gs, true
}

func readTrafficState() trafficState {
	candidates := append([]string{strings.TrimSpace(cfg.TrafficStateFile), "/opt/cfagent/traffic-state.json"},
		newestFirst("/opt/cf-vps-monitor/*/state/traffic-state.json")...)
	return readTrafficStateFrom(candidates, outboundGuardStatePath(), pluginEnabled("outbound-guard"))
}

// readTrafficStateFrom 启用出站保护时以它的计数为准；否则取第一个有效的探针账本，最后才退回出站保护文件。
func readTrafficStateFrom(candidates []string, guardPath string, preferGuard bool) trafficState {
	gs, guardOK := readOutboundGuardState(guardPath)
	guard := trafficState{Period: "outbound-guard", PeriodUp: gs.UsedBytes, ResetDay: 1}
	if preferGuard && guardOK {
		return guard
	}
	for _, p := range candidates {
		if p == "" {
			continue
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var t trafficState
		if json.Unmarshal(raw, &t) == nil && t.Period != "" {
			return t
		}
	}
	if guardOK {
		return guard
	}
	return trafficState{}
}

func readUptime() int64 {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return int64(v)
}

func readOSName() string {
	b, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return "Linux"
	}
	for _, ln := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(ln, "PRETTY_NAME=") {
			return strings.Trim(strings.TrimPrefix(ln, "PRETTY_NAME="), "\"")
		}
	}
	return "Linux"
}

func readKernel() string {
	b, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func readCPUModel() string {
	b, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		return ""
	}
	for _, ln := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(ln, "model name") {
			if i := strings.Index(ln, ":"); i > 0 {
				return strings.TrimSpace(ln[i+1:])
			}
		}
	}
	return ""
}

// sampleRatesLocked 采一次 CPU 与网卡计数，和上一次求差后更新缓存。调用方持有 ovMu。
func sampleRatesLocked(now time.Time) {
	cur := readCPUSample()
	if pct, ok := computeCPUPct(prevCPU, cur, now.Sub(prevAtCPU), effectiveCPUCores()); ok {
		lastCPUPct = pct
		hasCPURate = true
	}
	prevCPU, prevAtCPU = cur, now

	curNet := readNetSample()
	if sec := now.Sub(prevAt).Seconds(); !prevAt.IsZero() && sec > 0 && curNet.up >= prevNet.up && curNet.down >= prevNet.down {
		lastNetUpBps = int64(float64(curNet.up-prevNet.up) / sec)
		lastNetDownBps = int64(float64(curNet.down-prevNet.down) / sec)
	}
	prevNet, prevAt = curNet, now
}

func sampleOverviewRates() {
	ovMu.Lock()
	defer ovMu.Unlock()
	sampleRatesLocked(time.Now())
}

// startOverviewSampler 启动即取基线，0.5 秒后拿到第一个真实差值，之后每 10 秒采一次，
// 首页打开时 CPU 与网速已经有值；systemd 服务状态也在这里缓存，页面渲染不再起子进程。
func startOverviewSampler() {
	sampleOverviewRates()
	go refreshAutoRegionFlag()
	go func() {
		refreshServiceStates()
		time.Sleep(500 * time.Millisecond)
		sampleOverviewRates()
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			sampleOverviewRates()
			refreshServiceStates()
		}
	}()
}

// collectVPSOverview 采集一次首页指标。
// CPU 与网速读采样器缓存；距上次采样已过 2 秒（或从未拿到差值且已过 300ms）才在这里补采，
// 窗口太短时 usage_usec 的精度噪声会把低负载放大。
func collectVPSOverview() vpsOverview {
	ovMu.Lock()
	defer ovMu.Unlock()

	o := vpsOverview{
		Node:     brandName(),
		Region:   defaultRegionName(),
		OS:       readOSName(),
		Kernel:   readKernel(),
		CPUModel: readCPUModel(),
		IP:       primaryHost(),
	}

	now := time.Now()
	if prevCPU.kind == cpuSampleNone || now.Sub(prevAtCPU) >= 2*time.Second || (!hasCPURate && now.Sub(prevAtCPU) >= 300*time.Millisecond) {
		sampleRatesLocked(now)
	}
	o.CPUPct = lastCPUPct
	o.NetUpBps, o.NetDownBps = lastNetUpBps, lastNetDownBps
	o.CollectedAt = now

	o.MemUsedMB, o.MemTotalMB = readMem()
	if o.MemTotalMB > 0 {
		o.MemPct = float64(o.MemUsedMB) / float64(o.MemTotalMB) * 100
	}
	o.DiskUsedGB, o.DiskTotalGB, o.DiskPct = readDisk()

	ts := readTrafficState()
	o.MonthUp, o.MonthDown = ts.PeriodUp, ts.PeriodDown
	if ts.Period == "" && ts.PeriodUp == 0 && ts.PeriodDown == 0 {
		// 没有探针账本时退回主出口网卡基线，避免显示 0.0 GB。
		o.MonthUp, _, _, _ = trafficInfo()
	}

	o.QuotaGB = cfg.TrafficGB
	if o.QuotaGB > 0 {
		// 与看板同口径：按 1024 进制把已用字节换算成 GB
		usedGB := float64(o.MonthUp+o.MonthDown) / (1024 * 1024 * 1024)
		o.MonthPct = usedGB / float64(o.QuotaGB) * 100
	}

	o.UptimeS = readUptime()
	return o
}

func humanGB(n int64) string {
	return fmt.Sprintf("%.1f GB", float64(n)/(1024*1024*1024))
}

// liveStatusFresh 判断采集脚本写的 status.json 是否还新鲜。
func liveStatusFresh(st liveStatus) bool {
	t, err := time.Parse(time.RFC3339, st.TS)
	return err == nil && time.Since(t) < liveFreshWindow
}

// overviewState 决定顶部的状态徽标：status.json 或本机采集任一新鲜就算在线。
// 没装旧版采集脚本的机器只有本机采集，不能因此显示数据滞后。
func overviewState(o vpsOverview) struct{ Pill, Cls string } {
	localFresh := !o.CollectedAt.IsZero() && time.Since(o.CollectedAt) < liveFreshWindow
	if localFresh || liveStatusFresh(loadLiveStatus()) {
		return struct{ Pill, Cls string }{"在线", "ok"}
	}
	return struct{ Pill, Cls string }{"数据滞后", "warn"}
}

var (
	svcStatesMu sync.RWMutex
	svcStates   map[string]string
)

// refreshServiceStates 由采样器调用，缓存服务条用到的 systemd 状态。
func refreshServiceStates() {
	next := map[string]string{"subd": hubQuerySystemd("subd")}
	for unit, plugin := range map[string]string{"sing-box": "sing-box", "nps": "nps", "agentstats": "agent-stats"} {
		if pluginEnabled(plugin) {
			next[unit] = hubQuerySystemd(unit)
		}
	}
	if pluginEnabled("shypanel-agent") {
		next["monitor"] = queryMonitorState()
	}
	svcStatesMu.Lock()
	svcStates = next
	svcStatesMu.Unlock()
}

// queryMonitorState 探针可能是 vps-hub-monitor-agent，也可能是旧的 cf-vps-monitor-agent*。
func queryMonitorState() string {
	state := hubQuerySystemd("vps-hub-monitor-agent")
	if state == "active" {
		return state
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "systemctl", "list-units", "--type=service", "--state=active", "--no-legend", "--plain", "cf-vps-monitor-agent*").Output()
	if strings.TrimSpace(string(out)) != "" {
		return "active"
	}
	return state
}

// withLiveServiceStates 在 status.json 缺失、过期或个别服务字段为空时，用缓存的 systemd 状态补全服务条。
func withLiveServiceStates(st liveStatus) liveStatus {
	svcStatesMu.RLock()
	m := svcStates
	svcStatesMu.RUnlock()
	if m == nil {
		return st
	}
	if !liveStatusFresh(st) {
		st.Services.Subd = m["subd"]
		st.Services.Singbox = m["sing-box"]
		st.Services.Nps = m["nps"]
		st.Services.Agentstats = m["agentstats"]
		st.Services.Monitor = m["monitor"]
		return st
	}
	fill := func(cur *string, key string) {
		if strings.TrimSpace(*cur) == "" {
			*cur = m[key]
		}
	}
	fill(&st.Services.Subd, "subd")
	fill(&st.Services.Singbox, "sing-box")
	fill(&st.Services.Nps, "nps")
	fill(&st.Services.Agentstats, "agentstats")
	fill(&st.Services.Monitor, "monitor")
	return st
}

// humanRate 把 B/s 变成可读文本。
func humanRate(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B/s", n)
	}
	const u = 1024.0
	f := float64(n)
	if f < u*u {
		return fmt.Sprintf("%.0f KB/s", f/u)
	}
	return fmt.Sprintf("%.1f MB/s", f/(u*u))
}

// bestNode 从 "tag:delay,tag:delay" 串里取延迟最小的一个，给首页"延迟最优"用。
func bestNode(top string) string {
	best, bestD := "", 1<<30
	for _, part := range strings.Split(top, ",") {
		part = strings.TrimSpace(part)
		i := strings.LastIndex(part, ":")
		if i <= 0 {
			continue
		}
		d, err := strconv.Atoi(part[i+1:])
		if err != nil {
			continue
		}
		if d < bestD {
			best, bestD = part[:i], d
		}
	}
	if best == "" {
		return "—"
	}
	return fmt.Sprintf("%s %dms", best, bestD)
}
