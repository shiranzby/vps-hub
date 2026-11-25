package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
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

//go:embed ui/index.html
var uiFS embed.FS

type StateFile struct {
	SchemaVersion int                       `json:"schema_version"`
	Repo          RepoConfig                `json:"repo"`
	Host          HostConfig                `json:"host"`
	Infra         map[string]any            `json:"infra,omitempty"`
	Installed     map[string]InstalledEntry `json:"installed"`
}

type RepoConfig struct {
	URL    string `json:"url"`
	Branch string `json:"branch"`
}

type HostConfig struct {
	Name          string `json:"name"`
	Domain        string `json:"domain"`
	IPv4          string `json:"ipv4"`
	IPv6          string `json:"ipv6"`
	MemoryProfile string `json:"memory_profile"`
	NginxSitesDir string `json:"nginx_sites_dir"`
	CertsDir      string `json:"certs_dir"`
	SecretsDir    string `json:"secrets_dir"`
}

type InstalledEntry struct {
	Version     string         `json:"version"`
	Type        string         `json:"type,omitempty"`
	Enabled     bool           `json:"enabled"`
	InstalledAt string         `json:"installed_at,omitempty"`
	Config      map[string]any `json:"config"`
}

type ConfigField struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Type        string   `json:"type"` // string | password | int | bool | select | textarea | list
	Default     any      `json:"default,omitempty"`
	Required    bool     `json:"required,omitempty"`
	Help        string   `json:"help,omitempty"`
	Placeholder string   `json:"placeholder,omitempty"`
	Options     []string `json:"options,omitempty"`
}

type PluginMenu struct {
	Group string `json:"group"`
	Label string `json:"label"`
	Order int    `json:"order"`
}

type PluginManifest struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	Category        string            `json:"category"`
	Type            string            `json:"type"` // core | service | web
	Version         string            `json:"version"`
	Description     string            `json:"description"`
	WebPlugin       string            `json:"web_plugin,omitempty"`
	Requires        []string          `json:"requires,omitempty"`
	TargetService   string            `json:"target_service,omitempty"`
	SystemdService  string            `json:"systemd_service,omitempty"`
	SystemdServices []string          `json:"systemd_services,omitempty"`
	BackupPaths     []string          `json:"backup_paths,omitempty"`
	ConfigSchema    []ConfigField     `json:"config_schema,omitempty"`
	Menu            *PluginMenu       `json:"menu,omitempty"`
	Route           string            `json:"route,omitempty"`
	UI              string            `json:"ui,omitempty"`
	Actions         map[string]string `json:"actions,omitempty"`
}

type RegistryFile struct {
	SchemaVersion int              `json:"schema_version"`
	Name          string           `json:"name"`
	Description   string           `json:"description"`
	Plugins       []PluginManifest `json:"plugins"`
}

type PluginStatusView struct {
	Manifest   PluginManifest    `json:"manifest"`
	Installed  bool              `json:"installed"`
	Entry      *InstalledEntry   `json:"entry,omitempty"`
	Services   map[string]string `json:"services,omitempty"`
	HasUI      bool              `json:"has_ui"`
}

type App struct {
	hubDir    string
	statePath string
	mu        sync.Mutex
}

func newApp(hubDir, statePath string) *App {
	return &App{hubDir: hubDir, statePath: statePath}
}

func (a *App) loadState() (*StateFile, error) {
	raw, err := os.ReadFile(a.statePath)
	if err != nil {
		return nil, err
	}
	var st StateFile
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, err
	}
	if st.Installed == nil {
		st.Installed = map[string]InstalledEntry{}
	}
	return &st, nil
}

func (a *App) saveStateLocked(st *StateFile) error {
	dir := filepath.Dir(a.statePath)
	if err := os.MkdirAll(filepath.Join(dir, "backups"), 0o755); err != nil {
		return err
	}
	if old, err := os.ReadFile(a.statePath); err == nil {
		bak := filepath.Join(dir, "backups", fmt.Sprintf("vps.json.%d.bak", time.Now().Unix()))
		_ = os.WriteFile(bak, old, 0o600)
	}
	out, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	tmp := a.statePath + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, a.statePath)
}

