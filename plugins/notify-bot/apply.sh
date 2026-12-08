#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

SCHED="$(hub_cfg notify-bot check_schedule '*-*-* 09:00:00')"
cat > /etc/systemd/system/vps-hub-doctor-notify.service <<EOF
[Unit]
Description=vps-hub doctor check with alert notification
After=network-online.target

[Service]
Type=oneshot
Environment=VPS_HUB_DIR=${VPS_HUB_DIR:-/opt/vps-hub}
Environment=VPS_HUB_STATE_FILE=${STATE_FILE}
ExecStart=/bin/bash -c 'OUT="\$(bash ${VPS_HUB_DIR:-/opt/vps-hub}/bin/vpsctl doctor 2>&1)" || /usr/local/bin/vps-hub-notify "VPS 体检异常告警" "\$OUT"'
EOF

if [[ -n "$SCHED" ]]; then
  cat > /etc/systemd/system/vps-hub-doctor-notify.timer <<EOF
[Unit]
Description=vps-hub periodic doctor alert timer

[Timer]
OnCalendar=${SCHED}
Persistent=true

[Install]
WantedBy=timers.target
EOF
  systemctl daemon-reload
  systemctl enable --now vps-hub-doctor-notify.timer
else
  systemctl disable --now vps-hub-doctor-notify.timer 2>/dev/null || true
fi
hub_log "notify-bot 定时告警已同步 (schedule=${SCHED:-disabled})"
