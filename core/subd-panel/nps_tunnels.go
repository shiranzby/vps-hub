package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	npsHostsPath        = "/opt/nps/conf/hosts.json"
	npsClientsPath      = "/opt/nps/conf/clients.json"
	npsConfPath         = "/opt/nps/conf/nps.conf"
	npsNginxSitesDir    = "/etc/nginx/sites-enabled"
	npsNginxFallbackDir = "/etc/nginx/sites-available"
	nasIndexPath        = "/var/lib/nasidx/services.json"
	npsCertsLiveDir     = "/etc/letsencrypt/live"
	npsSecretsDir       = "/root/.secrets"
	cloudflareAPIBase   = "https://api.cloudflare.com/client/v4"
	npsHostSeparator    = "*#*"
	npsHostsBackupBase  = "/opt/nps/conf/hosts.json.bak-vpn-panel-"
)

type npsEndpoints struct {
	WebAddr       string
	WebPort       int
	HTTPProxyAddr string
	HTTPProxyPort int
	BridgePort    int
}

func npsLocalEndpoints() npsEndpoints {
	ep := npsEndpoints{
		WebAddr:       "127.0.0.1:9402",
		WebPort:       9402,
		HTTPProxyAddr: "127.0.0.1:9403",
		HTTPProxyPort: 9403,
		BridgePort:    9502,
	}
	raw, err := os.ReadFile(npsConfPath)
	if err != nil {
		return ep
	}
	vals := map[string]string{}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if eq := strings.IndexByte(line, '='); eq > 0 {
			vals[strings.ToLower(strings.TrimSpace(line[:eq]))] = strings.TrimSpace(line[eq+1:])
		}
	}
	normIP := func(ip string) string {
		ip = strings.TrimSpace(ip)
		if ip == "" || ip == "0.0.0.0" || ip == "::" {
			return "127.0.0.1"
		}
		return ip
	}
	if p, err := strconv.Atoi(vals["web_port"]); err == nil && p > 0 && p <= 65535 {
		ep.WebPort = p
		ep.WebAddr = net.JoinHostPort(normIP(vals["web_ip"]), strconv.Itoa(p))
	}
	if p, err := strconv.Atoi(vals["http_proxy_port"]); err == nil && p > 0 && p <= 65535 {
		ep.HTTPProxyPort = p
		ep.HTTPProxyAddr = net.JoinHostPort(normIP(vals["http_proxy_ip"]), strconv.Itoa(p))
	}
	if p, err := strconv.Atoi(vals["bridge_port"]); err == nil && p > 0 && p <= 65535 {
		ep.BridgePort = p
	}
	return ep
}

func discoverNPSClientLocalIP() string {
	raw, err := os.ReadFile(npsClientsPath)
	if err != nil {
		return ""
	}
	for _, chunk := range strings.Split(string(raw), npsHostSeparator) {
		chunk = strings.TrimSpace(chunk)
		if chunk == "" {
			continue
		}
		var doc map[string]any
		if json.Unmarshal([]byte(chunk), &doc) == nil {
			if addr := strings.TrimSpace(npsString(doc["LocalAddr"])); addr != "" {
				return addr
			}
		}
	}
	return ""
}

type npsTunnelView struct {
	ID       int    `json:"id"`
	Host     string `json:"host"`
	Remark   string `json:"remark"`
	Scheme   string `json:"scheme"`
	Location string `json:"location"`
	Target   string `json:"target"`
	Enabled  bool   `json:"enabled"`
	Online   bool   `json:"online"`
}

type npsTunnelPayload struct {
	Tunnels []npsTunnelView `json:"tunnels"`
}

var npsHostNamePattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

func loadNPSHostDocs() ([]map[string]any, error) {
	body, err := os.ReadFile(npsHostsPath)
	if err != nil {
		return nil, err
	}
	var docs []map[string]any
	for _, chunk := range strings.Split(string(body), npsHostSeparator) {
		chunk = strings.TrimSpace(chunk)
		if chunk == "" {
			continue
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(chunk), &doc); err != nil {
			return nil, fmt.Errorf("decode NPS host record: %w", err)
		}
		docs = append(docs, doc)
	}
	return docs, nil
}

func npsNumber(v any) int {
	switch value := v.(type) {
	case float64:
		return int(value)
	case int:
		return value
	case json.Number:
		n, _ := value.Int64()
		return int(n)
	default:
		return 0
	}
}

func npsString(v any) string {
	if value, ok := v.(string); ok {
		return value
	}
	return ""
}

func npsBool(v any) bool {
	value, ok := v.(bool)
	return ok && value
}

func npsTarget(doc map[string]any) string {
	target, _ := doc["Target"].(map[string]any)
	return npsString(target["TargetStr"])
}

