#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

RELAY_HOST="$(hub_cfg rustdesk relay_host "")"
[[ -z "$RELAY_HOST" ]] && RELAY_HOST="$(hub_cfg host domain "")"
[[ -z "$RELAY_HOST" ]] && RELAY_HOST="$(hub_cfg host ipv4 "127.0.0.1")"
RELAY_PORT="$(hub_cfg rustdesk relay_port 21117)"
KEY_ONLY="$(hub_cfg rustdesk key_only true)"
ALWAYS_RELAY="$(hub_cfg rustdesk always_use_relay true)"

KFLAG=""
[[ "$KEY_ONLY" == "true" ]] && KFLAG="-k _"
RELAY_ENV="N"
[[ "$ALWAYS_RELAY" == "true" ]] && RELAY_ENV="Y"

cat > /etc/systemd/system/rustdesk-hbbr.service <<EOF
[Unit]
Description=RustDesk Relay Server (hbbr)
After=network-online.target

[Service]
Type=simple
WorkingDirectory=/opt/rustdesk
ExecStart=/opt/rustdesk/hbbr ${KFLAG}
Restart=always
RestartSec=3s

[Install]
WantedBy=multi-user.target
EOF

cat > /etc/systemd/system/rustdesk-hbbs.service <<EOF
[Unit]
Description=RustDesk ID Server (hbbs)
After=network-online.target rustdesk-hbbr.service

[Service]
Type=simple
WorkingDirectory=/opt/rustdesk
Environment=ALWAYS_USE_RELAY=${RELAY_ENV}
ExecStart=/opt/rustdesk/hbbs -r ${RELAY_HOST}:${RELAY_PORT} ${KFLAG}
Restart=always
RestartSec=3s

[Install]
WantedBy=multi-user.target
EOF

hub_apply_systemd_limits "rustdesk-hbbs" "64M" "128M"
hub_apply_systemd_limits "rustdesk-hbbr" "64M" "128M"
systemctl daemon-reload
systemctl enable --now rustdesk-hbbr rustdesk-hbbs
systemctl restart rustdesk-hbbr rustdesk-hbbs
hub_log "RustDesk (hbbs/hbbr) 已同步并重启 (relay=${RELAY_HOST})"
