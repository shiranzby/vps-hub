#!/usr/bin/env bash
set -euo pipefail
python3 - "$1" <<'PYEOF'
import glob, http.cookiejar, json, os, re, subprocess, sys, urllib.parse, urllib.request

with open(sys.argv[1], "r", encoding="utf-8") as f:
    st = json.load(f)
h = st.get("host", {})
c = st.get("installed", {}).get("nps", {}).get("config", {})
port = int(c.get("web_port", 9402))
http_port = int(c.get("http_proxy_port", 9403))
bridge_port = int(c.get("bridge_port", 9502))
bridge_type = str(c.get("bridge_type", "kcp") or "kcp")
npc_timeout = int(c.get("npc_disconnect_timeout", 6) or 6)

public_host = str(c.get("public_host") or "").strip()
if not public_host:
    dom = str(h.get("domain") or "").strip()
    public_host = f"nps.{dom}" if dom else str(h.get("ipv4") or "").strip()

svc_active = subprocess.run(
    ["systemctl", "is-active", "--quiet", "nps"],
    stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL
).returncode == 0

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

cj = http.cookiejar.CookieJar()
op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(cj))
base = f"http://127.0.0.1:{port}"

def post(path, params):
    r = op.open(
        urllib.request.Request(base + path, data=urllib.parse.urlencode(params).encode()),
        timeout=5,
    )
    return json.loads(r.read().decode("utf-8"))

lr = post("/login/verify", {"username": c.get("web_username", "admin"), "password": c.get("web_password", "")})
if lr.get("status") != 1:
    raise SystemExit("NPS API 登录失败，请核对 nps.config.web_password")

# 1. Clients
client_rows = post("/client/list", {"offset": 0, "limit": 500}).get("rows") or []
clients = []
for r in client_rows:
    flow = r.get("Flow") or {}
    clients.append({
        "id": r.get("Id", 0),
        "remark": r.get("Remark", ""),
        "vkey": r.get("VerifyKey", ""),
        "online": bool(r.get("IsConnect")),
        "enabled": bool(r.get("Status", True)),
        "conn_num": int(r.get("NowConn") or 0),
        "in_flow": int(flow.get("InletFlow") or 0),
        "out_flow": int(flow.get("ExportFlow") or 0),
    })

# 2. HTTP/HTTPS domain hosts
host_rows = post("/index/hostlist", {"offset": 0, "limit": 500}).get("rows") or []
tunnels = []
for r in host_rows:
    cli = r.get("Client") or {}
    tunnels.append({
        "id": r.get("Id", 0),
        "client_id": cli.get("Id", 0),
        "client_remark": cli.get("Remark", ""),
        "host": r.get("Host", ""),
        "target": (r.get("Target") or {}).get("TargetStr", ""),
        "scheme": r.get("Scheme", "http"),
        "location": r.get("Location", "/") or "/",
        "remark": r.get("Remark", ""),
        "enabled": not bool(r.get("IsClose")),
        "online": bool(cli.get("IsConnect")),
    })

# 3. TCP / UDP / SOCKS5 port tasks
tasks = []
seen_task_ids = set()
for mode in ("tcp", "udp", "socks5"):
    try:
        rows = post("/index/gettunnel", {"offset": 0, "limit": 500, "type": mode}).get("rows") or []
    except Exception:
        rows = []
    for r in rows:
        tid = int(r.get("Id") or 0)
        if tid in seen_task_ids:
            continue
        seen_task_ids.add(tid)
        cli = r.get("Client") or {}
        tasks.append({
            "id": tid,
            "client_id": cli.get("Id", 0),
            "client_remark": cli.get("Remark", ""),
            "mode": r.get("Mode", mode),
            "port": int(r.get("Port") or 0),
            "target": (r.get("Target") or {}).get("TargetStr", ""),
            "remark": r.get("Remark", ""),
            "enabled": bool(r.get("Status", True)),
            "online": bool(cli.get("IsConnect")),
        })

print(json.dumps({
    "server": {
        "host": public_host,
        "ipv4": str(h.get("ipv4") or ""),
        "bridge_port": bridge_port,
        "bridge_type": bridge_type,
        "http_proxy_port": http_port,
        "web_port": port,
        "npc_disconnect_timeout": npc_timeout,
        "service_active": svc_active,
    },
    "allowed_domains": sorted(allowed),
    "clients": clients,
    "tunnels": tunnels,
    "tasks": tasks,
}, ensure_ascii=False))
PYEOF
