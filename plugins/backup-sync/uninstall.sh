#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

systemctl disable --now vps-hub-backup.timer vps-hub-backup.service 2>/dev/null || true
rm -f /etc/systemd/system/vps-hub-backup.timer /etc/systemd/system/vps-hub-backup.service /usr/local/sbin/vps-hub-backup-sync.sh
systemctl daemon-reload
hub_log "backup-sync 已卸载（本地历史备份保留在 /var/backups/vps-hub）"
