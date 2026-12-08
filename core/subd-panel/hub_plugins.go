package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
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

// ---------- Unified vps-hub Declarative Plugin & State Engine ----------
// Merged into subd-panel so vps-hub has ONE single panel core:
//   - Swiss-minimalist link dashboard + subscriptions + maps (subd-panel)
//   - Dynamic *-web plugin UI mounting, config_schema validation, bidirectional
//     sync with /etc/vps-hub/vps.json, infra sync, doctor & bundle export.

type hubStateFile struct {
	SchemaVersion int                        `json:"schema_version"`
	Repo          hubRepoConfig              `json:"repo"`
	Host          hubHostConfig              `json:"host"`
	Infra         map[string]any             `json:"infra,omitempty"`
	Installed     map[string]hubPluginEntry  `json:"installed"`
}

type hubRepoConfig struct {
	URL    string `json:"url"`
	Branch string `json:"branch"`
}

type hubHostConfig struct {
	Name          string `json:"name"`
	Domain        string `json:"domain"`
	IPv4          string `json:"ipv4"`
	IPv6          string `json:"ipv6"`
	MemoryProfile string `json:"memory_profile"`
	NginxSitesDir string `json:"nginx_sites_dir"`
	CertsDir      string `json:"certs_dir"`
	SecretsDir    string `json:"secrets_dir"`
}

type hubPluginEntry struct {
	Version     string         `json:"version"`
	Type        string         `json:"type,omitempty"`
	Enabled     bool           `json:"enabled"`
	InstalledAt string         `json:"installed_at,omitempty"`
	Config      map[string]any `json:"config"`
}

type hubConfigField struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Type        string   `json:"type"`
	Default     any      `json:"default,omitempty"`
	Required    bool     `json:"required,omitempty"`
	Help        string   `json:"help,omitempty"`
	Placeholder string   `json:"placeholder,omitempty"`
	Options     []string `json:"options,omitempty"`
}

type hubPluginMenu struct {
	Group string `json:"group"`
	Label string `json:"label"`
	Order int    `json:"order"`
}

type hubPluginManifest struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	Category        string            `json:"category"`
	Type            string            `json:"type"`
	Version         string            `json:"version"`
	Description     string            `json:"description"`
	WebPlugin       string            `json:"web_plugin,omitempty"`
	Requires        []string          `json:"requires,omitempty"`
	TargetService   string            `json:"target_service,omitempty"`
	SystemdService  string            `json:"systemd_service,omitempty"`
	SystemdServices []string          `json:"systemd_services,omitempty"`
	BackupPaths     []string          `json:"backup_paths,omitempty"`
	ConfigSchema    []hubConfigField  `json:"config_schema,omitempty"`
	Menu            *hubPluginMenu    `json:"menu,omitempty"`
	Route           string            `json:"route,omitempty"`
	UI              string            `json:"ui,omitempty"`
	Actions         map[string]string `json:"actions,omitempty"`
}

type hubRegistryFile struct {
	SchemaVersion int                 `json:"schema_version"`
	Name          string              `json:"name"`
	Description   string              `json:"description"`
	Plugins       []hubPluginManifest `json:"plugins"`
}

type hubPluginStatusView struct {
	Manifest  hubPluginManifest `json:"manifest"`
	Installed bool              `json:"installed"`
	Entry     *hubPluginEntry   `json:"entry,omitempty"`
	Services  map[string]string `json:"services,omitempty"`
	HasUI     bool              `json:"has_ui"`
}

type hubManager struct {
	hubDir    string
	statePath string
	mu        sync.Mutex
}

var (
	defaultHubDir   = "/opt/vps-hub"
	defaultHubState = "/etc/vps-hub/vps.json"
	hubMgr          = &hubManager{}
)

