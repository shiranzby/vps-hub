#!/usr/bin/env bash
set -euo pipefail
python3 - "$1" <<'PYEOF'
import json, os, sys
st = json.load(open(sys.argv[1], "r", encoding="utf-8"))
c = st.get("installed", {}).get("static-site", {}).get("config", {})
root = c.get("web_root") or "/var/www/vps-hub-static"
files = sorted(os.listdir(root)) if os.path.isdir(root) else []
print(json.dumps({
    "domain": c.get("domain", ""),
    "site_title": c.get("site_title", ""),
    "icp_number": c.get("icp_number", ""),
    "web_root": root,
    "files": files,
    "nginx_enabled": os.path.exists("/etc/nginx/sites-enabled/vps-hub-static.conf"),
}, ensure_ascii=False))
PYEOF
