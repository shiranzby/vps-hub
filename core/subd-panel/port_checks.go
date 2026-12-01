package main

import (
	"encoding/json"
	"os"
	"strings"
	"time"
)

type publicPortCheck struct {
	Port     int    `json:"port"`
	Protocol string `json:"protocol"`
	Family   string `json:"family"`
	OK       bool   `json:"ok"`
	Method   string `json:"method"`
	Updated  string `json:"updated"`
}

func annotatePortChecks(snapshot *portSnapshot) {
	var report struct {
		Checks []publicPortCheck `json:"checks"`
	}
	if raw, err := os.ReadFile("/var/lib/shyvps-status/port-checks.json"); err == nil {
		_ = json.Unmarshal(raw, &report)
	}
	live := loadLiveStatus()
	for i := range snapshot.Rows {
		row := &snapshot.Rows[i]
		if row.Scope == "仅本机" {
			continue
		}
		for _, check := range report.Checks {
			if !check.OK || check.Port != row.Port || check.Protocol != row.Protocol || !strings.Contains(row.Family, check.Family) {
				continue
			}
			t, err := time.Parse(time.RFC3339, check.Updated)
			if err != nil {
				continue
			}
			row.Scope += " · " + check.Family + " " + check.Method + "已验证（" + t.In(bjLoc).Format("01-02 15:04") + "）"
		}
		if row.Port == 9502 && row.Protocol == "UDP" && live.NPS.State == "ok" && live.NPS.Connected > 0 {
			row.Scope += " · NAS IPv4 KCP 隧道在线"
		}
	}
}
