package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// latencySnapshot 是主页需要的最小延迟数据。原始 Worker 结果可以很大，
// 但页面只需要节点、运营商、地区和统计状态。
type latencySnapshot struct {
	Configured  bool
	Source      string
	MonitorID   string
	Target      string
	Status      string
	Provider    string
	MeasuredAt  string
	Allocated   int
	Returned    int
	Measured    int
	Rows        []latencyRow
	LastSuccess time.Time
	Error       string
	Stale       bool
}

type latencyRow struct {
	ID       string  `json:"id"`
	NodeName string  `json:"node_name"`
	ISP      string  `json:"node_isp"`
	Country  string  `json:"node_country"`
	Province string  `json:"province"`
	Region   string  `json:"region"`
	Code     string  `json:"code"`
	Carrier  string  `json:"carrier"`
	City     string  `json:"city"`
	Area     string  `json:"area"`
	AreaName string  `json:"area_name"`
	Local    string  `json:"local"`
	Status   int     `json:"status"`
	Error    string  `json:"error"`
	AvgMS    float64 `json:"avg_ms"`
	MinMS    float64 `json:"min_ms"`
	MaxMS    float64 `json:"max_ms"`
	Loss     float64 `json:"loss_percent"`
	Measured bool    `json:"measured"`
}

type latencyWorkerCurrent struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Provider     string `json:"provider"`
	Target       string `json:"target"`
	LatestResult *struct {
		Status         string `json:"status"`
		Provider       string `json:"provider"`
		MeasuredAt     string `json:"measured_at"`
		AllocatedCount int    `json:"allocated_count"`
		ReturnedCount  int    `json:"returned_count"`
		MeasuredCount  int    `json:"measured_count"`
		Rows           []struct {
			ID           string  `json:"id"`
			NodeName     string  `json:"node_name"`
			NodeProvince string  `json:"node_province"`
			NodeAreaName string  `json:"node_area_name"`
			NodeISP      string  `json:"node_isp"`
			NodeCountry  string  `json:"node_country"`
			NodeCity     string  `json:"node_city"`
			NodeArea     string  `json:"node_area"`
			NodeLocal    string  `json:"node_local"`
			Status       int     `json:"status"`
			AvgMS        float64 `json:"avg_ms"`
			MinMS        float64 `json:"min_ms"`
			MaxMS        float64 `json:"max_ms"`
			Loss         float64 `json:"loss_percent"`
			Error        string  `json:"error"`
			Measured     bool    `json:"measured"`
		} `json:"rows"`
	} `json:"latest_result"`
}

var latencyCache struct {
	sync.Mutex
	key       string
	expiresAt time.Time
	snapshot  latencySnapshot
	loaded    bool
}

func invalidateLatencyCache() {
	latencyCache.Lock()
	latencyCache.expiresAt = time.Time{}
	latencyCache.Unlock()
}

func latencyLatestHandler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("fresh") == "1" {
		latencyCache.Lock()
		latencyCache.expiresAt = time.Time{}
		latencyCache.Unlock()
	}
	snap := loadLatencyMonitor()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	io.WriteString(w, latencyJSON(snap))
}

func latencyRunHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.LatencyWorkerURL), "/")
	id := strings.TrimSpace(cfg.LatencyMonitorID)
	token := strings.TrimSpace(cfg.LatencyWorkerAdminToken)
	if base == "" || id == "" || token == "" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "latency_manual_trigger_unconfigured"})
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, base+"/api/run?monitor_id="+url.QueryEscape(id), strings.NewReader("{}"))
	if err != nil {
		http.Error(w, "failed to create worker request", http.StatusBadGateway)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Admin-Token", token)
	resp, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "latency_worker_unreachable"})
		return
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if readErr != nil {
		http.Error(w, "failed to read worker response", http.StatusBadGateway)
		return
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": false, "error": "latency_worker_rejected", "worker_status": resp.StatusCode,
		})
		return
	}
	invalidateLatencyCache()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusAccepted)
	if len(body) == 0 {
		_, _ = io.WriteString(w, `{"ok":true}`)
		return
	}
	_, _ = w.Write(body)
}

