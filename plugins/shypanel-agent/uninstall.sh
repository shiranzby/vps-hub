#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"
hub_remove_systemd "vps-hub-monitor-agent"
hub_log "探针 Agent 已卸载"
