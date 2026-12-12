#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

ARCH="$(hub_arch)"
VER="${SING_BOX_VERSION:-1.11.4}"

if ! command -v sing-box >/dev/null 2>&1; then
  hub_log "下载 sing-box v${VER} (linux-${ARCH})..."
  TMP="$(mktemp -d)"
  trap 'rm -rf "$TMP"' EXIT
  URL="https://github.com/SagerNet/sing-box/releases/download/v${VER}/sing-box-${VER}-linux-${ARCH}.tar.gz"
  curl -fsSL "$URL" -o "$TMP/sb.tar.gz"
  tar -xzf "$TMP/sb.tar.gz" -C "$TMP"
  install -m 755 "$TMP/sing-box-${VER}-linux-${ARCH}/sing-box" /usr/local/bin/sing-box
fi

mkdir -p /etc/sing-box

# 若关键密钥为空，自动生成并回写到 /etc/vps-hub/vps.json（单一真相源）
python3 - "$STATE_FILE" <<'PYEOF'
import json, os, secrets, subprocess, sys, uuid
path = sys.argv[1]
with open(path, "r", encoding="utf-8") as f:
    st = json.load(f)
cfg = st.setdefault("installed", {}).setdefault("sing-box", {}).setdefault("config", {})
changed = False
if not cfg.get("uuid"):
    cfg["uuid"] = str(uuid.uuid4()); changed = True
if not cfg.get("reality_short_id"):
    cfg["reality_short_id"] = secrets.token_hex(8); changed = True
if not cfg.get("hy2_password"):
    cfg["hy2_password"] = secrets.token_hex(24); changed = True
if not cfg.get("hy2_obfs"):
    cfg["hy2_obfs"] = secrets.token_hex(16); changed = True
if not cfg.get("reality_private_key") or not cfg.get("reality_public_key"):
    out = subprocess.check_output(["sing-box", "generate", "reality-keypair"], text=True)
    for line in out.splitlines():
        if line.startswith("PrivateKey:"):
            cfg["reality_private_key"] = line.split(":", 1)[1].strip()
        elif line.startswith("PublicKey:"):
            cfg["reality_public_key"] = line.split(":", 1)[1].strip()
    changed = True
if changed:
    tmp = path + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(st, f, indent=2, ensure_ascii=False); f.write("\n")
    os.replace(tmp, path)
PYEOF

# 为 Hysteria2 准备自签证书（若未配置外部证书）
if [[ ! -f /etc/sing-box/hy2.crt || ! -f /etc/sing-box/hy2.key ]]; then
  openssl req -x509 -nodes -newkey ec:<(openssl ecparam -name prime256v1) \
    -keyout /etc/sing-box/hy2.key -out /etc/sing-box/hy2.crt \
    -subj "/CN=$(hub_cfg sing-box sni www.apple.com)" -days 3650 2>/dev/null
fi

cat > /etc/systemd/system/sing-box.service <<'EOF'
[Unit]
Description=sing-box multi-protocol proxy
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=/usr/local/bin/sing-box run -c /etc/sing-box/config.json
Restart=always
RestartSec=3s
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
EOF

hub_apply_systemd_limits "sing-box" "96M" "256M" "64MiB" "180MiB"
systemctl daemon-reload
systemctl enable sing-box
hub_log "sing-box 二进制与 systemd 单元安装完成"
