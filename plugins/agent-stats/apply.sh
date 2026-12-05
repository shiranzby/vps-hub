#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

mkdir -p /var/lib/agentstats
if [[ -x "${VPS_HUB_DIR:-/opt/vps-hub}/plugins/subd-panel/apply.sh" ]] && [[ -f /etc/subd/config.json ]]; then
  bash "${VPS_HUB_DIR:-/opt/vps-hub}/plugins/subd-panel/apply.sh" "$STATE_FILE"
fi
hub_log "agent-stats 已同步至 subd-panel"
