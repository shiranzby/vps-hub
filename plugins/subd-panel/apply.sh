#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

mkdir -p /etc/subd /var/lib/nasidx /var/lib/shyvps

python3 - "$STATE_FILE" <<'PYEOF'
import json, os, secrets, sys

with open(sys.argv[1], "r", encoding="utf-8") as f:
    st = json.load(f)

h = st.get("host", {})
c = st.get("installed", {}).get("subd-panel", {}).get("config", {})
sb = st.get("installed", {}).get("sing-box", {}).get("config", {})

dst = "/etc/subd/config.json"
existing = {}
if os.path.exists(dst):
    try:
        existing = json.load(open(dst, "r", encoding="utf-8"))
    except Exception:
        existing = {}

tokens = existing.get("Tokens") or [secrets.token_urlsafe(24)]
ipv4 = str(h.get("ipv4") or existing.get("public_ipv4") or "").strip()
ipv6 = str(h.get("ipv6") or existing.get("public_ipv6") or "").strip()
dom = str(c.get("subscribe_host") or h.get("domain") or existing.get("SubscribeHost") or "").strip()
brand = str(c.get("brand_name") or h.get("name") or existing.get("brand_name") or "VPS-Panel").strip()

# 若已有 Nodes 则保留；否则若同机装了 sing-box 则自动生成标准 HY2 + VLESS 节点
nodes = existing.get("Nodes") or []
if not nodes and sb and ipv4:
    if sb.get("hy2_password"):
        nodes.append({
            "Name": "",
            "Type": "hysteria2",
            "Host": ipv4,
            "Port": int(sb.get("hy2_port", 9501)),
            "Password": sb.get("hy2_password", ""),
            "SNI": dom or ipv4,
            "Insecure": not bool(dom),
        })
    if sb.get("vless_uuid") and sb.get("reality_public_key"):
        nodes.append({
            "Name": "",
            "Type": "vless",
            "Host": ipv4,
            "Port": int(sb.get("vless_port", 9501)),
            "UUID": sb.get("vless_uuid", ""),
            "Flow": "xtls-rprx-vision",
            "SNI": sb.get("reality_sni", "www.apple.com"),
            "PublicKey": sb.get("reality_public_key", ""),
            "ShortID": sb.get("reality_short_id", ""),
        })

out = dict(existing)
out.update({
    "SubscribeHost": dom,
    "TrafficGB": int(c.get("traffic_gb", existing.get("TrafficGB", 1000)) or 1000),
    "ExpireDate": str(c.get("expire_date") or existing.get("ExpireDate") or ""),
    "Tokens": tokens,
    "Nodes": nodes,
    "PublicListen": str(c.get("listen") or existing.get("PublicListen") or "0.0.0.0:9506"),
    "public_ipv4": ipv4,
    "public_ipv6": ipv6,
    "node_domain": str(c.get("node_domain") if "node_domain" in c else existing.get("node_domain", "")),
    "brand_name": brand,
    "AdminUser": str(c.get("admin_user") or existing.get("AdminUser") or "admin"),
    "AdminPassword": str(c.get("admin_password") or existing.get("AdminPassword") or ""),
    "latency_worker_url": str(c.get("latency_worker_url") or existing.get("latency_worker_url") or ""),
    "latency_monitor_id": str(c.get("latency_monitor_id") or existing.get("latency_monitor_id") or ""),
    "latency_worker_admin_token": str(c.get("latency_worker_admin_token") or existing.get("latency_worker_admin_token") or ""),
    "nps_domain": str(c.get("nps_domain") or existing.get("nps_domain") or ""),
    "nps_bridge_port": int(c.get("nps_bridge_port", existing.get("nps_bridge_port", 9502)) or 9502),
    "nas_local_ip": str(c.get("nas_local_ip") or existing.get("nas_local_ip") or "192.168.1.100"),
})

tmp = dst + ".tmp"
with open(tmp, "w", encoding="utf-8") as f:
    json.dump(out, f, indent=2, ensure_ascii=False)
    f.write("\n")
os.chmod(tmp, 0o600)
os.replace(tmp, dst)
PYEOF

hub_apply_systemd_limits "subd" "96M" "256M" "64MiB" "180MiB"
systemctl daemon-reload
systemctl restart subd
hub_log "subd-panel 配置已同步并重启 ($(hub_cfg subd-panel listen 0.0.0.0:9506))"