func activeHubManager() *hubManager {
	if hubMgr.hubDir != "" && hubMgr.statePath != "" {
		return hubMgr
	}
	dir := strings.TrimSpace(os.Getenv("VPS_HUB_DIR"))
	if dir == "" {
		dir = defaultHubDir
	}
	stPath := strings.TrimSpace(cfg.VpsStateFile)
	if stPath == "" {
		stPath = strings.TrimSpace(os.Getenv("VPS_HUB_STATE_FILE"))
	}
	if stPath == "" {
		stPath = defaultHubState
	}
	return &hubManager{hubDir: dir, statePath: stPath}
}

func hubStateAvailable() bool {
	m := activeHubManager()
	if _, err := os.Stat(m.statePath); err == nil {
		return true
	}
	if _, err := os.Stat(filepath.Join(m.hubDir, "registry.json")); err == nil {
		return true
	}
	return false
}

func (m *hubManager) loadState() (*hubStateFile, error) {
	raw, err := os.ReadFile(m.statePath)
	if err != nil {
		return nil, err
	}
	var st hubStateFile
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, err
	}
	if st.Installed == nil {
		st.Installed = map[string]hubPluginEntry{}
	}
	return &st, nil
}

func (m *hubManager) saveStateLocked(st *hubStateFile) error {
	dir := filepath.Dir(m.statePath)
	if err := os.MkdirAll(filepath.Join(dir, "backups"), 0o755); err != nil {
		return err
	}
	if old, err := os.ReadFile(m.statePath); err == nil {
		bak := filepath.Join(dir, "backups", fmt.Sprintf("vps.json.%d.bak", time.Now().Unix()))
		_ = os.WriteFile(bak, old, 0o600)
	}
	out, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	tmp := m.statePath + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.statePath)
}

func (m *hubManager) loadRegistryManifests() ([]hubPluginManifest, map[string]hubPluginManifest, error) {
	regPath := filepath.Join(m.hubDir, "registry.json")
	raw, err := os.ReadFile(regPath)
	if err != nil {
		return nil, nil, err
	}
	var reg hubRegistryFile
	if err := json.Unmarshal(raw, &reg); err != nil {
		return nil, nil, err
	}
	list := make([]hubPluginManifest, 0, len(reg.Plugins))
	byID := make(map[string]hubPluginManifest, len(reg.Plugins))
	for _, p := range reg.Plugins {
		mpath := filepath.Join(m.hubDir, "plugins", p.ID, "plugin.json")
		if mraw, merr := os.ReadFile(mpath); merr == nil {
			var full hubPluginManifest
			if json.Unmarshal(mraw, &full) == nil && full.ID != "" {
				p = full
			}
		}
		list = append(list, p)
		byID[p.ID] = p
	}
	return list, byID, nil
}

func hubPluginServices(m hubPluginManifest) []string {
	if len(m.SystemdServices) > 0 {
		return m.SystemdServices
	}
	if m.SystemdService != "" {
		return []string{m.SystemdService}
	}
	return nil
}

func hubQuerySystemd(svc string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", "is-active", svc).Output()
	if err != nil {
		if s := strings.TrimSpace(string(out)); s != "" {
			return s
		}
		return "inactive"
	}
	return strings.TrimSpace(string(out))
}

func (m *hubManager) buildPluginViews(st *hubStateFile) ([]hubPluginStatusView, error) {
	list, _, err := m.loadRegistryManifests()
	if err != nil {
		return nil, err
	}
	views := make([]hubPluginStatusView, 0, len(list))
	for _, manifest := range list {
		entry, installed := st.Installed[manifest.ID]
		var entryPtr *hubPluginEntry
		if installed {
			cp := entry
			entryPtr = &cp
		}
		svcs := map[string]string{}
		if installed {
			for _, s := range hubPluginServices(manifest) {
				svcs[s] = hubQuerySystemd(s)
			}
		}
		hasUI := manifest.UI != ""
		if hasUI {
			uiPath := filepath.Join(m.hubDir, "plugins", manifest.ID, filepath.Clean(manifest.UI))
			if _, serr := os.Stat(uiPath); serr != nil {
				hasUI = false
			}
		}
		views = append(views, hubPluginStatusView{
			Manifest:  manifest,
			Installed: installed,
			Entry:     entryPtr,
			Services:  svcs,
			HasUI:     hasUI,
		})
	}
	sort.SliceStable(views, func(i, j int) bool {
		oi, oj := 999, 999
		if views[i].Manifest.Menu != nil {
			oi = views[i].Manifest.Menu.Order
		}
		if views[j].Manifest.Menu != nil {
			oj = views[j].Manifest.Menu.Order
		}
		if oi != oj {
			return oi < oj
		}
		return views[i].Manifest.ID < views[j].Manifest.ID
	})
	return views, nil
}

