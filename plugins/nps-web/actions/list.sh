#!/usr/bin/env bash
set -euo pipefail
python3 - "$1" <<'PYEOF'
import glob, http.cookiejar, json, os, re, sys, urllib.parse, urllib.request

with open(sys.argv[1], "r", encoding="utf-8") as f:
    st = json.load(f)
h = st.get("host", {})
c = st.get("installed", {}).get("nps", {}).get("config", {})
port = int(c.get("web_port", 9402))
http_port = int(c.get("http_proxy_port", 9403))

# Dynamically discover allowed Nginx server_names proxying to http_proxy_port
nginx_dir = h.get("nginx_sites_dir") or "/etc/nginx/sites-enabled"
allowed = set()
if os.path.isdir(nginx_dir):
    for fp in glob.glob(os.path.join(nginx_dir, "*")):
        if not os.path.isfile(fp):
            continue
        txt = open(fp, "r", encoding="utf-8", errors="ignore").read()
        for blk in re.split(r"(?=\bserver\s*\{)", txt):
            if f"127.0.0.1:{http_port}" not in blk:
                continue
            for m in re.finditer(r"server_name\s+([^;]+);", blk):
                for tok in m.group(1).split():
                    if tok != "_":
                        allowed.add(tok.lower())

# Read live hosts from NPS management API
cj = http.cookiejar.CookieJar()
op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(cj))
base = f"http://127.0.0.1:{port}"
op.open(urllib.request.Request(
    base + "/login/verify",
    data=urllib.parse.urlencode({"username": c.get("web_username", "admin"), "password": c.get("web_password", "")}).encode(),
), timeout=5)
raw = op.open(urllib.request.Request(
    base + "/index/hostlist",
    data=urllib.parse.urlencode({"offset": 0, "limit": 500}).encode(),
), timeout=5).read().decode("utf-8")
rows = json.loads(raw).get("rows") or []
tunnels = []
for r in rows:
    tunnels.append({
        "id": r.get("Id", 0),
        "client_id": (r.get("Client") or {}).get("Id", 0),
        "host": r.get("Host", ""),
        "target": (r.get("Target") or {}).get("TargetStr", ""),
        "scheme": r.get("Scheme", "http"),
        "location": r.get("Location", "/") or "/",
        "remark": r.get("Remark", ""),
        "enabled": not bool(r.get("IsClose")),
        "online": bool((r.get("Client") or {}).get("IsConnect")),
    })
print(json.dumps({"allowed_domains": sorted(allowed), "tunnels": tunnels}, ensure_ascii=False))
PYEOF
