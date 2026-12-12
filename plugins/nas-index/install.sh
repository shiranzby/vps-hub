#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

mkdir -p /var/lib/nasidx
hub_log "nas-index 数据目录已就绪 (/var/lib/nasidx)"
