#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"
systemctl disable --now wg-quick@wg0 >/dev/null 2>&1 || true
hub_log "WireGuard wg0 已停用（配置保留在 /etc/wireguard）"
