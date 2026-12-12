#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

systemctl disable --now vps-hub-ddns.timer vps-hub-ddns.service 2>/dev/null || true
rm -f /etc/systemd/system/vps-hub-ddns.timer /etc/systemd/system/vps-hub-ddns.service /usr/local/sbin/vps-hub-ddns.sh
systemctl daemon-reload 2>/dev/null || true
hub_log "ddns-updater 已卸载"
