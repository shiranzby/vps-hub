#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

python3 - "$STATE_FILE" <<'PYEOF'
import json, os, secrets, sys
path = sys.argv[1]
st = json.load(open(path, "r", encoding="utf-8"))
c = st.setdefault("installed", {}).setdefault("frp", {}).setdefault("config", {})
changed = False
if not c.get("auth_token"):
    c["auth_token"] = secrets.token_urlsafe(24); changed = True
if not c.get("dashboard_pwd"):
    c["dashboard_pwd"] = secrets.token_hex(12); changed = True
if changed:
    with open(path + ".tmp", "w", encoding="utf-8") as f:
        json.dump(st, f, indent=2, ensure_ascii=False); f.write("\n")
    os.replace(path + ".tmp", path)

lines = [
    "# Managed declaratively by vps-hub plugin: frp",
    f'bindAddr = "0.0.0.0"',
    f"bindPort = {int(c.get('bind_port', 7000))}",
]
kcp = int(c.get("kcp_bind_port", 0) or 0)
quic = int(c.get("quic_bind_port", 0) or 0)
if kcp > 0:
    lines.append(f"kcpBindPort = {kcp}")
if quic > 0:
    lines.append(f"quicBindPort = {quic}")
vhost_http = int(c.get("vhost_http_port", 9413) or 0)
if vhost_http > 0:
    lines.append(f"vhostHTTPPort = {vhost_http}")

lines += [
    "",
    'auth.method = "token"',
    f'auth.token = "{c["auth_token"]}"',
    "",
    'webServer.addr = "127.0.0.1"',
    f"webServer.port = {int(c.get('dashboard_port', 7500))}",
    f'webServer.user = "{c.get("dashboard_user", "admin")}"',
    f'webServer.password = "{c["dashboard_pwd"]}"',
]
os.makedirs("/etc/frp", exist_ok=True)
dst = "/etc/frp/frps.toml"
open(dst + ".tmp", "w", encoding="utf-8").write("\n".join(lines) + "\n")
os.chmod(dst + ".tmp", 0o600)
os.replace(dst + ".tmp", dst)
PYEOF

hub_apply_systemd_limits "frps" "48M" "128M" "32MiB" "96MiB"
systemctl daemon-reload
systemctl restart frps
hub_log "frps 配置已同步并重启"