func (a *App) loadRegistryManifests() ([]PluginManifest, map[string]PluginManifest, error) {
	regPath := filepath.Join(a.hubDir, "registry.json")
	raw, err := os.ReadFile(regPath)
	if err != nil {
		return nil, nil, err
	}
	var reg RegistryFile
	if err := json.Unmarshal(raw, &reg); err != nil {
		return nil, nil, err
	}
	list := make([]PluginManifest, 0, len(reg.Plugins))
	byID := make(map[string]PluginManifest, len(reg.Plugins))
	for _, p := range reg.Plugins {
		mpath := filepath.Join(a.hubDir, "plugins", p.ID, "plugin.json")
		if mraw, merr := os.ReadFile(mpath); merr == nil {
			var full PluginManifest
			if json.Unmarshal(mraw, &full) == nil && full.ID != "" {
				p = full
			}
		}
		list = append(list, p)
		byID[p.ID] = p
	}
	return list, byID, nil
}

func (a *App) pluginServices(m PluginManifest) []string {
	if len(m.SystemdServices) > 0 {
		return m.SystemdServices
	}
	if m.SystemdService != "" {
		return []string{m.SystemdService}
	}
	return nil
}

func querySystemdState(svc string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", "is-active", svc).Output()
	if err != nil {
		s := strings.TrimSpace(string(out))
		if s != "" {
			return s
		}
		return "inactive"
	}
	return strings.TrimSpace(string(out))
}

func (a *App) panelConfig(st *StateFile) (user, pass, secret, listen string) {
	listen = "127.0.0.1:9506"
	user = "admin"
	entry, ok := st.Installed["panel-core"]
	if !ok || entry.Config == nil {
		return
	}
	if v, ok := entry.Config["admin_user"].(string); ok && strings.TrimSpace(v) != "" {
		user = strings.TrimSpace(v)
	}
	if v, ok := entry.Config["admin_password"].(string); ok {
		pass = v
	}
	if v, ok := entry.Config["session_secret"].(string); ok {
		secret = v
	}
	if v, ok := entry.Config["listen"].(string); ok && strings.TrimSpace(v) != "" {
		listen = strings.TrimSpace(v)
	}
	return
}

func (a *App) ensureSessionSecret() {
	a.mu.Lock()
	defer a.mu.Unlock()
	st, err := a.loadState()
	if err != nil {
		return
	}
	entry, ok := st.Installed["panel-core"]
	if !ok {
		return
	}
	if entry.Config == nil {
		entry.Config = map[string]any{}
	}
	if sec, _ := entry.Config["session_secret"].(string); strings.TrimSpace(sec) != "" {
		return
	}
	buf := make([]byte, 24)
	_, _ = rand.Read(buf)
	entry.Config["session_secret"] = hex.EncodeToString(buf)
	st.Installed["panel-core"] = entry
	_ = a.saveStateLocked(st)
}

func signToken(secret, user string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(user))
	return user + "." + hex.EncodeToString(mac.Sum(nil))
}

func (a *App) isAuthed(r *http.Request) bool {
	st, err := a.loadState()
	if err != nil {
		return false
	}
	user, pass, secret, _ := a.panelConfig(st)
	if pass == "" {
		return true
	}
	c, err := r.Cookie("vpshub_sid")
	if err != nil || c.Value == "" {
		return false
	}
	expected := signToken(secret, user)
	return subtle.ConstantTimeCompare([]byte(c.Value), []byte(expected)) == 1
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": msg})
}

func (a *App) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.isAuthed(r) {
			writeErr(w, http.StatusUnauthorized, "未登录或会话已失效")
			return
		}
		next(w, r)
	}
}

func (a *App) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	st, err := a.loadState()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "无法读取整机配置文件")
		return
	}
	user, pass, secret, _ := a.panelConfig(st)
	if pass != "" && (subtle.ConstantTimeCompare([]byte(req.Username), []byte(user)) != 1 ||
		subtle.ConstantTimeCompare([]byte(req.Password), []byte(pass)) != 1) {
		writeErr(w, http.StatusUnauthorized, "账号或密码错误")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "vpshub_sid",
		Value:    signToken(secret, user),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   86400 * 14,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": user})
}

func (a *App) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     "vpshub_sid",
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleAuthCheck(w http.ResponseWriter, r *http.Request) {
	st, err := a.loadState()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	user, pass, _, _ := a.panelConfig(st)
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": a.isAuthed(r),
		"auth_enabled":  pass != "",
		"user":          user,
		"host_name":     st.Host.Name,
	})
}