func npsTunnelViews(docs []map[string]any) []npsTunnelView {
	out := make([]npsTunnelView, 0, len(docs))
	for _, doc := range docs {
		client, _ := doc["Client"].(map[string]any)
		out = append(out, npsTunnelView{
			ID:       npsNumber(doc["Id"]),
			Host:     npsString(doc["Host"]),
			Remark:   npsString(doc["Remark"]),
			Scheme:   npsString(doc["Scheme"]),
			Location: npsString(doc["Location"]),
			Target:   npsTarget(doc),
			Enabled:  !npsBool(doc["IsClose"]),
			Online:   npsBool(client["IsConnect"]),
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func probeNPSTunnel(host string) bool {
	client := &http.Client{
		Timeout: 2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequest(http.MethodGet, "http://"+npsLocalEndpoints().HTTPProxyAddr+"/", nil)
	if err != nil {
		return false
	}
	req.Host = host
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	resp.Body.Close()
	return classifyNASConnection(resp.StatusCode, string(body)).State == "ok"
}

func npsTunnelViewsWithProbe(docs []map[string]any) []npsTunnelView {
	views := npsTunnelViews(docs)
	var wg sync.WaitGroup
	for i := range views {
		if !views[i].Enabled {
			views[i].Online = false
			continue
		}
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			views[index].Online = probeNPSTunnel(views[index].Host)
		}(i)
	}
	wg.Wait()
	return views
}

func writeNPSHostDocs(docs []map[string]any) error {
	body := make([]string, 0, len(docs))
	for _, doc := range docs {
		encoded, err := json.Marshal(doc)
		if err != nil {
			return err
		}
		body = append(body, string(encoded))
	}
	tmp := npsHostsPath + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(body, "\n"+npsHostSeparator)+"\n"), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, npsHostsPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func cloneNPSDoc(in map[string]any) map[string]any {
	body, _ := json.Marshal(in)
	var out map[string]any
	_ = json.Unmarshal(body, &out)
	return out
}

func validateNPSTunnel(t npsTunnelView) error {
	t.Host = strings.TrimSpace(strings.TrimSuffix(t.Host, "."))
	if !npsHostNamePattern.MatchString(t.Host) || strings.Contains(t.Host, "..") {
		return fmt.Errorf("域名无效：%s", t.Host)
	}
	if t.Scheme != "http" && t.Scheme != "https" {
		return fmt.Errorf("协议必须是 http 或 https：%s", t.Host)
	}
	t.Target = strings.TrimSpace(t.Target)
	host, port, err := net.SplitHostPort(t.Target)
	if err != nil || host == "" {
		return fmt.Errorf("目标必须是 host:port：%s", t.Target)
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return fmt.Errorf("目标端口无效：%s", t.Target)
	}
	return nil
}

func npsCommand(args ...string) error {
	return npsCommandTimeout(30*time.Second, args...)
}

func npsCommandTimeout(timeout time.Duration, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	command := exec.CommandContext(ctx, args[0], args[1:]...)
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(output)))
	}
	return nil
}

// ---------- Dynamic Nginx Discovery (Zero Hardcoding) ----------

func nginxServerBlocks(text string) []string {
	var blocks []string
	i := 0
	for i < len(text) {
		idx := strings.Index(text[i:], "server")
		if idx < 0 {
			break
		}
		pos := i + idx
		// Ensure "server" is a standalone keyword followed by whitespace and '{'.
		if pos > 0 {
			prev := text[pos-1]
			if (prev >= 'a' && prev <= 'z') || (prev >= 'A' && prev <= 'Z') || (prev >= '0' && prev <= '9') || prev == '_' || prev == '-' {
				i = pos + len("server")
				continue
			}
		}
		j := pos + len("server")
		for j < len(text) && (text[j] == ' ' || text[j] == '\t' || text[j] == '\r' || text[j] == '\n') {
			j++
		}
		if j >= len(text) || text[j] != '{' {
			i = pos + len("server")
			continue
		}
		depth := 0
		end := j
		for end < len(text) {
			switch text[end] {
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					blocks = append(blocks, text[pos:end+1])
					i = end + 1
					goto nextBlock
				}
			}
			end++
		}
		break
	nextBlock:
	}
	return blocks
}

func parseNginxServerNames(block string) []string {
	var names []string
	scanner := bufio.NewScanner(strings.NewReader(block))
	for scanner.Scan() {
		line := scanner.Text()
		if hash := strings.IndexByte(line, '#'); hash >= 0 {
			line = line[:hash]
		}
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "server_name ") && !strings.HasPrefix(line, "server_name\t") {
			continue
		}
		rest := strings.TrimSpace(line[len("server_name"):])
		if semi := strings.IndexByte(rest, ';'); semi >= 0 {
			rest = rest[:semi]
		}
		for _, tok := range strings.Fields(rest) {
			tok = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(tok), "."))
			if tok != "" && tok != "_" {
				names = append(names, tok)
			}
		}
	}
	return names
}

func parseNginxProxyDomains(text, proxyMarker string) []string {
	seen := map[string]bool{}
	var out []string
	for _, block := range nginxServerBlocks(text) {
		if !strings.Contains(block, proxyMarker) {
			continue
		}
		for _, name := range parseNginxServerNames(block) {
			if !seen[name] {
				seen[name] = true
				out = append(out, name)
			}
		}
	}
	sort.Strings(out)
	return out
}

func readAllNginxSiteConfigs() string {
	var buf strings.Builder
	readDir := func(dir string, skipBackups bool) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := entry.Name()
			if skipBackups && (name == "default" || strings.Contains(name, ".bak")) {
				continue
			}
			raw, rerr := os.ReadFile(filepath.Join(dir, name))
			if rerr == nil {
				buf.Write(raw)
				buf.WriteByte('\n')
			}
		}
	}
	if npsNginxSitesDir != "" {
		readDir(npsNginxSitesDir, true)
	}
	if buf.Len() == 0 && npsNginxFallbackDir != "" {
		readDir(npsNginxFallbackDir, true)
	}
	return buf.String()
}

func discoverNginxProxyDomains(proxyMarker string) []string {
	return parseNginxProxyDomains(readAllNginxSiteConfigs(), proxyMarker)
}

func nginxPatternsCover(patterns []string, host string) bool {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	for _, p := range patterns {
		p = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(p), "."))
		if p == "" {
			continue
		}
		if p == host {
			return true
		}
		if strings.HasPrefix(p, "*.") {
			base := strings.TrimPrefix(p, "*.")
			if strings.HasSuffix(host, "."+base) && len(host) > len(base)+1 {
				return true
			}
		}
	}
	return false
}

func publicHTTPSPort() int {
	if cfg.HTTPSPort > 0 && cfg.HTTPSPort <= 65535 {
		return cfg.HTTPSPort
	}
	return 443
}

func publicHTTPSHostPort(host string) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return ""
	}
	p := publicHTTPSPort()
	if p != 443 {
		return fmt.Sprintf("%s:%d", host, p)
	}
	return host
}

func publicHTTPSURL(host string) string {
	hp := publicHTTPSHostPort(host)
	if hp == "" {
		return ""
	}
	return "https://" + hp
}

