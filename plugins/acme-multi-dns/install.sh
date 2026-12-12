#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

SECRETS_DIR="$(hub_cfg host secrets_dir /root/.secrets)"
mkdir -p "$SECRETS_DIR"
chmod 700 "$SECRETS_DIR"

if ! command -v certbot >/dev/null 2>&1; then
  if command -v apt-get >/dev/null 2>&1; then
    hub_log "安装 certbot..."
    apt-get update -qq
    apt-get install -y -qq certbot
  else
    hub_warn "未检测到 certbot 且系统无 apt-get，请手动安装 certbot"
  fi
fi

hub_log "acme-multi-dns 基础环境准备完成 (secrets_dir=${SECRETS_DIR})"