func readMemInfo() (totalMB, availMB int64) {
	raw, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		kb, _ := strconv.ParseInt(fields[1], 10, 64)
		switch fields[0] {
		case "MemTotal:":
			totalMB = kb / 1024
		case "MemAvailable:":
			availMB = kb / 1024
		}
	}
	return totalMB, availMB
}

func readUptimeSec() int64 {
	raw, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	parts := strings.Fields(string(raw))
	if len(parts) == 0 {
		return 0
	}
	f, _ := strconv.ParseFloat(parts[0], 64)
	return int64(f)
}

func (a *App) buildPluginViews(st *StateFile) ([]PluginStatusView, error) {
	manifests, _, err := a.loadRegistryManifests()
	if err != nil {
		return nil, err
	}
	views := make([]PluginStatusView, 0, len(manifests))
	for _, m := range manifests {
		entry, inst := st.Installed[m.ID]
		var entryPtr *InstalledEntry
		if inst {
			eCopy := entry
			entryPtr = &eCopy
		}
		svcs := map[string]string{}
		if inst {
			for _, s := range a.pluginServices(m) {
				svcs[s] = querySystemdState(s)
			}
		}
		hasUI := false
		if m.UI != "" {
			if _, serr := os.Stat(filepath.Join(a.hubDir, "plugins", m.ID, m.UI)); serr == nil {
				hasUI = true
			}
		}
		views = append(views, PluginStatusView{
			Manifest:  m,
			Installed: inst,
			Entry:     entryPtr,
			Services:  svcs,
			HasUI:     hasUI,
		})
	}
	return views, nil
}

func (a *App) handleOverview(w http.ResponseWriter, r *http.Request) {
	st, err := a.loadState()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	views, err := a.buildPluginViews(st)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	totalMB, availMB := readMemInfo()
	hn, _ := os.Hostname()
	writeJSON(w, http.StatusOK, map[string]any{
		"host":       st.Host,
		"hostname":   hn,
		"os":         runtime.GOOS + "/" + runtime.GOARCH,
		"cpus":       runtime.NumCPU(),
		"mem_total":  totalMB,
		"mem_avail":  availMB,
		"uptime_sec": readUptimeSec(),
		"state_path": a.statePath,
		"plugins":    views,
	})
}

func (a *App) handleState(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		st, err := a.loadState()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, st)
	case http.MethodPut:
		var incoming StateFile
		if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&incoming); err != nil {
			writeErr(w, http.StatusBadRequest, "JSON 格式无效: "+err.Error())
			return
		}
		if incoming.SchemaVersion == 0 {
			incoming.SchemaVersion = 1
		}
		if incoming.Installed == nil {
			incoming.Installed = map[string]InstalledEntry{}
		}
		a.mu.Lock()
		err := a.saveStateLocked(&incoming)
		a.mu.Unlock()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "写入 vps.json 失败: "+err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (a *App) handleHostUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var hc HostConfig
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&hc); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	a.mu.Lock()
	st, err := a.loadState()
	if err != nil {
		a.mu.Unlock()
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	st.Host = hc
	err = a.saveStateLocked(st)
	a.mu.Unlock()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "host": st.Host})
}

