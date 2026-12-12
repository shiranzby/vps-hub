#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"
systemctl disable --now vps-hub-probe.timer >/dev/null 2>&1 || true
rm -f /etc/systemd/system/vps-hub-probe.timer /etc/systemd/system/vps-hub-probe.service
systemctl daemon-reload >/dev/null 2>&1 || true
hub_log "speed-latency 已卸载"
