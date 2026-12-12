#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

hub_log "agent-stats 插件已卸载（保留 /var/lib/agentstats 历史统计数据）"
