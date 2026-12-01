#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

systemctl disable --now subd 2>/dev/null || true
rm -f /etc/systemd/system/subd.service
rm -rf /etc/systemd/system/subd.service.d
systemctl daemon-reload
hub_log "subd-panel 服务已卸载（/etc/subd 与 /var/lib/nasidx 保留以防误删）"
