// nasidx 的索引页与读写逻辑并入 subd：
// 原先独立进程要独占一个监听口（9401），并进来后可省掉一个服务与一个端口，
// 且与看板同域，多页面互通更简单。数据文件位置保持不变，编辑口令复用 cfg.EditToken。

package main

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const nasDataPath = "/var/lib/nasidx/services.json"

type nasService struct {
	Name      string `json:"name"`
	URL       string `json:"url"`
	Desc      string `json:"desc"`
	On        bool   `json:"on"`
	ManagedBy string `json:"managed_by,omitempty"`
}

type nasPayload struct {
	Services []nasService `json:"services"`
	Probe    bool         `json:"probe"`
}

type nasResp struct {
	Services     []nasService             `json:"services"`
	Count        int                      `json:"count"`
	Connectivity map[string]nasConnection `json:"connectivity,omitempty"`
}

var nasMu sync.Mutex

func decodeNasServicesJSON(b []byte) ([]nasService, error) {
	trimmed := strings.TrimSpace(string(b))
	if trimmed == "" {
		return []nasService{}, nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var list []nasService
		if err := json.Unmarshal([]byte(trimmed), &list); err != nil {
			return nil, err
		}
		if list == nil {
			return []nasService{}, nil
		}
		return list, nil
	}
	var p nasPayload
	if err := json.Unmarshal([]byte(trimmed), &p); err != nil {
		return nil, err
	}
	if p.Services == nil {
		return []nasService{}, nil
	}
	return p.Services, nil
}

func loadNasServices() ([]nasService, error) {
	b, err := os.ReadFile(nasDataPath)
	if err != nil {
		if os.IsNotExist(err) {
			return []nasService{}, nil
		}
		return nil, err
	}
	return decodeNasServicesJSON(b)
}

// saveNasServices 原子写 + 备份上一版，只留最近 10 份。
func saveNasServices(list []nasService) error {
	if err := os.MkdirAll(filepath.Dir(nasDataPath), 0o755); err != nil {
		return err
	}
	body, err := json.MarshalIndent(nasPayload{Services: list}, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')

	if old, err := os.ReadFile(nasDataPath); err == nil {
		bak := fmt.Sprintf("%s.bak.%d", nasDataPath, time.Now().Unix())
		if err := os.WriteFile(bak, old, 0o644); err == nil {
			pruneNasBackups()
		}
	}
	tmp := nasDataPath + ".tmp"
	if err := os.WriteFile(tmp, body, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, nasDataPath); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func pruneNasBackups() {
	ms, _ := filepath.Glob(nasDataPath + ".bak.*")
	if len(ms) <= 10 {
		return
	}
	for i := 0; i < len(ms); i++ {
		for j := i + 1; j < len(ms); j++ {
			if ms[j] < ms[i] {
				ms[i], ms[j] = ms[j], ms[i]
			}
		}
	}
	for _, f := range ms[:len(ms)-10] {
		os.Remove(f)
	}
}

// sanitizeNas 丢掉空条目与非法 URL；整批为空时由调用方拒绝保存，避免误清空。
func sanitizeNas(in []nasService) []nasService {
	out := make([]nasService, 0, len(in))
	for _, s := range in {
		s.Name = strings.TrimSpace(s.Name)
		s.URL = strings.TrimSpace(s.URL)
		s.Desc = strings.TrimSpace(s.Desc)
		if s.Name == "" && s.URL == "" {
			continue
		}
		if s.Name == "" {
			s.Name = "未命名"
		}
		if s.URL != "" {
			low := strings.ToLower(s.URL)
			if !strings.HasPrefix(low, "http://") && !strings.HasPrefix(low, "https://") {
				continue
			}
			if strings.ContainsAny(s.URL, " \t\r\n<>\"'") {
				continue
			}
		}
		out = append(out, s)
	}
	return out
}

func nasPageHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store, max-age=0, must-revalidate")
	page := strings.Replace(nasPageHTML, "{{CSS}}", swissCSS, 1)
	// NAS 页只有 CSS 与侧边导航两个服务端占位符，数据由前端 fetch
	page = strings.Replace(page, "{{NAV}}", renderSidenav(r.URL.Path, navSigned(r)), 1)
	io.WriteString(w, page)
}

// nasAPIHandler GET 公开读；POST 需 X-Edit-Token（与账号设置共用口令）。
func nasAPIHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		nasMu.Lock()
		list, err := loadNasServices()
		nasMu.Unlock()
		if err != nil {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"error":"read failed"}`)
			return
		}
		writeNasJSON(w, http.StatusOK, nasResp{
			Services:     list,
			Count:        len(list),
			Connectivity: nasConnections(r.URL.Query().Get("probe") == "1"),
		})

	case http.MethodPost:
		// 编辑权限：登录会话 或 NAS 编辑口令（X-Edit-Token）任一即可。
		// 页面在登录态下直接可编辑；口令用于脚本/无会话场景。
		editOK := (authEnabled() && validSession(r)) || nasTokenOK(r)
		if !editOK {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"error":"unauthorized"}`)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		var p nasPayload
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			writeNasJSON(w, http.StatusBadRequest, map[string]string{"error": "bad json"})
			return
		}
		clean := sanitizeNas(p.Services)
		if p.Probe {
			writeNasJSON(w, http.StatusOK, nasResp{Count: len(clean)})
			return
		}
		if len(clean) == 0 {
			writeNasJSON(w, http.StatusBadRequest, map[string]string{
				"error": "拒绝保存空列表：过滤后没有任何合法条目（地址需以 http(s):// 开头）",
			})
			return
		}
		nasMu.Lock()
		err := saveNasServices(clean)
		nasMu.Unlock()
		if err != nil {
			log.Printf("nas save failed: %v", err)
			writeNasJSON(w, http.StatusInternalServerError, map[string]string{"error": "write failed"})
			return
		}
		invalidateNASConnectionCache()
		writeNasJSON(w, http.StatusOK, nasResp{
			Services:     clean,
			Count:        len(clean),
			Connectivity: nasConnections(true),
		})

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		io.WriteString(w, `{"error":"method not allowed"}`)
	}
}

// nasTokenOK 校验 X-Edit-Token：与 cfg.EditToken 常量时间比较；未配置则恒 false。
func nasTokenOK(r *http.Request) bool {
	got := r.Header.Get("X-Edit-Token")
	if got == "" || cfg.EditToken == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(cfg.EditToken)) == 1
}

func writeNasJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
