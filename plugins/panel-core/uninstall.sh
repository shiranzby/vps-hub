#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"
hub_remove_systemd "vps-hub-panel"
rm -f /opt/vps-hub/bin/vps-hub-panel
hub_log "panel-core 已卸载"
