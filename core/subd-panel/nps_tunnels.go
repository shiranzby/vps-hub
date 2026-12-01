package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	npsHostsPath       = "/opt/nps/conf/hosts.json"
	npsNginxSitePath   = "/etc/nginx/sites-available/shw-vpn.conf"
	nasIndexPath       = "/var/lib/nasidx/services.json"
	npsCertificatePath = "/etc/letsencrypt/live/shw-vpn/fullchain.pem"
	npsCertificateHook = "/usr/local/libexec/subd-cloudflare-dns01.py"
	cloudflareZoneName = "example.net"
	de5CloudflareZone  = "example.com"
	cloudflareAPIBase  = "https://api.cloudflare.com/client/v4"
	npsHostSeparator   = "*#*"
	npsHostsBackupBase = "/opt/nps/conf/hosts.json.bak-vpn-panel-"
	panelAliasHost     = "panel.example.com"
)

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
	req, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:9403/", nil)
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

func cloudflareAPIKey(prefix string) string {
	if token := strings.TrimSpace(os.Getenv(prefix + "API_TOKEN")); token != "" {
		return token
	}
	return strings.TrimSpace(os.Getenv(prefix + "API_KEY"))
}

func cloudflareRequest(zoneName, method, path string, payload any) (json.RawMessage, error) {
	prefix := "SHW_CF_"
	if zoneName == de5CloudflareZone {
		prefix = "SHW_DE5_CF_"
	} else if zoneName != cloudflareZoneName {
		return nil, fmt.Errorf("未配置 Cloudflare zone：%s", zoneName)
	}
	key := cloudflareAPIKey(prefix)
	if key == "" {
		return nil, fmt.Errorf("未配置 Cloudflare API 凭据：%s", zoneName)
	}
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
	authMode := strings.ToLower(strings.TrimSpace(os.Getenv(prefix + "AUTH_MODE")))
	if authMode == "bearer" || (authMode == "" && strings.HasPrefix(key, "cfk_") && strings.TrimSpace(os.Getenv(prefix+"API_EMAIL")) == "") {
		req.Header.Set("Authorization", "Bearer "+key)
	} else {
		email := strings.TrimSpace(os.Getenv(prefix + "API_EMAIL"))
		if email == "" {
			return nil, fmt.Errorf("未配置 Cloudflare API 邮箱")
		}
		req.Header.Set("X-Auth-Email", email)
		req.Header.Set("X-Auth-Key", key)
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

func cloudflareZoneID(zoneName string) (string, error) {
	result, err := cloudflareRequest(zoneName, http.MethodGet,
		"/zones?name="+url.QueryEscape(zoneName)+"&status=active&per_page=1", nil)
	if err != nil {
		return "", err
	}
	var zones []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(result, &zones); err != nil {
		return "", fmt.Errorf("Cloudflare zone 响应格式错误")
	}
	if len(zones) == 0 || zones[0].ID == "" {
		return "", fmt.Errorf("找不到 Cloudflare zone：%s", zoneName)
	}
	return zones[0].ID, nil
}

func npsPublicAddresses() (string, string, error) {
	if len(cfg.Nodes) == 0 {
		return "", "", fmt.Errorf("代理节点未配置公网 IPv4")
	}
	ipv4 := strings.TrimSpace(cfg.Nodes[0].Host)
	if net.ParseIP(ipv4) == nil || strings.Contains(ipv4, ":") {
		return "", "", fmt.Errorf("代理节点公网 IPv4 无效：%s", ipv4)
	}
	ipv6 := strings.Trim(strings.TrimSpace(cfg.PublicIPv6), "[]")
	if ipv6 != "" && (net.ParseIP(ipv6) == nil || !strings.Contains(ipv6, ":")) {
		return "", "", fmt.Errorf("公网 IPv6 无效：%s", ipv6)
	}
	return ipv4, ipv6, nil
}

func npsCloudflareZone(host string) (string, error) {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	for _, zoneName := range []string{cloudflareZoneName, de5CloudflareZone} {
		if host == zoneName || strings.HasSuffix(host, "."+zoneName) {
			return zoneName, nil
		}
	}
	return "", fmt.Errorf("域名必须位于 %s 或 %s：%s", de5CloudflareZone, cloudflareZoneName, host)
}

func ensureCloudflareRecord(zoneName, zoneID, host, recordType, content string) error {
	result, err := cloudflareRequest(zoneName, http.MethodGet,
		"/zones/"+url.PathEscape(zoneID)+"/dns_records?type="+url.QueryEscape(recordType)+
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
		_, err = cloudflareRequest(zoneName, http.MethodPut,
			"/zones/"+url.PathEscape(zoneID)+"/dns_records/"+url.PathEscape(record.ID), payload)
		return err
	}
	_, err = cloudflareRequest(zoneName, http.MethodPost,
		"/zones/"+url.PathEscape(zoneID)+"/dns_records", payload)
	return err
}

func syncNPSCloudflareDNS(hosts []string) error {
	ipv4, ipv6, err := npsPublicAddresses()
	if err != nil {
		return err
	}
	zoneIDs := map[string]string{}
	seen := map[string]bool{}
	for _, host := range hosts {
		host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
		if host == "" || seen[host] {
			continue
		}
		zoneName, err := npsCloudflareZone(host)
		if err != nil {
			return err
		}
		zoneID := zoneIDs[zoneName]
		if zoneID == "" {
			zoneID, err = cloudflareZoneID(zoneName)
			if err != nil {
				return err
			}
			zoneIDs[zoneName] = zoneID
		}
		seen[host] = true
		if err := ensureCloudflareRecord(zoneName, zoneID, host, "A", ipv4); err != nil {
			return fmt.Errorf("同步 Cloudflare A 记录失败（%s）：%w", host, err)
		}
		if ipv6 != "" {
			if err := ensureCloudflareRecord(zoneName, zoneID, host, "AAAA", ipv6); err != nil {
				return fmt.Errorf("同步 Cloudflare AAAA 记录失败（%s）：%w", host, err)
			}
		}
	}
	return nil
}

func removeNPSCloudflareDNS(hosts []string) error {
	ipv4, ipv6, err := npsPublicAddresses()
	if err != nil {
		return err
	}
	for _, host := range hosts {
		zoneName, err := npsCloudflareZone(host)
		if err != nil {
			return err
		}
		zoneID, err := cloudflareZoneID(zoneName)
		if err != nil {
			return err
		}
		result, err := cloudflareRequest(zoneName, http.MethodGet,
			"/zones/"+url.PathEscape(zoneID)+"/dns_records?name="+url.QueryEscape(host), nil)
		if err != nil {
			return err
		}
		var records []cloudflareDNSRecord
		if err := json.Unmarshal(result, &records); err != nil {
			return err
		}
		for _, record := range records {
			// Only retire this VPS's address records, never unrelated DNS data.
			owned := !record.Proxied && ((record.Type == "A" && record.Content == ipv4) ||
				(record.Type == "AAAA" && record.Content == ipv6))
			if owned {
				if _, err := cloudflareRequest(zoneName, http.MethodDelete,
					"/zones/"+url.PathEscape(zoneID)+"/dns_records/"+url.PathEscape(record.ID), nil); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func certificateSANs() (map[string]bool, error) {
	out, err := exec.Command("openssl", "x509", "-in", npsCertificatePath,
		"-noout", "-ext", "subjectAltName").CombinedOutput()
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]bool{}, nil
		}
		return nil, fmt.Errorf("读取 HTTPS 证书失败：%s", strings.TrimSpace(string(out)))
	}
	return parseCertificateSANs(string(out)), nil
}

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

func npsCertificateDomains(current map[string]bool, hosts []string) ([]string, bool) {
	desired := map[string]bool{
		"example.com": true, "*.example.com": true,
		"example.net": true, "*.example.net": true,
		panelAliasHost: true,
	}
	for _, host := range hosts {
		host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
		if !certificateCovers(desired, host) {
			desired[host] = true
		}
	}
	changed := false
	for host := range desired {
		if !current[host] {
			changed = true
			break
		}
	}
	domains := make([]string, 0, len(desired))
	for host := range desired {
		domains = append(domains, host)
	}
	sort.Strings(domains)
	return domains, changed
}

func ensureNPSCertificate(hosts []string) error {
	current, err := certificateSANs()
	if err != nil {
		return err
	}
	domains, changed := npsCertificateDomains(current, hosts)
	if !changed {
		return nil
	}
	args := []string{
		"certbot", "certonly", "--manual", "--cert-name", "shw-vpn",
		"--manual-auth-hook", npsCertificateHook + " auth",
		"--manual-cleanup-hook", npsCertificateHook + " cleanup",
		"--manual-public-ip-logging-ok", "--preferred-challenges", "dns",
		"--force-renewal", "--non-interactive", "--agree-tos",
		"--reuse-key", "--key-type", "ecdsa",
	}
	for _, domain := range domains {
		args = append(args, "-d", domain)
	}
	err = npsCommandTimeout(8*time.Minute, args...)
	if err != nil {
		return fmt.Errorf("自动签发 HTTPS 证书失败：%w", err)
	}
	updated, err := certificateSANs()
	if err != nil {
		return err
	}
	for _, domain := range domains {
		if !certificateCovers(updated, domain) {
			return fmt.Errorf("证书签发成功但 SAN 缺少：%s", domain)
		}
	}
	return npsCommand("systemctl", "reload", "nginx")
}

func npsNginxServerNameLineAtMarker(text string, hosts []string, marker string) (string, error) {
	markerAt := strings.Index(text, marker)
	if markerAt < 0 {
		return "", fmt.Errorf("Nginx server block not found: %s", marker)
	}
	serverStart := strings.LastIndex(text[:markerAt], "server {")
	if serverStart < 0 {
		return "", fmt.Errorf("Nginx server start not found: %s", marker)
	}
	blockEndRelative := strings.Index(text[markerAt:], "\n}\n")
	if blockEndRelative < 0 {
		return "", fmt.Errorf("Nginx server end not found: %s", marker)
	}
	blockEnd := markerAt + blockEndRelative + len("\n}\n")
	block := text[serverStart:blockEnd]
	lineAt := strings.Index(block, "server_name ")
	if lineAt < 0 {
		return "", fmt.Errorf("Nginx server_name not found: %s", marker)
	}
	lineEndRelative := strings.Index(block[lineAt:], ";")
	if lineEndRelative < 0 {
		return "", fmt.Errorf("Nginx server_name terminator not found: %s", marker)
	}
	lineEnd := lineAt + lineEndRelative + 1
	replacement := "server_name " + strings.Join(hosts, " ") + ";"
	block = block[:lineAt] + replacement + block[lineEnd:]
	return text[:serverStart] + block + text[blockEnd:], nil
}

func npsNginxConfig(current string, hosts []string) (string, error) {
	sort.Strings(hosts)
	panelHosts := []string{"example.com", "home.example.com", "vps-sub.example.com", "vpn.example.net", panelAliasHost}
	npsHosts := []string{"nps.example.net", "nps.example.com"}
	redirectHosts := append(append(append([]string{}, panelHosts...), npsHosts...), hosts...)
	sort.Strings(redirectHosts)
	updated, err := npsNginxServerNameLineAtMarker(current, redirectHosts, "return 301 https://$host$request_uri;")
	if err != nil {
		return "", err
	}
	updated, err = npsNginxServerNameLineAtMarker(updated, panelHosts, "proxy_pass http://127.0.0.1:9506;")
	if err != nil {
		return "", err
	}
	updated, err = npsNginxServerNameLineAtMarker(updated, npsHosts, "proxy_pass http://127.0.0.1:9402;")
	if err != nil {
		return "", err
	}
	return npsNginxServerNameLineAtMarker(updated, hosts, "proxy_pass http://127.0.0.1:9403;")
}

func syncNPSNginx(hosts []string) error {
	current, err := os.ReadFile(npsNginxSitePath)
	if err != nil {
		return err
	}
	updated, err := npsNginxConfig(string(current), hosts)
	if err != nil {
		return err
	}
	if updated == string(current) {
		return nil
	}
	backup := fmt.Sprintf("%s.bak-vpn-panel-%d", npsNginxSitePath, time.Now().UnixNano())
	if err := os.WriteFile(backup, current, 0o600); err != nil {
		return err
	}
	tmp := npsNginxSitePath + ".tmp"
	if err := os.WriteFile(tmp, []byte(updated), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, npsNginxSitePath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := npsCommand("nginx", "-t"); err != nil {
		_ = os.WriteFile(npsNginxSitePath, current, 0o600)
		return err
	}
	if err := npsCommand("systemctl", "reload", "nginx"); err != nil {
		_ = os.WriteFile(npsNginxSitePath, current, 0o600)
		_ = npsCommand("systemctl", "reload", "nginx")
		return err
	}
	return nil
}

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
			service.URL = "https://" + tunnel.Host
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
			Name: tunnel.Remark, URL: "https://" + tunnel.Host,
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
	var payload struct {
		Services []nasService `json:"services"`
	}
	if len(body) > 0 {
		if err := json.Unmarshal(body, &payload); err != nil {
			return err
		}
	}
	updatedServices := reconcileNASServices(payload.Services, tunnels, previous)
	before, _ := json.Marshal(payload.Services)
	after, _ := json.Marshal(updatedServices)
	if bytes.Equal(before, after) {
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
	if err := syncNPSCloudflareDNS(activeHosts); err != nil {
		return nil, err
	}
	removedHosts := []string{}
	for _, doc := range docs {
		host := strings.ToLower(npsString(doc["Host"]))
		if !seenHosts[host] {
			removedHosts = append(removedHosts, host)
		}
	}
	if err := ensureNPSCertificate(activeHosts); err != nil {
		return nil, err
	}
	if err := syncNPSNginx(activeHosts); err != nil {
		return nil, err
	}
	if err := syncNASIndexHosts(normalizedTunnels, npsTunnelViews(docs)); err != nil {
		return nil, err
	}
	if err := writeNPSHostDocs(updatedDocs); err != nil {
		return nil, err
	}
	if err := npsCommand("systemctl", "restart", "nps"); err != nil {
		_ = os.WriteFile(npsHostsPath, original, 0o600)
		_ = npsCommand("systemctl", "restart", "nps")
		return nil, err
	}
	if err := removeNPSCloudflareDNS(removedHosts); err != nil {
		return nil, fmt.Errorf("隧道已保存，但旧域名 DNS 清理失败：%w", err)
	}
	views := npsTunnelViews(updatedDocs)
	// NPS 重启会使 NPC 进入旧连接超时与重连窗口，不能把重启前
	// hosts.json 中残留的 IsConnect=true 当成当前在线状态返回。
	for i := range views {
		views[i].Online = false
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
			"tunnels": npsTunnelViewsWithProbe(docs),
			"count":   len(docs),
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
		_ = json.NewEncoder(w).Encode(map[string]any{"tunnels": tunnels, "count": len(tunnels)})
	default:
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}