func npsPanelHost() string {
	hosts := discoverNginxProxyDomains("proxy_pass http://" + npsLocalEndpoints().WebAddr)
	for _, h := range hosts {
		if !strings.HasPrefix(h, "*.") {
			return h
		}
	}
	sub := strings.TrimSpace(cfg.SubscribeHost)
	if sub != "" {
		return "nps." + sub
	}
	return "localhost"
}

func npsManagementHosts() []string {
	hosts := discoverNginxProxyDomains("proxy_pass http://" + npsLocalEndpoints().WebAddr)
	if len(hosts) > 0 {
		return hosts
	}
	if sub := strings.TrimSpace(cfg.SubscribeHost); sub != "" {
		return []string{"nps." + sub}
	}
	return nil
}

func npsAllowedDomainSummary() string {
	patterns := discoverNginxProxyDomains("proxy_pass http://" + npsLocalEndpoints().HTTPProxyAddr)
	if len(patterns) == 0 {
		return "当前服务器已配置的任意域名"
	}
	// Prefer displaying wildcard roots cleanly when both root and *.root exist.
	wildcards := map[string]bool{}
	for _, p := range patterns {
		if strings.HasPrefix(p, "*.") {
			wildcards[strings.TrimPrefix(p, "*.")] = true
		}
	}
	var display []string
	seen := map[string]bool{}
	for _, p := range patterns {
		if !strings.HasPrefix(p, "*.") && wildcards[p] {
			continue
		}
		if !seen[p] {
			seen[p] = true
			display = append(display, p)
		}
	}
	sort.Strings(display)
	return strings.Join(display, "、")
}

// ---------- Dynamic Cloudflare Credential & Zone Discovery ----------

type cloudflareAccount struct {
	Name    string
	Token   string
	Email   string
	APIKey  string
	IniPath string
}

type cloudflareZoneEntry struct {
	Name    string
	ID      string
	Account cloudflareAccount
}

type cloudflareAPIError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type cloudflareDNSRecord struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	Proxied bool   `json:"proxied"`
}

func parseCloudflareIni(path string) (cloudflareAccount, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return cloudflareAccount{}, false
	}
	acc := cloudflareAccount{Name: filepath.Base(path), IniPath: path}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(line[:eq]))
		v := strings.Trim(strings.TrimSpace(line[eq+1:]), `"'`)
		switch k {
		case "dns_cloudflare_api_token":
			acc.Token = v
		case "dns_cloudflare_email":
			acc.Email = v
		case "dns_cloudflare_api_key":
			acc.APIKey = v
		}
	}
	if acc.Token == "" && (acc.Email == "" || acc.APIKey == "") {
		return cloudflareAccount{}, false
	}
	return acc, true
}

func discoverCloudflareAccounts() []cloudflareAccount {
	var accounts []cloudflareAccount
	seen := map[string]bool{}
	add := func(acc cloudflareAccount) {
		sig := acc.Token + "|" + acc.Email + "|" + acc.APIKey
		if sig == "||" || seen[sig] {
			return
		}
		seen[sig] = true
		accounts = append(accounts, acc)
	}

	// 1. Discover certbot-dns-cloudflare ini files in npsSecretsDir (e.g. /root/.secrets/cloudflare*.ini).
	if npsSecretsDir != "" {
		if matches, err := filepath.Glob(filepath.Join(npsSecretsDir, "cloudflare*.ini")); err == nil {
			sort.Strings(matches)
			for _, p := range matches {
				if acc, ok := parseCloudflareIni(p); ok {
					add(acc)
				}
			}
		}
	}

	// 2. Discover any *_CF_API_TOKEN or *_CF_API_KEY + *_CF_API_EMAIL pairs from environment.
	prefixes := map[string]bool{}
	for _, kv := range os.Environ() {
		eq := strings.IndexByte(kv, '=')
		if eq <= 0 {
			continue
		}
		k := kv[:eq]
		for _, suffix := range []string{"API_TOKEN", "API_KEY", "API_EMAIL"} {
			if strings.HasSuffix(k, "_CF_"+suffix) {
				prefixes[strings.TrimSuffix(k, suffix)] = true
			}
		}
	}
	sortedPrefixes := make([]string, 0, len(prefixes))
	for p := range prefixes {
		sortedPrefixes = append(sortedPrefixes, p)
	}
	sort.Strings(sortedPrefixes)
	for _, prefix := range sortedPrefixes {
		token := strings.TrimSpace(os.Getenv(prefix + "API_TOKEN"))
		key := strings.TrimSpace(os.Getenv(prefix + "API_KEY"))
		email := strings.TrimSpace(os.Getenv(prefix + "API_EMAIL"))
		authMode := strings.ToLower(strings.TrimSpace(os.Getenv(prefix + "AUTH_MODE")))
		if token != "" && (authMode == "" || authMode == "token" || authMode == "bearer") {
			add(cloudflareAccount{Name: prefix, Token: token})
		} else if email != "" && key != "" {
			add(cloudflareAccount{Name: prefix, Email: email, APIKey: key})
		} else if key != "" && (authMode == "bearer" || authMode == "token") {
			add(cloudflareAccount{Name: prefix, Token: key})
		}
	}

	return accounts
}

