#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

python3 - "$STATE_FILE" <<'PYEOF'
import json, os, sys
st = json.load(open(sys.argv[1], "r", encoding="utf-8"))
c = st.get("installed", {}).get("easytier", {}).get("config", {})
port = int(c.get("port", 11010))
ws = int(c.get("ws_port", 11012))
toml = f"""hostname = "{c.get('hostname', 'vps-et')}"
instance_name = "{c.get('hostname', 'vps-et')}"
dhcp = false
ipv4 = "{c.get('ipv4', '10.88.88.1')}"
listeners = [
  "tcp://0.0.0.0:{port}",
  "udp://0.0.0.0:{port}",
  "ws://0.0.0.0:{ws}"
]
rpc_portal = "127.0.0.1:15888"

[network_identity]
network_name = "{c.get('network_name', 'my-mesh')}"
network_secret = "{c.get('network_secret', '')}"

[flags]
enable_encryption = true
enable_ipv6 = true
enable_kcp_proxy = {str(bool(c.get('enable_kcp_proxy', False))).lower()}
relay_all_peer_rpc = {str(bool(c.get('relay_all_peer_rpc', True))).lower()}
latency_first = true
"""
os.makedirs("/opt/easytier", exist_ok=True)
with open("/opt/easytier/config.toml.tmp", "w", encoding="utf-8") as f:
    f.write(toml)
os.replace("/opt/easytier/config.toml.tmp", "/opt/easytier/config.toml")
PYEOF

hub_apply_systemd_limits "easytier" "96M" "256M"
systemctl daemon-reload
systemctl restart easytier
hub_log "EasyTier 配置已同步并重启"