func loadLatencyMonitor() latencySnapshot {
	base := strings.TrimRight(strings.TrimSpace(cfg.LatencyWorkerURL), "/")
	id := strings.TrimSpace(cfg.LatencyMonitorID)
	key := base + "|" + id
	if base == "" || id == "" {
		return latencySnapshot{Status: "unconfigured"}
	}

	now := time.Now()
	latencyCache.Lock()
	if latencyCache.loaded && latencyCache.key == key && now.Before(latencyCache.expiresAt) {
		out := latencyCache.snapshot
		latencyCache.Unlock()
		return out
	}
	latencyCache.Unlock()

	out := latencySnapshot{
		Configured: true,
		Source:     base,
		MonitorID:  id,
		Status:     "unavailable",
	}
	endpoint := base + "/api/current?monitor_id=" + url.QueryEscape(id)
	client := &http.Client{Timeout: 4 * time.Second}
	resp, err := client.Get(endpoint)
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			var payload latencyWorkerCurrent
			if decodeErr := json.NewDecoder(resp.Body).Decode(&payload); decodeErr == nil {
				out = snapshotFromWorker(payload, base, id)
				if out.LatestSuccessIsValid() {
					out.LastSuccess = now
					out.Error = ""
				}
			} else {
				err = decodeErr
			}
		} else {
			err = fmt.Errorf("worker returned HTTP %d", resp.StatusCode)
		}
	}
	if err != nil {
		latencyCache.Lock()
		if latencyCache.loaded && latencyCache.key == key && len(latencyCache.snapshot.Rows) > 0 {
			out = latencyCache.snapshot
			out.Stale = true
			out.Status = "stale"
			out.Error = err.Error()
		} else {
			out.Error = err.Error()
		}
		latencyCache.Unlock()
	} else {
		latencyCache.Lock()
		latencyCache.snapshot = out
		latencyCache.key = key
		latencyCache.expiresAt = now.Add(45 * time.Second)
		latencyCache.loaded = true
		latencyCache.Unlock()
	}
	return out
}

func (s latencySnapshot) LatestSuccessIsValid() bool {
	return s.Configured && s.MeasuredAt != "" && len(s.Rows) > 0
}

func snapshotFromWorker(payload latencyWorkerCurrent, source, id string) latencySnapshot {
	out := latencySnapshot{
		Configured: true,
		Source:     source,
		MonitorID:  id,
		Target:     payload.Target,
		Status:     "no_result",
		Provider:   payload.Provider,
	}
	if payload.LatestResult == nil {
		return out
	}
	result := payload.LatestResult
	out.Status = strings.ToLower(strings.TrimSpace(result.Status))
	out.Provider = result.Provider
	out.MeasuredAt = result.MeasuredAt
	out.Allocated = result.AllocatedCount
	out.Returned = result.ReturnedCount
	out.Measured = result.MeasuredCount
	out.Rows = make([]latencyRow, 0, len(result.Rows))
	for _, row := range result.Rows {
		province := strings.TrimSpace(row.NodeProvince)
		carrier := normalizeCarrier(row.NodeISP)
		out.Rows = append(out.Rows, latencyRow{
			ID:       strings.TrimSpace(row.ID),
			NodeName: strings.TrimSpace(row.NodeName),
			ISP:      strings.TrimSpace(row.NodeISP),
			Country:  strings.TrimSpace(row.NodeCountry),
			Province: province,
			Region:   strings.TrimSpace(row.NodeAreaName),
			Code:     provinceCode(province),
			Carrier:  carrier,
			City:     strings.TrimSpace(row.NodeCity),
			Area:     strings.TrimSpace(row.NodeArea),
			AreaName: strings.TrimSpace(row.NodeAreaName),
			Local:    strings.TrimSpace(row.NodeLocal),
			Status:   row.Status,
			Error:    strings.TrimSpace(row.Error),
			AvgMS:    row.AvgMS,
			MinMS:    row.MinMS,
			MaxMS:    row.MaxMS,
			Loss:     row.Loss,
			Measured: row.Measured && row.AvgMS > 0,
		})
	}
	return out
}

