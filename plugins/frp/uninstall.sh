#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

hub_remove_systemd "frps"
hub_log "frps 服务已移除（/etc/frp/frps.toml 已保留）"
