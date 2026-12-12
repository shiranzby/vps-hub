#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

hub_remove_systemd cloudflared
rm -f /etc/cloudflared/token.env
hub_log "cloudflared-tunnel 已卸载"
