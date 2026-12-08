#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

nft delete table inet vps_hub_fw 2>/dev/null || true
rm -f /etc/nftables.d/vps-hub.nft /etc/ssh/sshd_config.d/99-vps-hub-hardening.conf
hub_log "firewall-hardening 规则已移除"
