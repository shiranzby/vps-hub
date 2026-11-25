#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

hub_apply_systemd_limits "vps-hub-panel" "96M" "256M" "64MiB" "180MiB"
systemctl daemon-reload
systemctl restart vps-hub-panel
hub_log "panel-core 已按 vps.json 重新加载"
