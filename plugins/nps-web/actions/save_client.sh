#!/usr/bin/env bash
set -euo pipefail
python3 - "$1" <<'PYEOF'
import http.cookiejar, json, secrets, sys, urllib.parse, urllib.request

with open(sys.argv[1], "r", encoding="utf-8") as f:
    st = json.load(f)
c = st.get("installed", {}).get("nps", {}).get("config", {})
req = json.loads(sys.stdin.read() or "{}")

cj = http.cookiejar.CookieJar()
op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(cj))
base = f"http://127.0.0.1:{int(c.get('web_port', 9402))}"

def post(path, params):
    r = op.open(urllib.request.Request(base + path, data=urllib.parse.urlencode(params).encode()), timeout=8)
    return json.loads(r.read().decode("utf-8"))

lr = post("/login/verify", {"username": c.get("web_username", "admin"), "password": c.get("web_password", "")})
if lr.get("status") != 1:
    raise SystemExit("NPS API 登录失败")

cid = int(req.get("id") or 0)
vkey = str(req.get("vkey") or "").strip() or secrets.token_hex(12)
form = {
    "remark": str(req.get("remark") or "").strip(),
    "u": "",
    "p": "",
    "vkey": vkey,
    "config_conn_allow": "1",
    "compress": "1",
    "crypt": "1",
    "rate_limit": "0",
    "flow_limit": "0",
    "max_conn": "0",
    "max_tunnel": "0",
}
if cid > 0:
    form["id"] = str(cid)
    res = post("/client/edit", form)
else:
    res = post("/client/add", form)
if res.get("status") != 1:
    raise SystemExit(res.get("msg") or "保存客户端失败")
print(json.dumps({"ok": True, "vkey": vkey, "msg": res.get("msg", "客户端已保存")}, ensure_ascii=False))
PYEOF
