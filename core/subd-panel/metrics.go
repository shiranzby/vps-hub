// 首页「VPS 概览」用的本机指标采集。
// 原则：全部读本机，不依赖 Cloudflare 面板接口 —— 面板是展示层，不该成为首页的数据依赖。

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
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
}

const trafficStatePath = "/opt/cf-vps-monitor/2c3d95ef-0719-43cd-9fd0-1e500bdfcd00/state/traffic-state.json"

// trafficState 对应探针写的账本文件，只取需要的字段。
type trafficState struct {
	Period     string `json:"period"`
	PeriodUp   int64  `json:"period_up"`
	PeriodDown int64  `json:"period_down"`
	ResetDay   int    `json:"reset_day"`
}

var (
	ovMu       sync.Mutex
	prevCPU    cpuSample
	prevNet    netSample
	prevAt     time.Time
	prevAtCPU  time.Time
	lastCPUPct float64
)

type cpuSample struct{ idle, total uint64 }
type netSample struct{ up, down uint64 }

// readCPUSample 读容器累计 CPU 时间（微秒）。
// 优先 cgroup v2 的 cpu.stat；退化到 v1 的 cpuacct.usage（纳秒，换算成微秒）；
// 都没有才用 /proc/stat 的空闲/总量（仅容器内可见时才准）。
func readCPUSample() cpuSample {
	if b, err := os.ReadFile("/sys/fs/cgroup/cpu.stat"); err == nil {
		for _, ln := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(ln, "usage_usec ") {
				v, _ := strconv.ParseUint(strings.TrimSpace(strings.TrimPrefix(ln, "usage_usec ")), 10, 64)
				return cpuSample{total: v}
			}
		}
	}
	if b, err := os.ReadFile("/sys/fs/cgroup/cpuacct/cpuacct.usage"); err == nil {
		v, _ := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
		return cpuSample{total: v / 1000} // ns -> us
	}
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return cpuSample{}
	}
	line := strings.SplitN(string(b), "\n", 2)[0]
	f := strings.Fields(line)
	if len(f) < 5 {
		return cpuSample{}
	}
	var s cpuSample
	for i, v := range f[1:] {
		n, _ := strconv.ParseUint(v, 10, 64)
		s.total += n
		if i == 3 || i == 4 {
			s.idle += n
		}
	}
	return s
}

func readNetSample() netSample {
	b, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return netSample{}
	}
	var s netSample
	for _, ln := range strings.Split(string(b), "\n") {
		i := strings.Index(ln, ":")
		if i < 0 {
			continue
		}
		name := strings.TrimSpace(ln[:i])
		if name != "eth0" {
			continue
		}
		f := strings.Fields(ln[i+1:])
		if len(f) < 9 {
			continue
		}
		rx, _ := strconv.ParseUint(f[0], 10, 64)
		tx, _ := strconv.ParseUint(f[8], 10, 64)
		s.down, s.up = rx, tx
	}
	return s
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

func readTrafficState() trafficState {
	var t trafficState
	b, err := os.ReadFile(trafficStatePath)
	if err == nil {
		_ = json.Unmarshal(b, &t)
		return t
	}
	if p := strings.TrimSpace(cfg.OutboundGuardStateFile); p != "" {
		if gb, gerr := os.ReadFile(p); gerr == nil {
			var gs outboundGuardState
			if json.Unmarshal(gb, &gs) == nil && gs.CapBytes > 0 {
				t.PeriodUp = gs.UsedBytes
				t.ResetDay = 1
			}
		}
	}
	return t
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

// collectVPSOverview 采集一次首页指标。
// CPU 与网速是差值指标：第一次调用（或间隔过短）会返回 0，
// 所以保留上次采样，页面每分钟刷新一次即可得到稳定值。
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

	// CPU：容器内必须用 cgroup 的 usage_usec，不能用 /proc/stat。
	// LXC 里 /proc/stat 是**宿主机**的 64 核累计值，而本容器只分到 1 核（nproc=1），
	// 直接算差值得到的是整机负载（实测显示 68%，真实只有 2~5%）。
	//
	// 另外差值窗口不能太短：连续几次请求间隔只有几毫秒，
	// usage_usec 的精度噪声会把 2% 放大成 56%。这里要求至少 2 秒窗口，
	// 太短就沿用上一次的结果（页面每 60 秒自刷新，足够拿到真实值）。
	cur := readCPUSample()
	if prevCPU.total > 0 && cur.total >= prevCPU.total {
		elapsed := time.Since(prevAtCPU)
		if elapsed >= 2*time.Second {
			delta := float64(cur.total-prevCPU.total) / 1000.0 // us -> ms
			ms := float64(elapsed.Milliseconds())
			pct := delta / ms * 100
			if cores := float64(runtime.NumCPU()); cores > 1 {
				pct /= cores
			}
			if pct > 100 {
				pct = 100
			}
			o.CPUPct = pct
			lastCPUPct = pct
			prevCPU = cur
			prevAtCPU = time.Now()
		} else {
			o.CPUPct = lastCPUPct
		}
	} else {
		prevCPU = cur
		prevAtCPU = time.Now()
		o.CPUPct = lastCPUPct
	}

	// 网速：两次 /proc/net/dev 求差
	now := time.Now()
	curNet := readNetSample()
	if !prevAt.IsZero() && now.After(prevAt) && curNet.up >= prevNet.up && curNet.down >= prevNet.down {
		sec := now.Sub(prevAt).Seconds()
		if sec > 0.2 {
			o.NetUpBps = int64(float64(curNet.up-prevNet.up) / sec)
			o.NetDownBps = int64(float64(curNet.down-prevNet.down) / sec)
		}
	}
	prevNet = curNet
	prevAt = now

	o.MemUsedMB, o.MemTotalMB = readMem()
	if o.MemTotalMB > 0 {
		o.MemPct = float64(o.MemUsedMB) / float64(o.MemTotalMB) * 100
	}
	o.DiskUsedGB, o.DiskTotalGB, o.DiskPct = readDisk()

	ts := readTrafficState()
	o.MonthUp, o.MonthDown = ts.PeriodUp, ts.PeriodDown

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

// overviewState 决定顶部的状态徽标：三分钟内有过上报就算在线。
func overviewState(o vpsOverview) struct{ Pill, Cls string } {
	st := loadLiveStatus()
	seen := false
	if st.TS != "" {
		if t, err := time.Parse(time.RFC3339, st.TS); err == nil {
			seen = time.Since(t) < 3*time.Minute
		}
	}
	if seen {
		return struct{ Pill, Cls string }{"在线", "ok"}
	}
	return struct{ Pill, Cls string }{"数据滞后", "warn"}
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
