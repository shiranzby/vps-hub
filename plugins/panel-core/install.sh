#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

BIN_DST="/opt/vps-hub/bin/vps-hub-panel"
SRC_DIR="$HUB_DIR/core/panel-core"

if ! command -v go >/dev/null 2>&1; then
  hub_log "未检测到 Go，正在安装 golang..."
  if command -v apt-get >/dev/null 2>&1; then
    apt-get update -qq && apt-get install -y -qq golang-go
  else
    hub_warn "请先安装 Go 1.22+ 后再重试"
    exit 1
  fi
fi

hub_log "编译 panel-core 单二进制..."
(cd "$SRC_DIR" && CGO_ENABLED=0 go build -ldflags="-s -w" -o "$BIN_DST" .)
chmod +x "$BIN_DST"

cat > /etc/systemd/system/vps-hub-panel.service <<EOF
[Unit]
Description=vps-hub modular web panel core
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=${BIN_DST} --hub-dir ${HUB_DIR} --state ${STATE_FILE}
Restart=always
RestartSec=3s
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
EOF

hub_apply_systemd_limits "vps-hub-panel" "96M" "256M" "64MiB" "180MiB"
systemctl daemon-reload
systemctl enable --now vps-hub-panel
hub_log "panel-core 已启动 ($(hub_cfg panel-core listen 127.0.0.1:9506))"
