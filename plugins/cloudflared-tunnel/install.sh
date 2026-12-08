#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

ARCH="$(hub_arch)"
CUSTOM_URL="$(hub_cfg cloudflared-tunnel binary_url '')"

mkdir -p /etc/cloudflared
if [[ ! -x /usr/local/bin/cloudflared ]]; then
  TMP="$(mktemp -d)"
  trap 'rm -rf "$TMP"' EXIT
  URL="${CUSTOM_URL:-https://github.com/cloudflare/cloudflared/releases/latest/download/cloudflared-linux-${ARCH}}"
  hub_log "下载 cloudflared (${URL})..."
  curl -fsSL "$URL" -o "$TMP/cloudflared"
  install -m 755 "$TMP/cloudflared" /usr/local/bin/cloudflared
fi

hub_log "cloudflared 二进制与 /etc/cloudflared 目录准备完成"