func normalizeCarrier(value string) string {
	v := strings.TrimSpace(value)
	switch {
	case strings.Contains(v, "电信"):
		return "电信"
	case strings.Contains(v, "联通"):
		return "联通"
	case strings.Contains(v, "移动"):
		return "移动"
	case v == "", v == "海外":
		return "其他"
	default:
		return v
	}
}

func provinceCode(name string) string {
	v := strings.TrimSpace(name)
	v = strings.TrimSuffix(v, "省")
	v = strings.TrimSuffix(v, "市")
	v = strings.TrimSuffix(v, "自治区")
	v = strings.TrimSuffix(v, "特别行政区")
	if v == "内蒙古" || v == "广西" || v == "西藏" || v == "宁夏" || v == "新疆" {
		// 上面的通用后缀处理不会影响这些短名称。
	}
	codes := map[string]string{
		"北京": "110000", "天津": "120000", "河北": "130000", "山西": "140000",
		"内蒙古": "150000", "辽宁": "210000", "吉林": "220000", "黑龙江": "230000",
		"上海": "310000", "江苏": "320000", "浙江": "330000", "安徽": "340000",
		"福建": "350000", "江西": "360000", "山东": "370000", "河南": "410000",
		"湖北": "420000", "湖南": "430000", "广东": "440000", "广西": "450000",
		"海南": "460000", "重庆": "500000", "四川": "510000", "贵州": "520000",
		"云南": "530000", "西藏": "540000", "陕西": "610000", "甘肃": "620000",
		"青海": "630000", "宁夏": "640000", "新疆": "650000", "台湾": "710000",
		"香港": "810000", "澳门": "820000",
	}
	return codes[v]
}

type latencySummary struct {
	Label   string
	Code    string
	Carrier string
	Min     float64
	Max     float64
	Average float64
	Count   int
}

func latencySummaries(rows []latencyRow) []latencySummary {
	groups := map[string]*latencySummary{}
	for _, row := range rows {
		if !row.Measured || row.AvgMS <= 0 {
			continue
		}
		label := row.Province
		if label == "" {
			label = "海外"
		}
		key := label + "\x00" + row.Carrier
		item := groups[key]
		if item == nil {
			item = &latencySummary{Label: label, Code: row.Code, Carrier: row.Carrier, Min: row.AvgMS, Max: row.AvgMS}
			groups[key] = item
		}
		if row.AvgMS < item.Min {
			item.Min = row.AvgMS
		}
		if row.AvgMS > item.Max {
			item.Max = row.AvgMS
		}
		item.Average += row.AvgMS
		item.Count++
	}
	out := make([]latencySummary, 0, len(groups))
	for _, item := range groups {
		item.Average /= float64(item.Count)
		out = append(out, *item)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Average == out[j].Average {
			return out[i].Label+out[i].Carrier < out[j].Label+out[j].Carrier
		}
		return out[i].Average < out[j].Average
	})
	return out
}

func latencyStatusHTML(s latencySnapshot) string {
	if !s.Configured {
		return "未配置延迟观测"
	}
	if s.MeasuredAt == "" {
		if s.Error != "" {
			return "暂未取得延迟结果"
		}
		return "等待首轮观测"
	}
	when := s.MeasuredAt
	if t, err := time.Parse(time.RFC3339, s.MeasuredAt); err == nil {
		when = t.In(bjLoc).Format("01-02 15:04")
	}
	label := "自动观测"
	if s.Stale {
		label += " · 上次成功结果"
	}
	if s.Status == "partial" {
		label += " · 部分返回"
	}
	return fmt.Sprintf("%s · %s · %s", label, when, progressText(s))
}

func progressText(s latencySnapshot) string {
	if s.Allocated <= 0 {
		return "暂无测点"
	}
	return fmt.Sprintf("%d/%d 测点", s.Returned, s.Allocated)
}

