#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

if ! command -v nft >/dev/null 2>&1; then
  if command -v apt-get >/dev/null 2>&1; then
    apt-get update -qq && apt-get install -y -qq nftables
  else
    hub_warn "请手动安装 nftables"
    exit 1
  fi
fi
mkdir -p /etc/nftables.d
systemctl enable nftables >/dev/null 2>&1 || true
hub_log "firewall-hardening (nftables) 安装完成"
