#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"
hub_remove_systemd "rustdesk-hbbs"
hub_remove_systemd "rustdesk-hbbr"
hub_log "RustDesk 服务已移除（密钥保留在 /opt/rustdesk）"
