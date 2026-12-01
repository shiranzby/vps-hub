package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type listeningPort struct {
	Port     int    `json:"port"`
	Protocol string `json:"protocol"`
	Family   string `json:"family"`
	Address  string `json:"address"`
	Process  string `json:"process"`
	Service  string `json:"service"`
	Scope    string `json:"scope"`
}
type portSnapshot struct {
	Updated string          `json:"updated"`
	Rows    []listeningPort `json:"rows"`
}

var processPattern = regexp.MustCompile(`users:\(\("([^"\n]+)"`)

func parseListeningPorts(raw, family string) []listeningPort {
	rows := []listeningPort{}
	seen := map[listeningPort]bool{}
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 || (fields[0] != "tcp" && fields[0] != "udp") {
			continue
		}
		local := fields[4]
		at := strings.LastIndex(local, ":")
		if at < 0 {
			continue
		}
		port, err := strconv.Atoi(local[at+1:])
		if err != nil || port < 1 || port > 65535 {
			continue
		}
		address := strings.Trim(local[:at], "[]")
		process := "未提供进程名"
		if match := processPattern.FindStringSubmatch(line); len(match) > 1 {
			process = match[1]
		}
		rowFamily := family
		if family == "IPv6" && strings.Contains(line, "v6only:0") {
			rowFamily = "IPv4 / IPv6"
		}
		service := portService(port, process)
		scope := rowFamily + " 网卡监听"
		if ip := net.ParseIP(strings.Split(address, "%")[0]); ip != nil && ip.IsLoopback() {
			scope = "仅本机"
		} else if address == "0.0.0.0" || address == "::" || address == "*" {
			scope = rowFamily + " 公网监听"
		}
		row := listeningPort{Port: port, Protocol: strings.ToUpper(fields[0]), Family: rowFamily, Address: address, Process: process, Service: service, Scope: scope}
		if !seen[row] {
			rows = append(rows, row)
			seen[row] = true
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Port != rows[j].Port {
			return rows[i].Port < rows[j].Port
		}
		if rows[i].Protocol != rows[j].Protocol {
			return rows[i].Protocol < rows[j].Protocol
		}
		return rows[i].Address < rows[j].Address
	})
	return rows
}

func portService(port int, process string) string {
	switch process {
	case "sing-box":
		if port == 9501 {
			return "HY2 / VLESS"
		}
		if port == 9504 || port == 1080 {
			return "SOCKS5 / HTTP"
		}
		if port == 9507 {
			return "HTTPS HTTP / CONNECT"
		}
	case "subd":
		return "看板 / 订阅"
	case "sshd":
		return "SSH 运维"
	case "nginx":
		return "Web 反向代理"
	case "nps":
		return "内网穿透"
	case "cloudflared":
		return "Cloudflare Tunnel"
	}
	return process
}

func collectListeningPorts(ctx context.Context) (portSnapshot, error) {
	result := portSnapshot{Updated: time.Now().UTC().Format(time.RFC3339), Rows: []listeningPort{}}
	for _, family := range []struct{ flag, name string }{{"-4", "IPv4"}, {"-6", "IPv6"}} {
		raw, err := exec.CommandContext(ctx, "ss", "-H", family.flag, "-lntup", "-e").Output()
		if err != nil {
			return portSnapshot{}, fmt.Errorf("cannot read %s listeners", family.name)
		}
		result.Rows = append(result.Rows, parseListeningPorts(string(raw), family.name)...)
	}
	annotatePortChecks(&result)
	sort.SliceStable(result.Rows, func(i, j int) bool { return result.Rows[i].Port < result.Rows[j].Port })
	return result, nil
}

func portsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		json.NewEncoder(w).Encode(map[string]string{"error": "only GET is supported"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	value, err := collectListeningPorts(ctx)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	json.NewEncoder(w).Encode(value)
}
