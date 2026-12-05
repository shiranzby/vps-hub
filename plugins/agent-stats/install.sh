#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

mkdir -p /var/lib/agentstats
hub_log "agent-stats 数据目录已就绪 (/var/lib/agentstats)"
