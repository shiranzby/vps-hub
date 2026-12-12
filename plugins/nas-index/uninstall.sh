#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

hub_log "nas-index 插件已卸载（保留 /var/lib/nasidx 历史数据目录）"
