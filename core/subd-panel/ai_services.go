package main

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const aiSnapshotPath = "/var/lib/shyvps-status/ai-services.json"

type aiEndpoint struct {
	Name, URL string
	API       bool
}

var aiEndpoints = []aiEndpoint{
	{"ChatGPT", "https://chatgpt.com/", false},
	{"OpenAI API", "https://api.openai.com/v1/models", true},
	{"Claude", "https://claude.ai/", false},
	{"Anthropic API", "https://api.anthropic.com/v1/models", true},
	{"Google", "https://www.google.com/generate_204", false},
	{"Gemini API", "https://generativelanguage.googleapis.com/v1beta/models", true},
}

type aiResult struct {
	Name   string `json:"name"`
	Code   int    `json:"http_status"`
	State  string `json:"state"`
	Label  string `json:"label"`
	Detail string `json:"detail"`
}
type aiSnapshot struct {
	Updated string     `json:"updated"`
	Results []aiResult `json:"results"`
}

func classifyAI(ep aiEndpoint, code int, raw string) aiResult {
	r := aiResult{Name: ep.Name, Code: code, State: "warn", Label: "已响应"}
	body := strings.ToLower(raw)
	switch {
	case code == 0:
		r.State = "bad"
		r.Label = "连接失败"
		r.Detail = "未取得HTTP响应，可能超时或传输失败"
	case strings.Contains(body, "unsupported_country") || strings.Contains(body, "country, region") || strings.Contains(body, "not available in your country"):
		r.State = "bad"
		r.Label = "地区受限"
		r.Detail = "服务明确返回地区限制"
	case strings.Contains(body, "cf-mitigated: challenge") || strings.Contains(body, "just a moment") || strings.Contains(body, "challenge-platform"):
		r.Label = "人机验证"
		r.Detail = "取得防护挑战，未确认网页可正常使用"
	case code == 401:
		r.Label = "接口可达 · 需密钥"
		r.Detail = "认证未通过；没有进行账户或模型调用验收"
	case ep.API && code == 403 && (strings.Contains(body, "unregistered callers") || strings.Contains(body, "api key") || strings.Contains(body, "api_key")):
		r.Label = "接口可达 · 需密钥"
		r.Detail = "服务返回身份验证要求；未验证账户权限"
	case code >= 200 && code < 300:
		r.State = "ok"
		r.Label = "页面可达"
		if ep.API {
			r.Label = "接口可达"
		}
		r.Detail = "本次HTTP探测通过，未测试登录或对话"
	case code == 403:
		r.Label = "访问受限"
		r.Detail = "HTTP403，无法仅凭状态码判定为地区封锁"
	case code == 429:
		r.Label = "请求限流"
		r.Detail = "服务返回HTTP429"
	case code >= 500:
		r.State = "bad"
		r.Label = "服务错误"
		r.Detail = "上游返回错误，未确认业务可用"
	default:
		r.Detail = "HTTP响应不代表服务已解锁"
	}
	return r
}

func probeAI(ctx context.Context, ep aiEndpoint) aiResult {
	tmp, err := os.MkdirTemp("", "subd-ai-")
	if err != nil {
		return classifyAI(ep, 0, "")
	}
	defer os.RemoveAll(tmp)
	head, body := filepath.Join(tmp, "headers"), filepath.Join(tmp, "body")
	args := []string{"--silent", "--show-error", "--max-time", "12", "--connect-timeout", "5", "--max-filesize", "1048576", "--user-agent", "Mozilla/5.0", "--dump-header", head, "--output", body, "--write-out", "%{http_code}", ep.URL}
	codeRaw, err := exec.CommandContext(ctx, "curl", args...).Output()
	code, _ := strconv.Atoi(strings.TrimSpace(string(codeRaw)))
	if err != nil {
		code = 0
	}
	h, _ := os.ReadFile(head)
	b, _ := os.ReadFile(body)
	if len(b) > 16384 {
		b = b[:16384]
	}
	return classifyAI(ep, code, string(h)+"\n"+string(b))
}

func refreshAIServices() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	results := make([]aiResult, len(aiEndpoints))
	sem := make(chan struct{}, 3)
	var wg sync.WaitGroup
	for i, ep := range aiEndpoints {
		wg.Add(1)
		go func(i int, ep aiEndpoint) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[i] = probeAI(ctx, ep)
		}(i, ep)
	}
	wg.Wait()
	raw, err := json.Marshal(aiSnapshot{Updated: time.Now().UTC().Format(time.RFC3339), Results: results})
	if err != nil {
		return
	}
	if os.MkdirAll(filepath.Dir(aiSnapshotPath), 0755) != nil {
		return
	}
	tmp := aiSnapshotPath + ".tmp"
	if os.WriteFile(tmp, raw, 0600) == nil {
		if os.Rename(tmp, aiSnapshotPath) != nil {
			os.Remove(tmp)
		}
	}
}

func runAIServices() {
	refreshAIServices()
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		refreshAIServices()
	}
}

func aiServicesHTML() string {
	var snap aiSnapshot
	raw, err := os.ReadFile(aiSnapshotPath)
	if err != nil || json.Unmarshal(raw, &snap) != nil || len(snap.Results) == 0 {
		return `<p class="ai-service-note">正在检测 · 首轮约30秒；不阻塞页面</p>`
	}
	var b strings.Builder
	for _, r := range snap.Results {
		cls := r.State
		if cls != "ok" && cls != "bad" && cls != "warn" {
			cls = "neutral"
		}
		status := fmt.Sprintf("HTTP %d", r.Code)
		if r.Code == 0 {
			status = "无 HTTP 响应"
		}
		fmt.Fprintf(&b, `<div class="ai-service-row"><span class="ai-service-name">%s</span><span class="ai-service-state %s">%s</span><span class="ai-service-detail">%s · %s</span></div>`, html.EscapeString(r.Name), cls, html.EscapeString(r.Label), status, html.EscapeString(r.Detail))
	}
	stamp := humanTS(snap.Updated)
	if t, e := time.Parse(time.RFC3339, snap.Updated); e == nil && time.Since(t) > 10*time.Minute {
		stamp += " · 结果已过期"
	}
	fmt.Fprintf(&b, `<p class="ai-service-note">%s · 每5分钟刷新<br>由本机 VPS 直接发起检测；接口响应、账户权限与实际对话分别判断。</p>`, html.EscapeString(stamp))
	return b.String()
}

func lastSpeedSummaryHTML(sp speedRec) string {
	if sp.TS == "" {
		return `<span class="speed-summary-label">上次测速</span><span>暂无记录</span>`
	}
	return fmt.Sprintf(`<span class="speed-summary-label">上次测速</span><time>%s</time><span class="speed-summary-item">国内 ↓<b>%s</b> ↑%s · %s</span><span class="speed-summary-item">国际 ↓<b>%s</b> ↑%s · %s</span>`, html.EscapeString(humanTS(sp.TS)), factVal(sp.CNMbps, sp.CNCode, "Mbps"), factVal(sp.CNUpMbps, sp.CNUpCode, "Mbps"), factVal(sp.CNMs, sp.CNCode, "ms"), factVal(sp.HKMbps, sp.HKCode, "Mbps"), factVal(sp.UpMbps, sp.UpCode, "Mbps"), factVal(sp.HKMs, sp.HKCode, "ms"))
}
