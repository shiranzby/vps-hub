#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

systemctl disable --now vps-hub-doctor-notify.timer vps-hub-doctor-notify.service 2>/dev/null || true
rm -f /etc/systemd/system/vps-hub-doctor-notify.timer /etc/systemd/system/vps-hub-doctor-notify.service /usr/local/bin/vps-hub-notify
systemctl daemon-reload
hub_log "notify-bot 已卸载"
