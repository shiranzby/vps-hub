package main

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type nasConnection struct {
	State string `json:"state"`
	Label string `json:"label"`
}

var nasConnectionCache struct {
	sync.Mutex
	at   time.Time
	rows map[string]nasConnection
}

func classifyNASConnection(code int, body string) nasConnection {
	if code == http.StatusOK && strings.TrimSpace(body) == "" {
		return nasConnection{"warn", "入口无内容"}
	}
	if code == 404 && ((strings.Contains(body, "<title>nps error</title>") && strings.Contains(body, "power by")) || strings.Contains(body, `id="nas-tunnel-error"`)) {
		return nasConnection{"bad", "隧道未就绪"}
	}
	if code >= 200 && code < 400 {
		return nasConnection{"ok", "入口已响应"}
	}
	return nasConnection{"warn", "连接待检查"}
}
func invalidateNASConnectionCache() {
	nasConnectionCache.Lock()
	nasConnectionCache.at = time.Time{}
	nasConnectionCache.rows = nil
	nasConnectionCache.Unlock()
}

func nasConnectionTarget(host string) string {
	ep := npsLocalEndpoints()
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(host)), "nps.") {
		return "http://" + ep.WebAddr + "/"
	}
	return "http://" + ep.HTTPProxyAddr + "/"
}

func nasConnections(force ...bool) map[string]nasConnection {
	nasConnectionCache.Lock()
	defer nasConnectionCache.Unlock()
	refresh := len(force) > 0 && force[0]
	if !refresh && nasConnectionCache.rows != nil && time.Since(nasConnectionCache.at) < 10*time.Second {
		return nasConnectionCache.rows
	}
	services, err := loadNasServices()
	if err != nil {
		return map[string]nasConnection{}
	}
	targets := map[string]string{}
	for _, service := range services {
		if !service.On {
			continue
		}
		parsed, err := url.Parse(strings.TrimSpace(service.URL))
		if err != nil {
			continue
		}
		host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
		if host == "" {
			continue
		}
		targets[host] = nasConnectionTarget(host)
	}
	rows := map[string]nasConnection{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	client := &http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for host, target := range targets {
		wg.Add(1)
		go func(host, target string) {
			defer wg.Done()
			req, _ := http.NewRequest(http.MethodGet, target, nil)
			req.Host = host
			req.Header.Set("Accept-Encoding", "identity")
			row := nasConnection{"warn", "连接待检查"}
			resp, err := client.Do(req)
			if err == nil {
				body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
				resp.Body.Close()
				row = classifyNASConnection(resp.StatusCode, string(body))
			} else {
				row = nasConnection{"bad", "检测失败"}
			}
			mu.Lock()
			rows[host] = row
			mu.Unlock()
		}(host, target)
	}
	wg.Wait()
	nasConnectionCache.at = time.Now()
	nasConnectionCache.rows = rows
	return rows
}
