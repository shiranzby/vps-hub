#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

ARCH="$(hub_arch)"
VER="${NPS_VERSION:-0.26.39}"

mkdir -p /opt/nps/conf
if [[ ! -x /opt/nps/nps ]]; then
  hub_log "下载 NPS v${VER} (linux_${ARCH})..."
  TMP="$(mktemp -d)"
  trap 'rm -rf "$TMP"' EXIT
  URL="https://github.com/yisier/nps/releases/download/v${VER}/linux_${ARCH}_server.tar.gz"
  curl -fsSL "$URL" -o "$TMP/nps.tar.gz"
  tar -xzf "$TMP/nps.tar.gz" -C "$TMP"
  install -m 755 "$TMP/nps" /opt/nps/nps
  [[ -d "$TMP/conf" && ! -f /opt/nps/conf/nps.conf ]] && cp -rn "$TMP/conf/." /opt/nps/conf/
fi

# 若管理密码为空，自动生成并回写 vps.json
python3 - "$STATE_FILE" <<'PYEOF'
import json, os, secrets, sys
path = sys.argv[1]
with open(path, "r", encoding="utf-8") as f:
    st = json.load(f)
cfg = st.setdefault("installed", {}).setdefault("nps", {}).setdefault("config", {})
if not cfg.get("web_password"):
    cfg["web_password"] = secrets.token_hex(12)
    tmp = path + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(st, f, indent=2, ensure_ascii=False); f.write("\n")
    os.replace(tmp, path)
PYEOF

cat > /etc/systemd/system/nps.service <<'EOF'
[Unit]
Description=NPS server managed by vps-hub
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
WorkingDirectory=/opt/nps
ExecStart=/opt/nps/nps
Restart=always
RestartSec=3s
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
EOF

hub_apply_systemd_limits "nps" "64M" "160M" "40MiB" "120MiB"
systemctl daemon-reload
systemctl enable nps
hub_log "NPS 安装完成"