func (m *hubManager) runCmd(timeout time.Duration, stdin []byte, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(),
		"VPS_HUB_DIR="+m.hubDir,
		"VPS_HUB_STATE_FILE="+m.statePath,
	)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func hubValidateConfig(schema []hubConfigField, incoming map[string]any) (map[string]any, error) {
	out := map[string]any{}
	for k, v := range incoming {
		out[k] = v
	}
	for _, f := range schema {
		val, exists := out[f.Key]
		if !exists || val == nil {
			if f.Required {
				return nil, fmt.Errorf("缺少必填项：%s (%s)", f.Label, f.Key)
			}
			continue
		}
		switch f.Type {
		case "int":
			switch n := val.(type) {
			case float64:
				out[f.Key] = int(n)
			case int:
				out[f.Key] = n
			case string:
				iv, err := strconv.Atoi(strings.TrimSpace(n))
				if err != nil {
					return nil, fmt.Errorf("%s 必须是整数", f.Label)
				}
				out[f.Key] = iv
			default:
				return nil, fmt.Errorf("%s 必须是整数", f.Label)
			}
		case "bool":
			switch b := val.(type) {
			case bool:
				out[f.Key] = b
			case string:
				out[f.Key] = strings.EqualFold(strings.TrimSpace(b), "true") || strings.TrimSpace(b) == "1"
			default:
				return nil, fmt.Errorf("%s 必须是布尔值", f.Label)
			}
		case "list":
			switch lv := val.(type) {
			case []any:
				ss := make([]string, 0, len(lv))
				for _, item := range lv {
					if s := strings.TrimSpace(fmt.Sprint(item)); s != "" {
						ss = append(ss, s)
					}
				}
				out[f.Key] = ss
			case string:
				lines := strings.Split(strings.ReplaceAll(lv, ",", "\n"), "\n")
				ss := make([]string, 0, len(lines))
				for _, line := range lines {
					if line = strings.TrimSpace(line); line != "" {
						ss = append(ss, line)
					}
				}
				out[f.Key] = ss
			}
		default:
			s := strings.TrimSpace(fmt.Sprint(val))
			if f.Required && s == "" {
				return nil, fmt.Errorf("%s 不能为空", f.Label)
			}
			out[f.Key] = s
		}
	}
	return out, nil
}

func hubWriteJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func hubWriteErr(w http.ResponseWriter, code int, msg string) {
	hubWriteJSON(w, code, map[string]any{"error": msg})
}

