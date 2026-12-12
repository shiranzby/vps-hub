#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"
hub_remove_systemd "sing-box"
hub_log "sing-box 服务已移除（配置保留在 /etc/sing-box）"
