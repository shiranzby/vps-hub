#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

mkdir -p /opt/vps-hub-monitor
DL_URL="$(hub_cfg shypanel-agent agent_download_url "")"

cat > /opt/vps-hub-monitor/agent.py <<'PYEOF'
#!/usr/bin/env python3
"""Lightweight zero-dependency telemetry reporter reading /opt/vps-hub-monitor/config.json."""
import json, os, time, urllib.request

CFG_PATH = "/opt/vps-hub-monitor/config.json"

def read_mem():
    info = {}
    with open("/proc/meminfo") as f:
        for line in f:
            p = line.split()
            if len(p) >= 2:
                info[p[0].rstrip(":")] = int(p[1]) * 1024
    total = info.get("MemTotal", 0)
    avail = info.get("MemAvailable", info.get("MemFree", 0))
    return total, max(0, total - avail)

def read_load():
    with open("/proc/loadavg") as f:
        p = f.read().split()
    return [float(p[0]), float(p[1]), float(p[2])]

def read_uptime():
    with open("/proc/uptime") as f:
        return int(float(f.read().split()[0]))

def main():
    while True:
        try:
            cfg = json.load(open(CFG_PATH, encoding="utf-8"))
            url = (cfg.get("panel_url") or "").rstrip("/")
            nid = cfg.get("node_id") or ""
            sec = cfg.get("node_secret") or ""
            itv = max(2, int(cfg.get("interval_sec") or 5))
            if url and nid and sec:
                mt, mu = read_mem()
                payload = {
                    "node_id": nid,
                    "uptime": read_uptime(),
                    "load": read_load(),
                    "mem_total": mt,
                    "mem_used": mu,
                    "ts": int(time.time()),
                }
                req = urllib.request.Request(
                    f"{url}/api/agent/report",
                    data=json.dumps(payload).encode(),
                    headers={"Content-Type": "application/json", "Authorization": f"Bearer {sec}"},
                    method="POST",
                )
                with urllib.request.urlopen(req, timeout=5) as r:
                    r.read()
        except Exception as e:
            print(f"[agent] report error: {e}", flush=True)
            itv = 10
        time.sleep(itv)

if __name__ == "__main__":
    main()
PYEOF
chmod 755 /opt/vps-hub-monitor/agent.py

if [[ -n "$DL_URL" ]]; then
  hub_log "下载自定义探针二进制: $DL_URL"
  curl -fsSL "$DL_URL" -o /opt/vps-hub-monitor/agent-bin && chmod 755 /opt/vps-hub-monitor/agent-bin
fi

cat > /etc/systemd/system/vps-hub-monitor-agent.service <<'EOF'
[Unit]
Description=vps-hub monitor telemetry agent
After=network-online.target

[Service]
Type=simple
WorkingDirectory=/opt/vps-hub-monitor
ExecStart=/usr/bin/python3 /opt/vps-hub-monitor/agent.py
Restart=always
RestartSec=5s

[Install]
WantedBy=multi-user.target
EOF

hub_apply_systemd_limits "vps-hub-monitor-agent" "32M" "64M"
systemctl daemon-reload
systemctl enable vps-hub-monitor-agent
hub_log "探针 Agent 安装完成"
