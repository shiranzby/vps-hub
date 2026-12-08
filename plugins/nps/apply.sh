#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

python3 - "$STATE_FILE" <<'PYEOF'
import json, os, re, secrets, sys
state_path = sys.argv[1]
with open(state_path, "r", encoding="utf-8") as f:
    st = json.load(f)
h = st.get("host", {})
c = st.setdefault("installed", {}).setdefault("nps", {}).setdefault("config", {})
dst = "/opt/nps/conf/nps.conf"
old = open(dst, "r", encoding="utf-8").read() if os.path.exists(dst) else ""

web_host = str(c.get("web_host") or c.get("public_host") or "").strip()
if not web_host and h.get("domain"):
    web_host = "nps." + str(h["domain"]).strip()

web_pass = str(c.get("web_password") or "").strip()
if not web_pass and old:
    m = re.search(r"^\s*web_password\s*=\s*(.+?)\s*$", old, re.M)
    if m:
        web_pass = m.group(1).strip()
if not web_pass:
    web_pass = secrets.token_hex(12)
    c["web_password"] = web_pass
    with open(state_path + ".tmp", "w", encoding="utf-8") as f:
        json.dump(st, f, indent=2, ensure_ascii=False); f.write("\n")
    os.replace(state_path + ".tmp", state_path)

conf = f"""appname = nps
runmode = pro
http_proxy_ip=127.0.0.1
http_proxy_port={int(c.get('http_proxy_port', 9403))}
https_proxy_port=
https_just_proxy=true
bridge_type={c.get('bridge_type', 'kcp')}
bridge_port={int(c.get('bridge_port', 9502))}
public_vkey=
log_level=6
web_host={web_host}
web_username={c.get('web_username', 'admin')}
web_password={web_pass}
web_port={int(c.get('web_port', 9402))}
web_ip=127.0.0.1
web_base_url=
web_open_ssl=false
disconnect_timeout={int(c.get('disconnect_timeout', 300))}
"""
os.makedirs("/opt/nps/conf", exist_ok=True)
if old != conf:
    with open(dst + ".tmp", "w", encoding="utf-8") as f:
        f.write(conf)
    os.replace(dst + ".tmp", dst)
    print("CHANGED")
else:
    print("UNCHANGED")
PYEOF

hub_apply_systemd_limits "nps" "64M" "160M" "40MiB" "120MiB"
systemctl daemon-reload
if ! systemctl is-active --quiet nps; then
  systemctl start nps
  hub_log "NPS 已启动"
else
  hub_log "NPS 配置已同步（如需变更 bridge/web 端口请手动点击重启，以免中断 KCP 会话）"
fi