func latencyJSON(s latencySnapshot) string {
	type pageData struct {
		Configured bool         `json:"configured"`
		Source     string       `json:"source"`
		MonitorID  string       `json:"monitor_id"`
		Target     string       `json:"target"`
		Status     string       `json:"status"`
		Provider   string       `json:"provider"`
		MeasuredAt string       `json:"measured_at"`
		Allocated  int          `json:"allocated"`
		Returned   int          `json:"returned"`
		Measured   int          `json:"measured"`
		Stale      bool         `json:"stale"`
		Rows       []latencyRow `json:"rows"`
	}
	b, _ := json.Marshal(pageData{
		Configured: s.Configured,
		Source:     s.Source,
		MonitorID:  s.MonitorID,
		Target:     s.Target,
		Status:     s.Status,
		Provider:   s.Provider,
		MeasuredAt: s.MeasuredAt,
		Allocated:  s.Allocated,
		Returned:   s.Returned,
		Measured:   s.Measured,
		Stale:      s.Stale,
		Rows:       s.Rows,
	})
	// JSON 位于 script 元素内，防止异常的外部数据提前闭合标签。
	return strings.ReplaceAll(string(b), "<", "\\u003c")
}

func latencySummaryHTML(s latencySnapshot) string {
	if len(s.Rows) == 0 {
		return `<tr><td colspan="4" class="secondary">暂无延迟结果，等待 Worker 完成首轮观测。</td></tr>`
	}
	summaries := latencySummaries(s.Rows)
	if len(summaries) == 0 {
		return `<tr><td colspan="4" class="secondary">本轮尚无有效测点；超时和丢包结果会保留在返回数量中。</td></tr>`
	}
	var b strings.Builder
	for _, item := range summaries {
		fmt.Fprintf(&b, `<tr><td><button class="summary-group" type="button" data-group="%s">%s</button><small>%s</small></td><td>%s</td><td>%s</td><td class="avg">%s</td></tr>`,
			htmlSafe(item.Label),
			htmlSafe(item.Label), htmlSafe(item.Carrier), formatLatency(item.Min), formatLatency(item.Max), formatLatency(item.Average))
	}
	return b.String()
}

func latencyResultRowsHTML(s latencySnapshot) string {
	if len(s.Rows) == 0 {
		return `<tr><td colspan="5" class="secondary">暂无延迟结果，等待 Worker 完成首轮观测。</td></tr>`
	}
	var b strings.Builder
	for _, row := range s.Rows {
		region := row.Province
		if region == "" {
			region = row.Country
		}
		if region == "" {
			region = "地区待定位"
		}
		name := row.City
		if name == "" {
			name = row.NodeName
		}
		if name == "" {
			name = region
		}
		carrier := row.Carrier
		if carrier == "" {
			carrier = normalizeCarrier(row.ISP)
		}
		state := "测试失败"
		stateClass := "unknown"
		value := "—"
		if row.Loss >= 100 || (!row.Measured && row.Status == 0) {
			state = "超时"
			stateClass = "bad"
			value = "超时"
		} else if row.Measured && row.AvgMS > 0 {
			state = "有回显"
			stateClass = ""
			value = formatLatency(row.AvgMS)
		} else if row.Status == 0 {
			state = "未返回"
		}
		loss := "—"
		if row.Loss >= 0 {
			loss = fmt.Sprintf("%.1f%%", row.Loss)
		}
		fmt.Fprintf(&b, `<tr><td>%s<small>%s</small></td><td>%s<small>%s</small></td><td class="%s">%s</td><td>%s</td><td><span class="state %s">%s</span></td></tr>`,
			htmlSafe(name), htmlSafe(region), htmlSafe(carrier), htmlSafe(row.ISP), func() string {
				if state == "超时" {
					return "timeout"
				}
				return ""
			}(), htmlSafe(value), htmlSafe(loss), stateClass, state)
	}
	return b.String()
}

func formatLatency(value float64) string {
	if value <= 0 {
		return "—"
	}
	return fmt.Sprintf("%.1f ms", value)
}

func htmlSafe(value string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&#34;").Replace(value)
}

func latencyMapSVG() string {
	b, err := pageFS.ReadFile("china-map.svg")
	if err != nil {
		return `<div class="latency-empty">地图资源不可用</div>`
	}
	return string(b)
}
