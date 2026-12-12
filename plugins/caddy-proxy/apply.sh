#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

python3 - "$STATE_FILE" <<'PYEOF'
import json, os, sys
st = json.load(open(sys.argv[1], "r", encoding="utf-8"))
c = st.get("installed", {}).get("caddy-proxy", {}).get("config", {})
infra = st.get("infra", {})
email = str(c.get("acme_email") or "").strip()
hport = int(c.get("https_port") or 443)

lines = ["# Managed declaratively by vps-hub plugin: caddy-proxy", "{"]
if email:
    lines.append(f"    email {email}")
if hport != 443:
    lines.append(f"    https_port {hport}")
lines += ["}", ""]

for d in infra.get("domains", []):
    for rt in d.get("routes", []):
        rhost = str(rt.get("host") or "").strip().lower()
        upstream = str(rt.get("upstream") or "").strip()
        root = str(rt.get("root") or "").strip()
        if not rhost or (not upstream and not root):
            continue
        lines.append(f"{rhost} {{")
        if root:
            lines.append(f"    root * {root}")
            lines.append("    file_server")
        else:
            lines.append(f"    reverse_proxy {upstream}")
        lines += ["}", ""]

os.makedirs("/etc/caddy", exist_ok=True)
dst = "/etc/caddy/Caddyfile"
open(dst + ".tmp", "w", encoding="utf-8").write("\n".join(lines))
os.replace(dst + ".tmp", dst)
PYEOF

caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
systemctl reload-or-restart caddy
hub_log "caddy-proxy Caddyfile 已校验并生效"
