#!/usr/bin/env bash
set -euo pipefail
python3 - "$1" <<'PYEOF'
import base64, json, sys, urllib.request
st = json.load(open(sys.argv[1], "r", encoding="utf-8"))
h = st.get("host", {})
c = st.get("installed", {}).get("frp", {}).get("config", {})
addr = (h.get("domain") or h.get("ipv4") or "127.0.0.1").strip()
port = int(c.get("dashboard_port", 7500))
user = str(c.get("dashboard_user", "admin"))
pwd = str(c.get("dashboard_pwd", ""))
auth = base64.b64encode(f"{user}:{pwd}".encode()).decode()
info = {}
try:
    req = urllib.request.Request(f"http://127.0.0.1:{port}/api/serverinfo", headers={"Authorization": "Basic " + auth})
    with urllib.request.urlopen(req, timeout=4) as r:
        info = json.loads(r.read().decode())
except Exception as e:
    info = {"error": str(e)}

frpc_sample = f'''serverAddr = "{addr}"
serverPort = {int(c.get("bind_port", 7000))}
transport.protocol = "quic"
auth.method = "token"
auth.token = "{c.get("auth_token", "")}"
'''
print(json.dumps({"server_info": info, "frpc_template": frpc_sample}, ensure_ascii=False))
PYEOF
