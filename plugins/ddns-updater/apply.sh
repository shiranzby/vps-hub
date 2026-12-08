#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

SCHED="$(hub_cfg ddns-updater schedule '*:0/5')"

cat > /etc/systemd/system/vps-hub-ddns.service <<EOF
[Unit]
Description=vps-hub lightweight multi-provider DDNS updater
After=network-online.target
Wants=network-online.target

[Service]
Type=oneshot
Environment=VPS_HUB_DIR=${HUB_DIR}
Environment=VPS_HUB_STATE_FILE=${STATE_FILE}
ExecStart=/usr/local/sbin/vps-hub-ddns.sh
EOF

if [[ -n "$SCHED" ]]; then
  cat > /etc/systemd/system/vps-hub-ddns.timer <<EOF
[Unit]
Description=vps-hub DDNS periodic timer

[Timer]
OnCalendar=${SCHED}
Persistent=true

[Install]
WantedBy=timers.target
EOF
  systemctl daemon-reload
  systemctl enable --now vps-hub-ddns.timer
else
  systemctl disable --now vps-hub-ddns.timer 2>/dev/null || true
  systemctl daemon-reload
fi

hub_log "ddns-updater 定时任务已同步 (schedule=${SCHED:-disabled})"
