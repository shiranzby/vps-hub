#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

ARCH="$(hub_arch)"
VER="${RUSTDESK_SERVER_VERSION:-1.1.14}"
mkdir -p /opt/rustdesk

if [[ ! -x /opt/rustdesk/hbbs || ! -x /opt/rustdesk/hbbr ]]; then
  hub_log "下载 RustDesk Server v${VER} (${ARCH})..."
  TMP="$(mktemp -d)"
  trap 'rm -rf "$TMP"' EXIT
  URL="https://github.com/rustdesk/rustdesk-server/releases/download/${VER}/rustdesk-server-linux-${ARCH}.zip"
  curl -fsSL "$URL" -o "$TMP/rd.zip"
  python3 -c "import zipfile,sys; zipfile.ZipFile(sys.argv[1]).extractall(sys.argv[2])" "$TMP/rd.zip" "$TMP/out"
  find "$TMP/out" -name hbbs -exec install -m 755 {} /opt/rustdesk/hbbs \;
  find "$TMP/out" -name hbbr -exec install -m 755 {} /opt/rustdesk/hbbr \;
fi

hub_log "RustDesk Server 二进制部署完成"
