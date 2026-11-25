#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

python3 - "$STATE_FILE" <<'PYEOF'
import json, os, sys
with open(sys.argv[1], "r", encoding="utf-8") as f:
    st = json.load(f)
h = st.get("host", {})
c = st.get("installed", {}).get("nps", {}).get("config", {})
web_host = ("nps." + h["domain"]) if h.get("domain") else ""
conf = f"""appname = nps
runmode = dev
http_proxy_ip=127.0.0.1
http_proxy_port={int(c.get('http_proxy_port', 9403))}
https_proxy_port=
https_just_proxy=true
bridge_type={c.get('bridge_type', 'kcp')}
bridge_port={int(c.get('bridge_port', 9502))}
public_vkey=
log_level=7
web_host={web_host}
web_username={c.get('web_username', 'admin')}
web_password={c.get('web_password', 'admin')}
web_port={int(c.get('web_port', 9402))}
web_ip=127.0.0.1
web_base_url=
web_open_ssl=false
disconnect_timeout={int(c.get('disconnect_timeout', 300))}
"""
os.makedirs("/opt/nps/conf", exist_ok=True)
dst = "/opt/nps/conf/nps.conf"
old = open(dst, "r", encoding="utf-8").read() if os.path.exists(dst) else ""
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