func hubOverviewHandler(w http.ResponseWriter, r *http.Request) {
	m := activeHubManager()
	st, err := m.loadState()
	if err != nil {
		hubWriteErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	views, err := m.buildPluginViews(st)
	if err != nil {
		hubWriteErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	hn, _ := os.Hostname()
	hubWriteJSON(w, http.StatusOK, map[string]any{
		"host":       st.Host,
		"hostname":   hn,
		"os":         runtime.GOOS + "/" + runtime.GOARCH,
		"cpus":       runtime.NumCPU(),
		"state_path": m.statePath,
		"plugins":    views,
	})
}

func hubStateHandler(w http.ResponseWriter, r *http.Request) {
	m := activeHubManager()
	switch r.Method {
	case http.MethodGet:
		st, err := m.loadState()
		if err != nil {
			hubWriteErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		hubWriteJSON(w, http.StatusOK, st)
	case http.MethodPut:
		var incoming hubStateFile
		if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&incoming); err != nil {
			hubWriteErr(w, http.StatusBadRequest, "JSON 格式无效: "+err.Error())
			return
		}
		if incoming.SchemaVersion == 0 {
			incoming.SchemaVersion = 1
		}
		if incoming.Installed == nil {
			incoming.Installed = map[string]hubPluginEntry{}
		}
		m.mu.Lock()
		err := m.saveStateLocked(&incoming)
		m.mu.Unlock()
		if err != nil {
			hubWriteErr(w, http.StatusInternalServerError, "写入 vps.json 失败: "+err.Error())
			return
		}
		hubWriteJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		hubWriteErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func hubHostHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		hubWriteErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var hc hubHostConfig
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&hc); err != nil {
		hubWriteErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	m := activeHubManager()
	m.mu.Lock()
	st, err := m.loadState()
	if err != nil {
		m.mu.Unlock()
		hubWriteErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	st.Host = hc
	err = m.saveStateLocked(st)
	m.mu.Unlock()
	if err != nil {
		hubWriteErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	hubWriteJSON(w, http.StatusOK, map[string]any{"ok": true, "host": st.Host})
}

func hubPluginsAPIHandler(w http.ResponseWriter, r *http.Request) {
	m := activeHubManager()
	rest := strings.TrimPrefix(r.URL.Path, "/api/plugins/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) < 2 {
		hubWriteErr(w, http.StatusNotFound, "invalid plugin endpoint")
		return
	}
	pid, op := parts[0], parts[1]
	if strings.Contains(pid, "..") || strings.Contains(pid, "/") {
		hubWriteErr(w, http.StatusBadRequest, "invalid plugin id")
		return
	}
	_, byID, err := m.loadRegistryManifests()
	if err != nil {
		hubWriteErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	manifest, ok := byID[pid]
	if !ok {
		hubWriteErr(w, http.StatusNotFound, "插件不存在: "+pid)
		return
	}
	vpsctl := filepath.Join(m.hubDir, "bin", "vpsctl")

	switch op {
	case "ui":
		if manifest.UI == "" {
			hubWriteErr(w, http.StatusNotFound, "该插件无独立 UI 文件")
			return
		}
		uiPath := filepath.Join(m.hubDir, "plugins", pid, filepath.Clean(manifest.UI))
		raw, err := os.ReadFile(uiPath)
		if err != nil {
			hubWriteErr(w, http.StatusNotFound, "读取插件 UI 失败")
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(raw)

	case "install":
		if r.Method != http.MethodPost {
			hubWriteErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var body struct {
			WithWeb bool `json:"with_web"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body)
		args := []string{vpsctl, "install"}
		if body.WithWeb {
			args = append(args, "--with-web")
		}
		args = append(args, pid)
		out, err := m.runCmd(5*time.Minute, nil, "bash", args...)
		if err != nil {
			hubWriteErr(w, http.StatusInternalServerError, strings.TrimSpace(out))
			return
		}
		hubWriteJSON(w, http.StatusOK, map[string]any{"ok": true, "output": out})

	case "remove":
		if r.Method != http.MethodPost {
			hubWriteErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if pid == "subd-panel" {
			hubWriteErr(w, http.StatusBadRequest, "请通过终端 vpsctl remove subd-panel 卸载面板底座")
			return
		}
		out, err := m.runCmd(2*time.Minute, nil, "bash", vpsctl, "remove", pid)
		if err != nil {
			hubWriteErr(w, http.StatusInternalServerError, strings.TrimSpace(out))
			return
		}
		hubWriteJSON(w, http.StatusOK, map[string]any{"ok": true, "output": out})

	case "config":
		if r.Method != http.MethodPut {
			hubWriteErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			Config map[string]any `json:"config"`
			Apply  bool           `json:"apply"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 512<<10)).Decode(&req); err != nil {
			hubWriteErr(w, http.StatusBadRequest, "配置格式错误")
			return
		}
		validated, err := hubValidateConfig(manifest.ConfigSchema, req.Config)
		if err != nil {
			hubWriteErr(w, http.StatusBadRequest, err.Error())
			return
		}
		m.mu.Lock()
		st, err := m.loadState()
		if err != nil {
			m.mu.Unlock()
			hubWriteErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		entry, exists := st.Installed[pid]
		if !exists {
			m.mu.Unlock()
			hubWriteErr(w, http.StatusBadRequest, "插件尚未安装: "+pid)
			return
		}
		entry.Config = validated
		st.Installed[pid] = entry
		err = m.saveStateLocked(st)
		m.mu.Unlock()
		if err != nil {
			hubWriteErr(w, http.StatusInternalServerError, "写入 vps.json 失败: "+err.Error())
			return
		}
		applyOut := ""
		if req.Apply {
			applyScript := filepath.Join(m.hubDir, "plugins", pid, "apply.sh")
			if _, serr := os.Stat(applyScript); serr == nil {
				applyOut, err = m.runCmd(2*time.Minute, nil, "bash", applyScript, m.statePath)
				if err != nil {
					hubWriteErr(w, http.StatusInternalServerError, "配置已写入 vps.json，但应用失败: "+strings.TrimSpace(applyOut))
					return
				}
			}
		}
		hubWriteJSON(w, http.StatusOK, map[string]any{"ok": true, "config": validated, "output": applyOut})

	case "service":
		if r.Method != http.MethodPost || len(parts) < 3 {
			hubWriteErr(w, http.StatusBadRequest, "用法: POST /api/plugins/{id}/service/{start|stop|restart}")
			return
		}
		act := parts[2]
		if act != "start" && act != "stop" && act != "restart" {
			hubWriteErr(w, http.StatusBadRequest, "不支持的服务操作: "+act)
			return
		}
		svcs := hubPluginServices(manifest)
		if len(svcs) == 0 {
			hubWriteErr(w, http.StatusBadRequest, "该插件没有声明 systemd 服务")
			return
		}
		var outputs []string
		for _, s := range svcs {
			out, err := m.runCmd(45*time.Second, nil, "systemctl", act, s)
			if err != nil {
				hubWriteErr(w, http.StatusInternalServerError, fmt.Sprintf("systemctl %s %s 失败: %s", act, s, strings.TrimSpace(out)))
				return
			}
			outputs = append(outputs, fmt.Sprintf("%s: %s", s, hubQuerySystemd(s)))
		}
		hubWriteJSON(w, http.StatusOK, map[string]any{"ok": true, "output": strings.Join(outputs, ", ")})

	case "action":
		if r.Method != http.MethodPost || len(parts) < 3 {
			hubWriteErr(w, http.StatusBadRequest, "用法: POST /api/plugins/{id}/action/{name}")
			return
		}
		actName := parts[2]
		relScript, allowed := manifest.Actions[actName]
		if !allowed || relScript == "" {
			hubWriteErr(w, http.StatusNotFound, "未声明该插件动作: "+actName)
			return
		}
		scriptPath := filepath.Join(m.hubDir, "plugins", pid, filepath.Clean(relScript))
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		out, err := m.runCmd(3*time.Minute, body, "bash", scriptPath, m.statePath)
		if err != nil {
			hubWriteErr(w, http.StatusInternalServerError, strings.TrimSpace(out))
			return
		}
		trimmed := strings.TrimSpace(out)
		if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
			var parsed any
			if json.Unmarshal([]byte(trimmed), &parsed) == nil {
				hubWriteJSON(w, http.StatusOK, map[string]any{"ok": true, "data": parsed})
				return
			}
		}
		hubWriteJSON(w, http.StatusOK, map[string]any{"ok": true, "output": trimmed})

	default:
		hubWriteErr(w, http.StatusNotFound, "unknown plugin operation: "+op)
	}
}

func hubApplyAllHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		hubWriteErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	m := activeHubManager()
	vpsctl := filepath.Join(m.hubDir, "bin", "vpsctl")
	out, err := m.runCmd(4*time.Minute, nil, "bash", vpsctl, "apply", "--all")
	if err != nil {
		hubWriteErr(w, http.StatusInternalServerError, strings.TrimSpace(out))
		return
	}
	hubWriteJSON(w, http.StatusOK, map[string]any{"ok": true, "output": out})
}

func hubBackupExportHandler(w http.ResponseWriter, r *http.Request) {
	m := activeHubManager()
	st, err := m.loadState()
	if err != nil {
		hubWriteErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	tmp, err := os.CreateTemp("", "vps-hub-export-*.tar.gz")
	if err != nil {
		hubWriteErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(tmpPath)

	vpsctl := filepath.Join(m.hubDir, "bin", "vpsctl")
	if out, err := m.runCmd(2*time.Minute, nil, "bash", vpsctl, "export", tmpPath); err != nil {
		hubWriteErr(w, http.StatusInternalServerError, "导出失败: "+strings.TrimSpace(out))
		return
	}
	data, err := os.ReadFile(tmpPath)
	if err != nil {
		hubWriteErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	host := st.Host.Name
	if host == "" {
		host = "vps"
	}
	fname := fmt.Sprintf("vps-hub-%s-%s.tar.gz", host, time.Now().Format("20060102-150405"))
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, fname))
	_, _ = w.Write(data)
}

func hubInfraHandler(w http.ResponseWriter, r *http.Request) {
	op := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/infra/"), "/")
	if op == "" {
		op = "check"
	}
	if op != "check" && op != "dns" && op != "cert" && op != "nginx" && op != "sync" {
		hubWriteErr(w, http.StatusNotFound, "unknown infra action: "+op)
		return
	}
	if op != "check" && r.Method != http.MethodPost {
		hubWriteErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	m := activeHubManager()
	script := filepath.Join(m.hubDir, "lib", "infra.py")
	out, err := m.runCmd(6*time.Minute, nil, "python3", script, op, m.statePath)
	if err != nil {
		hubWriteErr(w, http.StatusInternalServerError, strings.TrimSpace(out))
		return
	}
	var parsed any
	if json.Unmarshal([]byte(strings.TrimSpace(out)), &parsed) == nil {
		hubWriteJSON(w, http.StatusOK, map[string]any{"ok": true, "data": parsed})
		return
	}
	hubWriteJSON(w, http.StatusOK, map[string]any{"ok": true, "output": strings.TrimSpace(out)})
}

func hubPageHandler(w http.ResponseWriter, r *http.Request) {
	rep := strings.NewReplacer(
		"{{CSS}}", swissCSS,
		"{{NAV}}", renderSidenav(r.URL.Path, navSigned(r)),
	)
	page := rep.Replace(hubPageHTML())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store, max-age=0, must-revalidate")
	_, _ = w.Write([]byte(page))
}

// 统一插件中心内置注册到 PanelPlugin 体系
type vpsHubCenterPlugin struct{ basePanelPlugin }

func (vpsHubCenterPlugin) ID() string { return "vps-hub-center" }
func (vpsHubCenterPlugin) DefaultEnabled() bool {
	return hubStateAvailable()
}
func (vpsHubCenterPlugin) NavItems() []navItem {
	return []navItem{{Href: "/hub", Label: "插件中心", Note: "/hub", Auth: true}}
}
func (vpsHubCenterPlugin) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/hub", requireAuth(hubPageHandler))
	mux.HandleFunc("/api/overview", requireAuth(hubOverviewHandler))
	mux.HandleFunc("/api/state", requireAuth(hubStateHandler))
	mux.HandleFunc("/api/host", requireAuth(hubHostHandler))
	mux.HandleFunc("/api/infra/", requireAuth(hubInfraHandler))
	mux.HandleFunc("/api/apply-all", requireAuth(hubApplyAllHandler))
	mux.HandleFunc("/api/backup/export", requireAuth(hubBackupExportHandler))
	mux.HandleFunc("/api/plugins/", requireAuth(hubPluginsAPIHandler))
}
