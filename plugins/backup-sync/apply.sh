#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

SCHED="$(hub_cfg backup-sync schedule daily)"
cat > /etc/systemd/system/vps-hub-backup.service <<EOF
[Unit]
Description=vps-hub encrypted backup sync oneshot
After=network-online.target

[Service]
Type=oneshot
Environment=VPS_HUB_DIR=${VPS_HUB_DIR:-/opt/vps-hub}
Environment=VPS_HUB_STATE_FILE=${STATE_FILE}
ExecStart=/usr/local/sbin/vps-hub-backup-sync.sh
EOF

cat > /etc/systemd/system/vps-hub-backup.timer <<EOF
[Unit]
Description=vps-hub periodic encrypted backup timer

[Timer]
OnCalendar=${SCHED}
Persistent=true

[Install]
WantedBy=timers.target
EOF

systemctl daemon-reload
systemctl enable --now vps-hub-backup.timer
hub_log "backup-sync 定时任务已同步 (schedule=${SCHED})"
