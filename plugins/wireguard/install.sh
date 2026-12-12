#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

if ! command -v wg >/dev/null 2>&1; then
  hub_log "安装 wireguard-tools..."
  if command -v apt-get >/dev/null 2>&1; then
    apt-get update -qq && apt-get install -y -qq wireguard-tools iproute2 iptables
  else
    hub_warn "请手动安装 wireguard-tools"
    exit 1
  fi
fi

mkdir -p /etc/wireguard
chmod 700 /etc/wireguard

python3 - "$STATE_FILE" <<'PYEOF'
import json, os, subprocess, sys
path = sys.argv[1]
st = json.load(open(path, "r", encoding="utf-8"))
cfg = st.setdefault("installed", {}).setdefault("wireguard", {}).setdefault("config", {})
if not cfg.get("private_key"):
    priv = subprocess.check_output(["wg", "genkey"], text=True).strip()
    pub = subprocess.check_output(["wg", "pubkey"], input=priv + "\n", text=True).strip()
    cfg["private_key"] = priv
    cfg["public_key"] = pub
    with open(path + ".tmp", "w", encoding="utf-8") as f:
        json.dump(st, f, indent=2, ensure_ascii=False); f.write("\n")
    os.replace(path + ".tmp", path)
PYEOF

sysctl -w net.ipv4.ip_forward=1 >/dev/null 2>&1 || true
echo "net.ipv4.ip_forward=1" > /etc/sysctl.d/99-vps-hub-wg.conf
hub_log "WireGuard 安装完成"
