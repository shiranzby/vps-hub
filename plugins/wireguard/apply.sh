#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

python3 - "$STATE_FILE" <<'PYEOF'
import json, os, sys
st = json.load(open(sys.argv[1], "r", encoding="utf-8"))
c = st.get("installed", {}).get("wireguard", {}).get("config", {})
lines = [
    "[Interface]",
    f"Address = {c.get('address', '10.66.66.1/24')}",
    f"ListenPort = {int(c.get('listen_port', 51820))}",
    f"PrivateKey = {c.get('private_key', '')}",
    "PostUp = iptables -A FORWARD -i %i -j ACCEPT; iptables -A FORWARD -o %i -j ACCEPT",
    "PostDown = iptables -D FORWARD -i %i -j ACCEPT; iptables -D FORWARD -o %i -j ACCEPT",
    "",
]
raw_peers = c.get("peers_json", "[]")
try:
    peers = json.loads(raw_peers) if isinstance(raw_peers, str) else (raw_peers or [])
except Exception:
    peers = []
for p in peers:
    if not isinstance(p, dict) or not p.get("public_key"):
        continue
    lines += [
        f"# {p.get('name', 'peer')}",
        "[Peer]",
        f"PublicKey = {p['public_key']}",
        f"AllowedIPs = {p.get('allowed_ips', '10.66.66.2/32')}",
        "",
    ]
os.makedirs("/etc/wireguard", exist_ok=True)
with open("/etc/wireguard/wg0.conf.tmp", "w", encoding="utf-8") as f:
    f.write("\n".join(lines))
os.chmod("/etc/wireguard/wg0.conf.tmp", 0o600)
os.replace("/etc/wireguard/wg0.conf.tmp", "/etc/wireguard/wg0.conf")
PYEOF

systemctl enable wg-quick@wg0
systemctl restart wg-quick@wg0
hub_log "WireGuard wg0 配置已同步并重启"