func cloudflareAccountRequest(acc cloudflareAccount, method, path string, payload any) (json.RawMessage, error) {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(encoded)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, cloudflareAPIBase+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if acc.Token != "" {
		req.Header.Set("Authorization", "Bearer "+acc.Token)
	} else if acc.Email != "" && acc.APIKey != "" {
		req.Header.Set("X-Auth-Email", acc.Email)
		req.Header.Set("X-Auth-Key", acc.APIKey)
	} else {
		return nil, fmt.Errorf("Cloudflare 凭据不完整：%s", acc.Name)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Cloudflare API 请求失败：%w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	var envelope struct {
		Success bool                 `json:"success"`
		Errors  []cloudflareAPIError `json:"errors"`
		Result  json.RawMessage      `json:"result"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, fmt.Errorf("Cloudflare API 响应格式错误（HTTP %d）", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !envelope.Success {
		if len(envelope.Errors) > 0 {
			return nil, fmt.Errorf("Cloudflare API：%s", envelope.Errors[0].Message)
		}
		return nil, fmt.Errorf("Cloudflare API HTTP %d", resp.StatusCode)
	}
	return envelope.Result, nil
}

func discoverCloudflareZones(accounts []cloudflareAccount) ([]cloudflareZoneEntry, error) {
	var zones []cloudflareZoneEntry
	seen := map[string]bool{}
	var lastErr error
	for _, acc := range accounts {
		for page := 1; page <= 10; page++ {
			result, err := cloudflareAccountRequest(acc, http.MethodGet,
				fmt.Sprintf("/zones?status=active&per_page=50&page=%d", page), nil)
			if err != nil {
				lastErr = err
				break
			}
			var batch []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			}
			if err := json.Unmarshal(result, &batch); err != nil {
				lastErr = fmt.Errorf("Cloudflare zone 响应格式错误")
				break
			}
			for _, z := range batch {
				name := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(z.Name), "."))
				if name == "" || z.ID == "" || seen[name] {
					continue
				}
				seen[name] = true
				zones = append(zones, cloudflareZoneEntry{Name: name, ID: z.ID, Account: acc})
			}
			if len(batch) < 50 {
				break
			}
		}
	}
	if len(zones) == 0 && lastErr != nil {
		return nil, lastErr
	}
	sort.Slice(zones, func(i, j int) bool { return len(zones[i].Name) > len(zones[j].Name) })
	return zones, nil
}

func matchCloudflareZone(zones []cloudflareZoneEntry, host string) (cloudflareZoneEntry, bool) {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	var best cloudflareZoneEntry
	found := false
	for _, z := range zones {
		if host == z.Name || strings.HasSuffix(host, "."+z.Name) {
			if !found || len(z.Name) > len(best.Name) {
				best = z
				found = true
			}
		}
	}
	return best, found
}

func npsPublicAddresses() (string, string, error) {
	ipv4 := ""
	if len(cfg.Nodes) > 0 {
		ipv4 = strings.TrimSpace(cfg.Nodes[0].Host)
	}
	if ipv4 == "" {
		ipv4 = strings.TrimSpace(cfg.PublicIPv4)
	}
	if ipv4 == "" {
		return "", "", fmt.Errorf("未配置公网 IPv4（Nodes[0].Host / public_ipv4）")
	}
	if net.ParseIP(ipv4) == nil || strings.Contains(ipv4, ":") {
		return "", "", fmt.Errorf("公网 IPv4 无效：%s", ipv4)
	}
	ipv6 := strings.Trim(strings.TrimSpace(cfg.PublicIPv6), "[]")
	if ipv6 != "" && (net.ParseIP(ipv6) == nil || !strings.Contains(ipv6, ":")) {
		return "", "", fmt.Errorf("公网 IPv6 无效：%s", ipv6)
	}
	return ipv4, ipv6, nil
}

func wildcardParentHost(host string) string {
	dot := strings.IndexByte(host, '.')
	if dot <= 0 || dot >= len(host)-1 {
		return ""
	}
	return "*." + host[dot+1:]
}

func ensureCloudflareRecord(zone cloudflareZoneEntry, host, recordType, content string) error {
	result, err := cloudflareAccountRequest(zone.Account, http.MethodGet,
		"/zones/"+url.PathEscape(zone.ID)+"/dns_records?type="+url.QueryEscape(recordType)+
			"&name="+url.QueryEscape(host)+"&per_page=100", nil)
	if err != nil {
		return err
	}
	var records []cloudflareDNSRecord
	if err := json.Unmarshal(result, &records); err != nil {
		return fmt.Errorf("Cloudflare DNS 响应格式错误：%s", host)
	}
	payload := map[string]any{
		"type":    recordType,
		"name":    host,
		"content": content,
		"ttl":     1,
		"proxied": false,
	}
	if len(records) > 0 {
		record := records[0]
		if record.Content == content && !record.Proxied {
			return nil
		}
		_, err = cloudflareAccountRequest(zone.Account, http.MethodPut,
			"/zones/"+url.PathEscape(zone.ID)+"/dns_records/"+url.PathEscape(record.ID), payload)
		return err
	}
	// If no exact record exists, check whether a direct wildcard record (*.parent) already covers this host.
	if wc := wildcardParentHost(host); wc != "" {
		wcResult, werr := cloudflareAccountRequest(zone.Account, http.MethodGet,
			"/zones/"+url.PathEscape(zone.ID)+"/dns_records?type="+url.QueryEscape(recordType)+
				"&name="+url.QueryEscape(wc)+"&per_page=10", nil)
		if werr == nil {
			var wcRecords []cloudflareDNSRecord
			if json.Unmarshal(wcResult, &wcRecords) == nil {
				for _, r := range wcRecords {
					if r.Content == content && !r.Proxied {
						return nil
					}
				}
			}
		}
	}
	_, err = cloudflareAccountRequest(zone.Account, http.MethodPost,
		"/zones/"+url.PathEscape(zone.ID)+"/dns_records", payload)
	return err
}

func syncNPSCloudflareDNS(hosts []string) ([]cloudflareZoneEntry, error) {
	ipv4, ipv6, err := npsPublicAddresses()
	if err != nil {
		return nil, err
	}
	accounts := discoverCloudflareAccounts()
	var zones []cloudflareZoneEntry
	if len(accounts) > 0 {
		zones, err = discoverCloudflareZones(accounts)
		if err != nil {
			return nil, fmt.Errorf("读取 Cloudflare 域名列表失败：%w", err)
		}
	}
	nginxPatterns := discoverNginxProxyDomains("proxy_pass http://" + npsLocalEndpoints().HTTPProxyAddr)
	seen := map[string]bool{}
	for _, host := range hosts {
		host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
		if host == "" || seen[host] {
			continue
		}
		seen[host] = true
		zone, ok := matchCloudflareZone(zones, host)
		if !ok {
			if nginxPatternsCover(nginxPatterns, host) {
				// Domain is already routed in Nginx (e.g., DNS managed outside Cloudflare); skip CF DNS mutation.
				continue
			}
			return nil, fmt.Errorf("未在已配置的 Cloudflare 账号或 Nginx 规则中找到域名归属：%s（当前 Nginx 已配置：%s）",
				host, npsAllowedDomainSummary())
		}
		if err := ensureCloudflareRecord(zone, host, "A", ipv4); err != nil {
			return nil, fmt.Errorf("同步 Cloudflare A 记录失败（%s）：%w", host, err)
		}
		if ipv6 != "" {
			if err := ensureCloudflareRecord(zone, host, "AAAA", ipv6); err != nil {
				return nil, fmt.Errorf("同步 Cloudflare AAAA 记录失败（%s）：%w", host, err)
			}
		}
	}
	return zones, nil
}

func removeNPSCloudflareDNS(zones []cloudflareZoneEntry, hosts []string) error {
	if len(hosts) == 0 || len(zones) == 0 {
		return nil
	}
	ipv4, ipv6, err := npsPublicAddresses()
	if err != nil {
		return err
	}
	for _, host := range hosts {
		host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
		zone, ok := matchCloudflareZone(zones, host)
		if !ok {
			continue
		}
		result, err := cloudflareAccountRequest(zone.Account, http.MethodGet,
			"/zones/"+url.PathEscape(zone.ID)+"/dns_records?name="+url.QueryEscape(host), nil)
		if err != nil {
			return err
		}
		var records []cloudflareDNSRecord
		if err := json.Unmarshal(result, &records); err != nil {
			return err
		}
		for _, record := range records {
			// Only retire exact address records pointing to this VPS, never wildcard or unrelated records.
			if strings.HasPrefix(record.Name, "*.") {
				continue
			}
			owned := !record.Proxied && ((record.Type == "A" && record.Content == ipv4) ||
				(record.Type == "AAAA" && record.Content == ipv6))
			if owned {
				if _, err := cloudflareAccountRequest(zone.Account, http.MethodDelete,
					"/zones/"+url.PathEscape(zone.ID)+"/dns_records/"+url.PathEscape(record.ID), nil); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// ---------- Dynamic Certificate Discovery Across All Live Certs ----------

func parseCertificateSANs(text string) map[string]bool {
	names := map[string]bool{}
	for _, item := range strings.Split(strings.ReplaceAll(text, "\n", " "), ",") {
		item = strings.TrimSpace(item)
		if at := strings.Index(item, "DNS:"); at >= 0 {
			name := strings.ToLower(strings.TrimSpace(item[at+len("DNS:"):]))
			if name != "" {
				names[name] = true
			}
		}
	}
	return names
}

func allCertificateSANs() (map[string]bool, error) {
	all := map[string]bool{}
	entries, err := os.ReadDir(npsCertsLiveDir)
	if err != nil {
		if os.IsNotExist(err) {
			return all, nil
		}
		return nil, fmt.Errorf("读取证书目录失败：%w", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		certFile := filepath.Join(npsCertsLiveDir, entry.Name(), "fullchain.pem")
		if _, serr := os.Stat(certFile); serr != nil {
			continue
		}
		out, cerr := exec.Command("openssl", "x509", "-in", certFile, "-noout", "-ext", "subjectAltName").CombinedOutput()
		if cerr != nil {
			continue
		}
		for name := range parseCertificateSANs(string(out)) {
			all[name] = true
		}
	}
	return all, nil
}

func certificateCovers(sans map[string]bool, host string) bool {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if sans[host] {
		return true
	}
	for name := range sans {
		if !strings.HasPrefix(name, "*.") {
			continue
		}
		base := strings.TrimPrefix(name, "*.")
		if strings.HasSuffix(host, "."+base) &&
			strings.Count(host, ".") == strings.Count(base, ".")+1 {
			return true
		}
	}
	return false
}

func ensureNPSCertificate(zones []cloudflareZoneEntry, hosts []string) error {
	sans, err := allCertificateSANs()
	if err != nil {
		return err
	}
	var missing []string
	for _, host := range hosts {
		host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
		if host != "" && !certificateCovers(sans, host) {
			missing = append(missing, host)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	// Group uncovered hosts by Cloudflare zone so we can issue a wildcard cert dynamically if an ini credential exists.
	zoneNeed := map[string]cloudflareZoneEntry{}
	var unresolvable []string
	for _, host := range missing {
		z, ok := matchCloudflareZone(zones, host)
		if !ok || z.Account.IniPath == "" {
			unresolvable = append(unresolvable, host)
			continue
		}
		zoneNeed[z.Name] = z
	}
	if len(unresolvable) > 0 {
		return fmt.Errorf("以下域名缺少匹配的 HTTPS 证书，且未找到对应的 Cloudflare 凭据文件：%s", strings.Join(unresolvable, ", "))
	}
	for _, z := range zoneNeed {
		certName := strings.Split(z.Name, ".")[0] + "-hz"
		args := []string{
			"certbot", "certonly", "--dns-cloudflare",
			"--dns-cloudflare-credentials", z.Account.IniPath,
			"--cert-name", certName,
			"--non-interactive", "--agree-tos",
			"--reuse-key", "--key-type", "ecdsa",
			"-d", z.Name, "-d", "*." + z.Name,
		}
		if err := npsCommandTimeout(8*time.Minute, args...); err != nil {
			return fmt.Errorf("自动签发 %s HTTPS 证书失败：%w", z.Name, err)
		}
	}
	return npsCommand("systemctl", "reload", "nginx")
}

// ---------- Non-Destructive Dynamic Nginx Verification ----------

func syncNPSNginx(hosts []string) error {
	httpAddr := npsLocalEndpoints().HTTPProxyAddr
	patterns := discoverNginxProxyDomains("proxy_pass http://" + httpAddr)
	if len(patterns) == 0 {
		return fmt.Errorf("未在 Nginx 中找到转发至 %s 的站点配置", httpAddr)
	}
	var uncovered []string
	for _, host := range hosts {
		host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
		if host != "" && !nginxPatternsCover(patterns, host) {
			uncovered = append(uncovered, host)
		}
	}
	if len(uncovered) > 0 {
		return fmt.Errorf("以下域名尚未在 Nginx (%s) 分流规则中配置：%s（当前已配置：%s）",
			httpAddr, strings.Join(uncovered, ", "), npsAllowedDomainSummary())
	}
	return nil
}

// ---------- NAS Service Index Reconciliation ----------

func nasTunnelServiceKey(tunnel npsTunnelView) string {
	return strings.ToLower(tunnel.Scheme) + "|" + strings.TrimSpace(tunnel.Target) + "|" + tunnel.Location
}

func reconcileNASServices(services []nasService, tunnels, previous []npsTunnelView) []nasService {
	byHost := map[string]npsTunnelView{}
	byID := map[int]npsTunnelView{}
	previousByHost := map[string]int{}
	for _, tunnel := range previous {
		previousByHost[strings.ToLower(tunnel.Host)] = tunnel.ID
	}
	for _, tunnel := range tunnels {
		byHost[strings.ToLower(tunnel.Host)] = tunnel
		byID[tunnel.ID] = tunnel
	}
	matched := map[string]bool{}
	matchedServices := map[string]bool{}
	updatedServices := make([]nasService, 0, len(services)+len(tunnels))
	for _, service := range services {
		host := ""
		if parsed, err := url.Parse(strings.TrimSpace(service.URL)); err == nil {
			host = strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
		}
		tunnel, ok := byHost[host]
		if !ok {
			if id, existed := previousByHost[host]; existed {
				tunnel, ok = byID[id]
			}
		}
		if ok {
			tunnelHost := strings.ToLower(tunnel.Host)
			if matched[tunnelHost] && service.ManagedBy == "nps" {
				continue
			}
			service.URL = publicHTTPSURL(tunnel.Host)
			service.On = tunnel.Enabled
			if strings.TrimSpace(service.Name) == "" {
				service.Name = tunnel.Remark
			}
			if strings.TrimSpace(service.Desc) == "" {
				service.Desc = "NPS 隧道 → " + tunnel.Target
			}
			service.ManagedBy = "nps"
			matched[tunnelHost] = true
			matchedServices[nasTunnelServiceKey(tunnel)] = true
			updatedServices = append(updatedServices, service)
		} else if service.ManagedBy != "nps" {
			updatedServices = append(updatedServices, service)
		}
	}
	for _, tunnel := range tunnels {
		key := nasTunnelServiceKey(tunnel)
		if matchedServices[key] {
			continue
		}
		updatedServices = append(updatedServices, nasService{
			Name: tunnel.Remark, URL: publicHTTPSURL(tunnel.Host),
			Desc: "NPS 隧道 → " + tunnel.Target, On: tunnel.Enabled, ManagedBy: "nps",
		})
		matchedServices[key] = true
	}
	return updatedServices
}

func syncNASIndexHosts(tunnels, previous []npsTunnelView) error {
	body, err := os.ReadFile(nasIndexPath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	existingServices, err := decodeNasServicesJSON(body)
	if err != nil {
		return err
	}
	updatedServices := reconcileNASServices(existingServices, tunnels, previous)
	before, _ := json.Marshal(existingServices)
	after, _ := json.Marshal(updatedServices)
	trimmed := bytes.TrimSpace(body)
	if bytes.Equal(before, after) && (len(trimmed) == 0 || trimmed[0] == '{') {
		return nil
	}
	if len(body) > 0 {
		backup := fmt.Sprintf("%s.bak-vpn-panel-%d", nasIndexPath, time.Now().UnixNano())
		if err := os.WriteFile(backup, body, 0o600); err != nil {
			return err
		}
	}
	updated, err := json.MarshalIndent(struct {
		Services []nasService `json:"services"`
	}{Services: updatedServices}, "", "  ")
	if err != nil {
		return err
	}
	tmp := nasIndexPath + ".tmp"
	if err := os.WriteFile(tmp, append(updated, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, nasIndexPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	invalidateNASConnectionCache()
	return nil
}

// ---------- Zero-Downtime Live NPS Web API Sync ----------

type npsWebConfig struct {
	BaseURL  string
	Username string
	Password string
}

func loadNPSWebConfig() (npsWebConfig, error) {
	raw, err := os.ReadFile(npsConfPath)
	if err != nil {
		return npsWebConfig{}, err
	}
	vals := map[string]string{}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		vals[strings.ToLower(strings.TrimSpace(line[:eq]))] = strings.TrimSpace(line[eq+1:])
	}
	ip := vals["web_ip"]
	if ip == "" || ip == "0.0.0.0" || ip == "::" {
		ip = "127.0.0.1"
	}
	port := vals["web_port"]
	if port == "" {
		return npsWebConfig{}, fmt.Errorf("nps.conf missing web_port")
	}
	baseURL := "http://" + net.JoinHostPort(ip, port)
	if base := strings.TrimRight(vals["web_base_url"], "/"); base != "" {
		baseURL += base
	}
	return npsWebConfig{
		BaseURL:  baseURL,
		Username: vals["web_username"],
		Password: vals["web_password"],
	}, nil
}

func npsWebPost(client *http.Client, endpoint string, form url.Values) (map[string]any, error) {
	req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("NPS API HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var res map[string]any
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("NPS API invalid JSON: %w", err)
	}
	return res, nil
}

func syncNPSHostsLive(tunnels []npsTunnelView, existingDocs []map[string]any) ([]npsTunnelView, error) {
	wcfg, err := loadNPSWebConfig()
	if err != nil {
		return nil, err
	}
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Timeout: 10 * time.Second, Jar: jar}
	loginRes, err := npsWebPost(client, wcfg.BaseURL+"/login/verify", url.Values{
		"username": {wcfg.Username},
		"password": {wcfg.Password},
	})
	if err != nil {
		return nil, err
	}
	if npsNumber(loginRes["status"]) != 1 {
		return nil, fmt.Errorf("NPS API login failed: %v", loginRes["msg"])
	}

	defaultClientID := 0
	existingByID := map[int]map[string]any{}
	for _, doc := range existingDocs {
		id := npsNumber(doc["Id"])
		existingByID[id] = doc
		if defaultClientID == 0 {
			if c, ok := doc["Client"].(map[string]any); ok {
				defaultClientID = npsNumber(c["Id"])
			}
		}
	}
	if defaultClientID == 0 {
		return nil, fmt.Errorf("未找到可用 NPS 客户端 ID")
	}

	desiredIDs := map[int]bool{}
	for _, t := range tunnels {
		if t.ID > 0 {
			desiredIDs[t.ID] = true
		}
	}

	// 1. Delete removed hosts first so renamed/reassigned hosts never collide.
	for id := range existingByID {
		if !desiredIDs[id] {
			res, err := npsWebPost(client, wcfg.BaseURL+"/index/delhost", url.Values{
				"id": {strconv.Itoa(id)},
			})
			if err != nil || npsNumber(res["status"]) != 1 {
				return nil, fmt.Errorf("删除旧隧道 %d 失败：%v %v", id, err, res["msg"])
			}
		}
	}

	// 2. Edit modified hosts or add new hosts without restarting NPS.
	for _, t := range tunnels {
		oldDoc, existed := existingByID[t.ID]
		if !existed {
			res, err := npsWebPost(client, wcfg.BaseURL+"/index/addhost", url.Values{
				"client_id":  {strconv.Itoa(defaultClientID)},
				"remark":     {t.Remark},
				"host":       {t.Host},
				"scheme":     {t.Scheme},
				"location":   {t.Location},
				"target":     {t.Target},
				"header":     {""},
				"hostchange": {""},
			})
			if err != nil || npsNumber(res["status"]) != 1 {
				return nil, fmt.Errorf("新增隧道 %s 失败：%v %v", t.Host, err, res["msg"])
			}
			continue
		}
		clientID := defaultClientID
		if c, ok := oldDoc["Client"].(map[string]any); ok && npsNumber(c["Id"]) > 0 {
			clientID = npsNumber(c["Id"])
		}
		changed := npsString(oldDoc["Host"]) != t.Host ||
			npsString(oldDoc["Remark"]) != t.Remark ||
			npsString(oldDoc["Scheme"]) != t.Scheme ||
			npsString(oldDoc["Location"]) != t.Location ||
			npsTarget(oldDoc) != t.Target
		if changed {
			res, err := npsWebPost(client, wcfg.BaseURL+"/index/edithost", url.Values{
				"id":         {strconv.Itoa(t.ID)},
				"client_id":  {strconv.Itoa(clientID)},
				"remark":     {t.Remark},
				"host":       {t.Host},
				"scheme":     {t.Scheme},
				"location":   {t.Location},
				"target":     {t.Target},
				"header":     {npsString(oldDoc["HeaderChange"])},
				"hostchange": {npsString(oldDoc["HostChange"])},
			})
			if err != nil || npsNumber(res["status"]) != 1 {
				return nil, fmt.Errorf("更新隧道 %s 失败：%v %v", t.Host, err, res["msg"])
			}
		}
		wasEnabled := !npsBool(oldDoc["IsClose"])
		if wasEnabled != t.Enabled {
			ep := "/index/hoststart"
			if !t.Enabled {
				ep = "/index/hoststop"
			}
			res, err := npsWebPost(client, wcfg.BaseURL+ep, url.Values{
				"id": {strconv.Itoa(t.ID)},
			})
			if err != nil || npsNumber(res["status"]) != 1 {
				return nil, fmt.Errorf("切换隧道状态 %s 失败：%v %v", t.Host, err, res["msg"])
			}
		}
	}

	// If any newly added tunnel was created with Enabled=false, stop it via live list.
	listRes, err := npsWebPost(client, wcfg.BaseURL+"/index/hostlist", url.Values{
		"offset": {"0"},
		"limit":  {"1000"},
	})
	if err != nil {
		return nil, err
	}
	rawRows, _ := json.Marshal(listRes["rows"])
	var liveDocs []map[string]any
	if err := json.Unmarshal(rawRows, &liveDocs); err != nil {
		return nil, err
	}
	disabledNew := map[string]bool{}
	for _, t := range tunnels {
		if _, existed := existingByID[t.ID]; !existed && !t.Enabled {
			disabledNew[strings.ToLower(t.Host)] = true
		}
	}
	if len(disabledNew) > 0 {
		for _, doc := range liveDocs {
			h := strings.ToLower(npsString(doc["Host"]))
			if disabledNew[h] && !npsBool(doc["IsClose"]) {
				id := npsNumber(doc["Id"])
				_, _ = npsWebPost(client, wcfg.BaseURL+"/index/hoststop", url.Values{"id": {strconv.Itoa(id)}})
				doc["IsClose"] = true
			}
		}
	}
	return npsTunnelViewsWithProbe(liveDocs), nil
}

func saveNPSTunnels(tunnels []npsTunnelView) ([]npsTunnelView, error) {
	if len(tunnels) == 0 {
		return nil, fmt.Errorf("至少保留一条 NAS 隧道")
	}
	docs, err := loadNPSHostDocs()
	if err != nil {
		return nil, err
	}
	existing := make(map[int]map[string]any, len(docs))
	maxID := 0
	for _, doc := range docs {
		id := npsNumber(doc["Id"])
		existing[id] = doc
		if id > maxID {
			maxID = id
		}
	}
	seenHosts := map[string]bool{}
	updatedDocs := make([]map[string]any, 0, len(tunnels))
	normalizedTunnels := make([]npsTunnelView, 0, len(tunnels))
	for _, tunnel := range tunnels {
		tunnel.Host = strings.TrimSpace(strings.TrimSuffix(tunnel.Host, "."))
		tunnel.Target = strings.TrimSpace(tunnel.Target)
		tunnel.Remark = strings.TrimSpace(tunnel.Remark)
		tunnel.Location = strings.TrimSpace(tunnel.Location)
		if tunnel.Location == "" {
			tunnel.Location = "/"
		}
		if tunnel.Remark == "" {
			tunnel.Remark = tunnel.Host
		}
		if err := validateNPSTunnel(tunnel); err != nil {
			return nil, err
		}
		hostKey := strings.ToLower(tunnel.Host)
		if seenHosts[hostKey] {
			return nil, fmt.Errorf("域名重复：%s", tunnel.Host)
		}
		seenHosts[hostKey] = true
		doc := existing[tunnel.ID]
		if doc == nil {
			maxID++
			tunnel.ID = maxID
			doc = cloneNPSDoc(docs[0])
			doc["Id"] = tunnel.ID
		} else {
			doc = cloneNPSDoc(doc)
		}
		doc["Host"] = tunnel.Host
		doc["Remark"] = tunnel.Remark
		doc["Scheme"] = tunnel.Scheme
		doc["Location"] = tunnel.Location
		doc["IsClose"] = !tunnel.Enabled
		target, _ := doc["Target"].(map[string]any)
		if target == nil {
			target = map[string]any{}
			doc["Target"] = target
		}
		target["TargetStr"] = tunnel.Target
		target["TargetArr"] = []string{tunnel.Target}
		updatedDocs = append(updatedDocs, doc)
		normalizedTunnels = append(normalizedTunnels, tunnel)
	}
	activeHosts := make([]string, 0, len(normalizedTunnels))
	for _, tunnel := range normalizedTunnels {
		if tunnel.Enabled {
			activeHosts = append(activeHosts, tunnel.Host)
		}
	}
	if len(activeHosts) == 0 {
		return nil, fmt.Errorf("至少保留一条启用中的 NAS 隧道")
	}
	original, err := os.ReadFile(npsHostsPath)
	if err != nil {
		return nil, err
	}
	backup := fmt.Sprintf("%s%d", npsHostsBackupBase, time.Now().Unix())
	if err := os.WriteFile(backup, original, 0o600); err != nil {
		return nil, err
	}
	zones, err := syncNPSCloudflareDNS(activeHosts)
	if err != nil {
		return nil, err
	}
	removedHosts := []string{}
	for _, doc := range docs {
		host := strings.ToLower(npsString(doc["Host"]))
		if !seenHosts[host] {
			removedHosts = append(removedHosts, host)
		}
	}
	if err := ensureNPSCertificate(zones, activeHosts); err != nil {
		return nil, err
	}
	if err := syncNPSNginx(activeHosts); err != nil {
		return nil, err
	}
	if err := syncNASIndexHosts(normalizedTunnels, npsTunnelViews(docs)); err != nil {
		return nil, err
	}
	views, liveErr := syncNPSHostsLive(normalizedTunnels, docs)
	if liveErr != nil {
		// Fallback to disk write + restart only if NPS management API is unavailable.
		if err := writeNPSHostDocs(updatedDocs); err != nil {
			return nil, err
		}
		if err := npsCommand("systemctl", "restart", "nps"); err != nil {
			_ = os.WriteFile(npsHostsPath, original, 0o600)
			_ = npsCommand("systemctl", "restart", "nps")
			return nil, err
		}
		views = npsTunnelViews(updatedDocs)
		for i := range views {
			views[i].Online = false
		}
	}
	if err := removeNPSCloudflareDNS(zones, removedHosts); err != nil {
		return nil, fmt.Errorf("隧道已保存，但旧域名 DNS 清理失败：%w", err)
	}
	return views, nil
}

func npsRestartAPIHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if err := npsCommandTimeout(45*time.Second, "systemctl", "restart", "nps"); err != nil {
		http.Error(w, fmt.Sprintf(`{"error":%q}`, err.Error()), http.StatusInternalServerError)
		return
	}
	active := "unknown"
	if output, err := exec.Command("systemctl", "is-active", "nps").Output(); err == nil {
		active = strings.TrimSpace(string(output))
	}
	docs, err := loadNPSHostDocs()
	if err != nil {
		http.Error(w, `{"error":"NPS 已重启，但读取客户端状态失败"}`, http.StatusInternalServerError)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"active":  active,
		"online":  0,
		"total":   len(docs),
		"state":   "reconnecting",
		"message": "已发起 NPS 重启请求，NPC 将按自身自动重连；入口恢复后请刷新页面。",
	})
}

func npsTunnelsAPIHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodGet:
		docs, err := loadNPSHostDocs()
		if err != nil {
			http.Error(w, `{"error":"读取 NPS 隧道失败"}`, http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tunnels":    npsTunnelViewsWithProbe(docs),
			"count":      len(docs),
			"https_port": publicHTTPSPort(),
		})
	case http.MethodPost:
		// DNS propagation and ACME issuance can exceed the ordinary 60s deadline.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Minute))
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		var payload npsTunnelPayload
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			http.Error(w, `{"error":"请求格式错误"}`, http.StatusBadRequest)
			return
		}
		tunnels, err := saveNPSTunnels(payload.Tunnels)
		if err != nil {
			http.Error(w, fmt.Sprintf(`{"error":%q}`, err.Error()), http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"tunnels": tunnels, "count": len(tunnels), "https_port": publicHTTPSPort()})
	default:
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}