func (a *App) runCmd(timeout time.Duration, stdin []byte, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(),
		"VPS_HUB_DIR="+a.hubDir,
		"VPS_HUB_STATE_FILE="+a.statePath,
	)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func validateConfigAgainstSchema(schema []ConfigField, incoming map[string]any) (map[string]any, error) {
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
					s := strings.TrimSpace(fmt.Sprint(item))
					if s != "" {
						ss = append(ss, s)
					}
				}
				out[f.Key] = ss
			case string:
				lines := strings.Split(strings.ReplaceAll(lv, ",", "\n"), "\n")
				ss := make([]string, 0, len(lines))
				for _, line := range lines {
					line = strings.TrimSpace(line)
					if line != "" {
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

func (a *App) handlePluginRoutes(w http.ResponseWriter, r *http.Request) {
	// Routes under /api/plugins/{id}/...
	rest := strings.TrimPrefix(r.URL.Path, "/api/plugins/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) < 2 {
		writeErr(w, http.StatusNotFound, "invalid plugin endpoint")
		return
	}
	pid := parts[0]
	op := parts[1]
	if strings.Contains(pid, "..") || strings.Contains(pid, "/") {
		writeErr(w, http.StatusBadRequest, "invalid plugin id")
		return
	}
	_, byID, err := a.loadRegistryManifests()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	manifest, ok := byID[pid]
	if !ok {
		writeErr(w, http.StatusNotFound, "插件不存在: "+pid)
		return
	}
	vpsctl := filepath.Join(a.hubDir, "bin", "vpsctl")

	switch op {
	case "ui":
		if manifest.UI == "" {
			writeErr(w, http.StatusNotFound, "该插件无独立 UI 文件")
			return
		}
		uiPath := filepath.Join(a.hubDir, "plugins", pid, filepath.Clean(manifest.UI))
		raw, err := os.ReadFile(uiPath)
		if err != nil {
			writeErr(w, http.StatusNotFound, "读取插件 UI 失败")
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(raw)

	case "install":
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var body struct {
			WithWeb bool `json:"with_web"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body)
		args := []string{"install"}
		if body.WithWeb {
			args = append(args, "--with-web")
		}
		args = append(args, pid)
		out, err := a.runCmd(5*time.Minute, nil, "bash", append([]string{vpsctl}, args...)...)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, strings.TrimSpace(out))
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "output": out})

	case "remove":
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if pid == "panel-core" {
			writeErr(w, http.StatusBadRequest, "请通过终端 vpsctl remove panel-core 卸载面板底座")
			return
		}
		out, err := a.runCmd(2*time.Minute, nil, "bash", vpsctl, "remove", pid)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, strings.TrimSpace(out))
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "output": out})

	case "config":
		if r.Method != http.MethodPut {
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			Config map[string]any `json:"config"`
			Apply  bool           `json:"apply"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 512<<10)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "配置格式错误")
			return
		}
		validated, err := validateConfigAgainstSchema(manifest.ConfigSchema, req.Config)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		a.mu.Lock()
		st, err := a.loadState()
		if err != nil {
			a.mu.Unlock()
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		entry, exists := st.Installed[pid]
		if !exists {
			a.mu.Unlock()
			writeErr(w, http.StatusBadRequest, "插件尚未安装: "+pid)
			return
		}
		entry.Config = validated
		st.Installed[pid] = entry
		err = a.saveStateLocked(st)
		a.mu.Unlock()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "写入 vps.json 失败: "+err.Error())
			return
		}
		applyOut := ""
		if req.Apply {
			applyScript := filepath.Join(a.hubDir, "plugins", pid, "apply.sh")
			if _, serr := os.Stat(applyScript); serr == nil {
				applyOut, err = a.runCmd(2*time.Minute, nil, "bash", applyScript, a.statePath)
				if err != nil {
					writeErr(w, http.StatusInternalServerError, "配置已写入 vps.json，但应用失败: "+strings.TrimSpace(applyOut))
					return
				}
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "config": validated, "output": applyOut})

	case "service":
		if r.Method != http.MethodPost || len(parts) < 3 {
			writeErr(w, http.StatusBadRequest, "用法: POST /api/plugins/{id}/service/{start|stop|restart}")
			return
		}
		act := parts[2]
		if act != "start" && act != "stop" && act != "restart" {
			writeErr(w, http.StatusBadRequest, "不支持的服务操作: "+act)
			return
		}
		svcs := a.pluginServices(manifest)
		if len(svcs) == 0 {
			writeErr(w, http.StatusBadRequest, "该插件没有声明 systemd 服务")
			return
		}
		var outputs []string
		for _, s := range svcs {
			out, err := a.runCmd(45*time.Second, nil, "systemctl", act, s)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, fmt.Sprintf("systemctl %s %s 失败: %s", act, s, strings.TrimSpace(out)))
				return
			}
			outputs = append(outputs, fmt.Sprintf("%s: %s", s, querySystemdState(s)))
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "output": strings.Join(outputs, ", ")})

	case "action":
		if r.Method != http.MethodPost || len(parts) < 3 {
			writeErr(w, http.StatusBadRequest, "用法: POST /api/plugins/{id}/action/{name}")
			return
		}
		actName := parts[2]
		relScript, allowed := manifest.Actions[actName]
		if !allowed || relScript == "" {
			writeErr(w, http.StatusNotFound, "未声明该插件动作: "+actName)
			return
		}
		scriptPath := filepath.Join(a.hubDir, "plugins", pid, filepath.Clean(relScript))
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		out, err := a.runCmd(3*time.Minute, body, "bash", scriptPath, a.statePath)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, strings.TrimSpace(out))
			return
		}
		trimmed := strings.TrimSpace(out)
		if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
			var parsed any
			if json.Unmarshal([]byte(trimmed), &parsed) == nil {
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": parsed})
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "output": trimmed})

	default:
		writeErr(w, http.StatusNotFound, "unknown plugin operation: "+op)
	}
}

