#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

ARCH="$(hub_arch)"
VER="${CADDY_VERSION:-2.8.4}"
mkdir -p /etc/caddy /var/lib/caddy
if ! command -v caddy >/dev/null 2>&1; then
  TMP="$(mktemp -d)"
  trap 'rm -rf "$TMP"' EXIT
  URL="https://github.com/caddyserver/caddy/releases/download/v${VER}/caddy_${VER}_linux_${ARCH}.tar.gz"
  hub_log "下载 Caddy v${VER} (linux_${ARCH})..."
  curl -fsSL "$URL" -o "$TMP/caddy.tar.gz"
  tar -xzf "$TMP/caddy.tar.gz" -C "$TMP"
  install -m 755 "$TMP/caddy" /usr/local/bin/caddy
fi

cat > /etc/systemd/system/caddy.service <<'EOF'
[Unit]
Description=Caddy automatic HTTPS proxy (vps-hub)
After=network-online.target
Wants=network-online.target

[Service]
Type=notify
ExecStart=/usr/local/bin/caddy run --environ --config /etc/caddy/Caddyfile
ExecReload=/usr/local/bin/caddy reload --config /etc/caddy/Caddyfile --force
Restart=always
RestartSec=3s
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
EOF

hub_apply_systemd_limits "caddy" "64M" "160M" "48MiB" "128MiB"
systemctl daemon-reload
systemctl enable caddy
hub_log "caddy-proxy 安装完成"
