#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

ARCH="$(uname -m)"
VER="${EASYTIER_VERSION:-2.6.4}"
mkdir -p /opt/easytier

if [[ ! -x /opt/easytier/easytier-core ]]; then
  hub_log "下载 EasyTier v${VER} (linux-${ARCH})..."
  TMP="$(mktemp -d)"
  trap 'rm -rf "$TMP"' EXIT
  URL="https://github.com/EasyTier/EasyTier/releases/download/v${VER}/easytier-linux-${ARCH}-v${VER}.zip"
  curl -fsSL "$URL" -o "$TMP/et.zip"
  python3 -c "import zipfile,sys; zipfile.ZipFile(sys.argv[1]).extractall(sys.argv[2])" "$TMP/et.zip" "$TMP/out"
  find "$TMP/out" -name easytier-core -exec install -m 755 {} /opt/easytier/easytier-core \;
  find "$TMP/out" -name easytier-cli -exec install -m 755 {} /opt/easytier/easytier-cli \;
fi

python3 - "$STATE_FILE" <<'PYEOF'
import json, os, secrets, sys
path = sys.argv[1]
st = json.load(open(path, "r", encoding="utf-8"))
cfg = st.setdefault("installed", {}).setdefault("easytier", {}).setdefault("config", {})
if not cfg.get("network_secret"):
    cfg["network_secret"] = secrets.token_hex(10)
    with open(path + ".tmp", "w", encoding="utf-8") as f:
        json.dump(st, f, indent=2, ensure_ascii=False); f.write("\n")
    os.replace(path + ".tmp", path)
PYEOF

cat > /etc/systemd/system/easytier.service <<'EOF'
[Unit]
Description=EasyTier mesh server managed by vps-hub
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
WorkingDirectory=/opt/easytier
ExecStart=/opt/easytier/easytier-core -c /opt/easytier/config.toml
Restart=always
RestartSec=3s
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
EOF

hub_apply_systemd_limits "easytier" "96M" "256M"
systemctl daemon-reload
systemctl enable easytier
hub_log "EasyTier 安装完成"
