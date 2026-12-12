#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

systemctl disable --now vps-hub-acme-renew.timer vps-hub-acme-renew.service 2>/dev/null || true
rm -f /etc/systemd/system/vps-hub-acme-renew.timer /etc/systemd/system/vps-hub-acme-renew.service
systemctl daemon-reload 2>/dev/null || true
hub_log "acme-multi-dns 定时器已卸载（凭据文件保留在 secrets_dir）"
