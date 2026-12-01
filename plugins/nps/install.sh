#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

ARCH="$(hub_arch)"
VER="${NPS_VERSION:-0.26.39}"
CUSTOM_URL="${NPS_BINARY_URL:-}"
if [[ -z "$CUSTOM_URL" && -f "$STATE_FILE" ]]; then
  CUSTOM_URL="$(python3 -c 'import json,sys; st=json.load(open(sys.argv[1],encoding="utf-8")); print((st.get("installed",{}).get("nps",{}).get("config",{}).get("binary_url") or "").strip())' "$STATE_FILE" 2>/dev/null || true)"
fi

mkdir -p /opt/nps/conf
if [[ ! -x /opt/nps/nps || "${NPS_FORCE_REINSTALL:-0}" == "1" ]]; then
  TMP="$(mktemp -d)"
  trap 'rm -rf "$TMP"' EXIT
  if [[ -n "$CUSTOM_URL" ]]; then
    hub_log "从自定义地址下载 NPS: ${CUSTOM_URL}"
    curl -fsSL "$CUSTOM_URL" -o "$TMP/nps.pkg"
    if [[ "$CUSTOM_URL" == *.tar.gz || "$CUSTOM_URL" == *.tgz ]]; then
      tar -xzf "$TMP/nps.pkg" -C "$TMP"
      BIN="$(find "$TMP" -maxdepth 3 -type f -name nps | head -n 1)"
      [[ -n "$BIN" ]] || { echo "压缩包中未找到 nps 二进制" >&2; exit 1; }
      install -m 755 "$BIN" /opt/nps/nps
      [[ -d "$TMP/conf" && ! -f /opt/nps/conf/nps.conf ]] && cp -rn "$TMP/conf/." /opt/nps/conf/
    else
      install -m 755 "$TMP/nps.pkg" /opt/nps/nps
    fi
  else
    hub_log "下载 NPS v${VER} (linux_${ARCH})..."
    URL="https://github.com/yisier/nps/releases/download/v${VER}/linux_${ARCH}_server.tar.gz"
    curl -fsSL "$URL" -o "$TMP/nps.tar.gz"
    tar -xzf "$TMP/nps.tar.gz" -C "$TMP"
    install -m 755 "$TMP/nps" /opt/nps/nps
    [[ -d "$TMP/conf" && ! -f /opt/nps/conf/nps.conf ]] && cp -rn "$TMP/conf/." /opt/nps/conf/
  fi
fi

# 确保数据文件存在（不覆盖已有备份还原文件）
for f in clients.json hosts.json tasks.json; do
  [[ -f "/opt/nps/conf/$f" ]] || touch "/opt/nps/conf/$f"
done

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
