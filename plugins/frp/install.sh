#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

ARCH="$(hub_arch)"
VER="${FRP_VERSION:-0.61.1}"
CUSTOM_URL="$(hub_cfg frp binary_url "")"

mkdir -p /etc/frp
if [[ ! -x /usr/local/bin/frps ]]; then
  TMP="$(mktemp -d)"
  trap 'rm -rf "$TMP"' EXIT
  URL="${CUSTOM_URL:-https://github.com/fatedier/frp/releases/download/v${VER}/frp_${VER}_linux_${ARCH}.tar.gz}"
  hub_log "下载 frps (${URL})..."
  curl -fsSL "$URL" -o "$TMP/frp.tar.gz"
  tar -xzf "$TMP/frp.tar.gz" -C "$TMP"
  BIN="$(find "$TMP" -maxdepth 3 -type f -name frps | head -n 1)"
  [[ -n "$BIN" ]] || { echo "未在归档中找到 frps" >&2; exit 1; }
  install -m 755 "$BIN" /usr/local/bin/frps
fi

# Auto-generate strong random secrets when omitted (zero hardcoded passwords)
python3 - "$STATE_FILE" <<'PYEOF'
import json, os, secrets, sys
path = sys.argv[1]
st = json.load(open(path, "r", encoding="utf-8"))
cfg = st.setdefault("installed", {}).setdefault("frp", {}).setdefault("config", {})
changed = False
if not cfg.get("auth_token"):
    cfg["auth_token"] = secrets.token_urlsafe(24); changed = True
if not cfg.get("dashboard_pwd"):
    cfg["dashboard_pwd"] = secrets.token_hex(12); changed = True
if changed:
    with open(path + ".tmp", "w", encoding="utf-8") as f:
        json.dump(st, f, indent=2, ensure_ascii=False); f.write("\n")
    os.replace(path + ".tmp", path)
PYEOF

cat > /etc/systemd/system/frps.service <<'EOF'
[Unit]
Description=FRP server managed by vps-hub
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=/usr/local/bin/frps -c /etc/frp/frps.toml
Restart=always
RestartSec=3s
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
EOF

hub_apply_systemd_limits "frps" "48M" "128M" "32MiB" "96MiB"
systemctl daemon-reload
systemctl enable frps
hub_log "frps 安装完成"
