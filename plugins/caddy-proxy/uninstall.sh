#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

hub_remove_systemd "caddy"
hub_log "caddy-proxy 服务已移除（/etc/caddy/Caddyfile 已保留）"
