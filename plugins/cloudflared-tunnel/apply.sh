#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

MODE="$(hub_cfg cloudflared-tunnel mode 'token')"
TOKEN="$(hub_cfg cloudflared-tunnel tunnel_token '')"
CFG_PATH="$(hub_cfg cloudflared-tunnel config_path '/etc/cloudflared/config.yml')"
PROTO="$(hub_cfg cloudflared-tunnel protocol 'auto')"
METRICS="$(hub_cfg cloudflared-tunnel metrics_listen '127.0.0.1:20241')"
EXTRA_ARGS="$(hub_cfg cloudflared-tunnel extra_args '')"

mkdir -p /etc/cloudflared
TOKEN_ENV="/etc/cloudflared/token.env"

COMMON_ARGS="--no-autoupdate"
if [[ -n "$PROTO" && "$PROTO" != "auto" ]]; then
  COMMON_ARGS+=" --protocol ${PROTO}"
fi
if [[ -n "$METRICS" ]]; then
  COMMON_ARGS+=" --metrics ${METRICS}"
fi
if [[ -n "$EXTRA_ARGS" ]]; then
  COMMON_ARGS+=" ${EXTRA_ARGS}"
fi

READY=0
ENV_LINE=""
EXEC_CMD=""

if [[ "$MODE" == "config" ]]; then
  EXEC_CMD="/usr/local/bin/cloudflared ${COMMON_ARGS} --config ${CFG_PATH} tunnel run"
  if [[ -f "$CFG_PATH" ]]; then
    READY=1
  else
    hub_warn "cloudflared config 模式缺少配置文件 ${CFG_PATH}，已生成 systemd 单元但暂不启动"
  fi
else
  if [[ -n "$TOKEN" ]]; then
    umask 077
    printf 'TUNNEL_TOKEN=%s\n' "$TOKEN" > "${TOKEN_ENV}.tmp"
    chmod 600 "${TOKEN_ENV}.tmp"
    mv -f "${TOKEN_ENV}.tmp" "$TOKEN_ENV"
    hub_log "已更新 ${TOKEN_ENV} (chmod 600)"
  fi
  ENV_LINE="EnvironmentFile=-${TOKEN_ENV}"
  EXEC_CMD="/usr/local/bin/cloudflared ${COMMON_ARGS} tunnel run"
  if [[ -s "$TOKEN_ENV" ]] && grep -q '^TUNNEL_TOKEN=.\+' "$TOKEN_ENV"; then
    READY=1
  else
    hub_warn "cloudflared token 模式尚未配置 tunnel_token，已生成 systemd 单元但暂不启动"
  fi
fi

cat > /etc/systemd/system/cloudflared.service <<EOF
[Unit]
Description=Cloudflare Tunnel daemon managed by vps-hub
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
${ENV_LINE}
ExecStart=${EXEC_CMD}
Restart=on-failure
RestartSec=5s
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
EOF

hub_apply_systemd_limits "cloudflared" "48M" "128M" "32MiB" "96MiB"
systemctl daemon-reload
if [[ "$READY" -eq 1 ]]; then
  systemctl enable cloudflared
  systemctl restart cloudflared
  hub_log "cloudflared 已启动 (mode=${MODE}, protocol=${PROTO})"
else
  systemctl enable cloudflared >/dev/null 2>&1 || true
fi
