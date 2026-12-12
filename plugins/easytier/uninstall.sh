#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"
hub_remove_systemd "easytier"
hub_log "EasyTier 服务已移除（/opt/easytier/config.toml 已保留）"