func (a *App) handleApplyAll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	vpsctl := filepath.Join(a.hubDir, "bin", "vpsctl")
	out, err := a.runCmd(4*time.Minute, nil, "bash", vpsctl, "apply", "--all")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, strings.TrimSpace(out))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "output": out})
}

func (a *App) handleBackupExport(w http.ResponseWriter, r *http.Request) {
	st, err := a.loadState()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	tmp, err := os.CreateTemp("", "vps-hub-export-*.tar.gz")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(tmpPath)

	vpsctl := filepath.Join(a.hubDir, "bin", "vpsctl")
	if out, err := a.runCmd(2*time.Minute, nil, "bash", vpsctl, "export", tmpPath); err != nil {
		writeErr(w, http.StatusInternalServerError, "导出失败: "+strings.TrimSpace(out))
		return
	}
	data, err := os.ReadFile(tmpPath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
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

func (a *App) handleInfra(w http.ResponseWriter, r *http.Request) {
	op := strings.TrimPrefix(r.URL.Path, "/api/infra/")
	op = strings.Trim(op, "/")
	if op == "" {
		op = "check"
	}
	if op != "check" && op != "dns" && op != "cert" && op != "nginx" && op != "sync" {
		writeErr(w, http.StatusNotFound, "unknown infra action: "+op)
		return
	}
	if op != "check" && r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	script := filepath.Join(a.hubDir, "lib", "infra.py")
	out, err := a.runCmd(6*time.Minute, nil, "python3", script, op, a.statePath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, strings.TrimSpace(out))
		return
	}
	var parsed any
	if json.Unmarshal([]byte(strings.TrimSpace(out)), &parsed) == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": parsed})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "output": strings.TrimSpace(out)})
}

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/auth/login", a.handleLogin)
	mux.HandleFunc("/api/auth/logout", a.handleLogout)
	mux.HandleFunc("/api/auth/me", a.handleAuthCheck)
	mux.HandleFunc("/api/overview", a.requireAuth(a.handleOverview))
	mux.HandleFunc("/api/state", a.requireAuth(a.handleState))
	mux.HandleFunc("/api/host", a.requireAuth(a.handleHostUpdate))
	mux.HandleFunc("/api/infra/", a.requireAuth(a.handleInfra))
	mux.HandleFunc("/api/apply-all", a.requireAuth(a.handleApplyAll))
	mux.HandleFunc("/api/backup/export", a.requireAuth(a.handleBackupExport))
	mux.HandleFunc("/api/plugins/", a.requireAuth(a.handlePluginRoutes))

	// Serve SPA shell for all non-API paths
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		raw, err := uiFS.ReadFile("ui/index.html")
		if err != nil {
			http.Error(w, "UI missing", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(raw)
	})
	return mux
}

func main() {
	hubDir := flag.String("hub-dir", envOr("VPS_HUB_DIR", "/opt/vps-hub"), "vps-hub repository root directory")
	statePath := flag.String("state", envOr("VPS_HUB_STATE_FILE", "/etc/vps-hub/vps.json"), "path to declarative vps.json")
	listenFlag := flag.String("listen", "", "override listen address")
	flag.Parse()

	app := newApp(*hubDir, *statePath)
	app.ensureSessionSecret()

	listenAddr := *listenFlag
	if listenAddr == "" {
		if st, err := app.loadState(); err == nil {
			_, _, _, listenAddr = app.panelConfig(st)
		}
	}
	if listenAddr == "" {
		listenAddr = "127.0.0.1:9506"
	}

	// Sort sanity check log
	if list, _, err := app.loadRegistryManifests(); err == nil {
		sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
		log.Printf("vps-hub panel-core starting on %s (registry plugins: %d, state: %s)", listenAddr, len(list), *statePath)
	}
	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           app.routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	if err := srv.ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}

func envOr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}
