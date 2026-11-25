#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

ITV="$(hub_cfg speed-latency interval_min 30)"
cat > /etc/systemd/system/vps-hub-probe.timer <<EOF
[Unit]
Description=vps-hub periodic latency probe timer

[Timer]
OnBootSec=1min
OnUnitActiveSec=${ITV}min
AccuracySec=1min

[Install]
WantedBy=timers.target
EOF

systemctl daemon-reload
systemctl enable --now vps-hub-probe.timer
python3 /opt/vps-hub-probe/probe.py "$STATE_FILE" >/dev/null 2>&1 || true
hub_log "speed-latency 定时器已同步 (每 ${ITV} 分钟采集一次)"
