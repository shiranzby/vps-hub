#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

rm -f /etc/nginx/sites-enabled/vps-hub-static.conf /etc/nginx/sites-available/vps-hub-static.conf
if command -v nginx >/dev/null 2>&1 && nginx -t >/dev/null 2>&1; then
  systemctl reload nginx || true
fi
hub_log "static-site Nginx 路由已移除（静态文件目录已保留以防误删）"
