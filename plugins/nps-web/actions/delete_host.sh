#!/usr/bin/env bash
set -euo pipefail
python3 - "$1" <<'PYEOF'
import http.cookiejar, json, sys, urllib.parse, urllib.request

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

post("/login/verify", {"username": c.get("web_username", "admin"), "password": c.get("web_password", "")})
res = post("/index/delhost", {"id": str(int(req.get("id") or 0))})
if res.get("status") != 1:
    raise SystemExit(res.get("msg") or "删除失败")
print(json.dumps({"ok": True}, ensure_ascii=False))
PYEOF
