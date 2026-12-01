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

lr = post("/login/verify", {"username": c.get("web_username", "admin"), "password": c.get("web_password", "")})
if lr.get("status") != 1:
    raise SystemExit("NPS API 登录失败")

tid = int(req.get("id") or 0)
mode = str(req.get("mode") or "tcp").strip().lower()
if mode not in ("tcp", "udp", "socks5"):
    raise SystemExit("仅支持 tcp / udp / socks5 类型")

form = {
    "type": mode,
    "client_id": str(int(req.get("client_id") or 1)),
    "port": str(int(req.get("port") or 0)),
    "target": str(req.get("target") or "").strip(),
    "remark": str(req.get("remark") or "").strip(),
    "server_ip": "0.0.0.0",
    "local_path": "",
    "strip_pre": "",
    "password": "",
}
if tid > 0:
    form["id"] = str(tid)
    res = post("/index/edit", form)
else:
    res = post("/index/add", form)
if res.get("status") != 1:
    raise SystemExit(res.get("msg") or "保存端口隧道失败")
print(json.dumps({"ok": True, "msg": res.get("msg", "端口隧道已热更新生效")}, ensure_ascii=False))
PYEOF
