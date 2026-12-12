#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"
hub_remove_systemd "nps"
hub_log "NPS 服务已移除（/opt/nps/conf 已保留）"
