#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

systemctl disable --now vps-hub-zram.service 2>/dev/null || true
rm -f /etc/systemd/system/vps-hub-zram.service /etc/sysctl.d/99-vps-hub-tuner.conf /usr/local/sbin/vps-hub-zram.sh
systemctl daemon-reload
sysctl --system >/dev/null 2>&1 || true
hub_log "swap-zram-tuner 已卸载并清理"
