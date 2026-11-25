#!/usr/bin/env bash
set -euo pipefail
python3 - "$1" <<'PYEOF'
import json, sys, urllib.parse
with open(sys.argv[1], "r", encoding="utf-8") as f:
    st = json.load(f)
h = st.get("host", {})
c = st.get("installed", {}).get("sing-box", {}).get("config", {})
addr = (c.get("node_host") or h.get("domain") or h.get("ipv4") or "127.0.0.1").strip()
name = c.get("node_name") or h.get("name") or "VPS"
sni = c.get("sni") or "www.apple.com"
vless = (
    f"vless://{c.get('uuid','')}@{addr}:{c.get('vless_port',443)}"
    f"?encryption=none&flow=xtls-rprx-vision&security=reality&sni={urllib.parse.quote(sni)}"
    f"&fp=chrome&pbk={urllib.parse.quote(c.get('reality_public_key',''))}"
    f"&sid={urllib.parse.quote(c.get('reality_short_id',''))}&type=tcp#{urllib.parse.quote(name + '-Reality')}"
)
hy2 = (
    f"hysteria2://{urllib.parse.quote(c.get('hy2_password',''))}@{addr}:{c.get('hy2_port',9501)}"
    f"?obfs=salamander&obfs-password={urllib.parse.quote(c.get('hy2_obfs',''))}"
    f"&sni={urllib.parse.quote(sni)}&insecure=1#{urllib.parse.quote(name + '-Hy2')}"
)
print(json.dumps({"address": addr, "vless_reality": vless, "hysteria2": hy2}, ensure_ascii=False))
PYEOF
