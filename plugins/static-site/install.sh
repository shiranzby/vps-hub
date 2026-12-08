#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

mkdir -p "$(hub_cfg static-site web_root /var/www/vps-hub-static)"
hub_log "static-site 初始化完成（零常驻进程、0 MB 额外内存）"
