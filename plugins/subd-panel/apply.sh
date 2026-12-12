#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

mkdir -p /etc/subd /var/lib/shyvps

python3 - "$STATE_FILE" <<'PYEOF'
import json, os, secrets, sys

state_path = sys.argv[1]
with open(state_path, "r", encoding="utf-8") as f:
    st = json.load(f)

h = st.get("host", {})
installed = st.get("installed", {})
c = installed.get("subd-panel", {}).get("config", {})
sb = installed.get("sing-box", {}).get("config", {})
nps_cfg = installed.get("nps", {}).get("config", {})
nas_cfg = installed.get("nas-index", {}).get("config", {})

enabled_plugins = sorted(
    pid for pid, meta in installed.items()
    if isinstance(meta, dict) and meta.get("enabled", True) is not False
)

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
profile_title = str(c.get("profile_title") if "profile_title" in c else existing.get("profile_title", "")).strip()

# 若已有 Nodes 则保留；否则若同机装了 sing-box 则自动生成统一双协议 Node 对象
nodes = existing.get("Nodes") or []
if not nodes and sb and ipv4:
    hy2_port = int(sb.get("hy2_port") or sb.get("vless_port") or 9501)
    vless_uuid = sb.get("uuid") or sb.get("vless_uuid") or ""
    hy2_pwd = sb.get("hy2_password", "")
    if hy2_pwd or vless_uuid:
        nodes.append({
            "Name": str(sb.get("node_name") or profile_title or brand),
            "Host": ipv4,
            "Port": hy2_port,
            "UUID": vless_uuid,
            "Flow": "xtls-rprx-vision",
            "SNI": str(sb.get("sni") or sb.get("reality_sni") or "www.apple.com"),
            "Fingerprint": "chrome",
            "RealityPub": str(sb.get("reality_public_key") or ""),
            "ShortID": str(sb.get("reality_short_id") or ""),
            "Hy2Password": hy2_pwd,
            "ObfsType": "salamander" if sb.get("hy2_obfs") else "",
            "Hy2Obfs": str(sb.get("hy2_obfs") or ""),
        })

out = dict(existing)
out.update({
    "SubscribeHost": dom,
    "TrafficGB": int(c.get("traffic_gb", existing.get("TrafficGB", 1000)) or 1000),
    "ExpireDate": str(c.get("expire_date") or existing.get("ExpireDate") or ""),
    "Tokens": tokens,
    "Nodes": nodes,
    "PublicListen": str(c.get("listen") or existing.get("PublicListen") or "127.0.0.1:9506"),
    "https_port": int(c.get("https_port") or existing.get("https_port") or 443),
    "public_ipv4": ipv4,
    "public_ipv6": ipv6,
    "node_domain": str(c.get("node_domain") if "node_domain" in c else existing.get("node_domain", "")),
    "brand_name": brand,
    "profile_title": profile_title,
    "AdminUser": str(c.get("admin_user") or existing.get("AdminUser") or "admin"),
    "AdminPassword": str(c.get("admin_password") or existing.get("AdminPassword") or ""),
    "latency_worker_url": str(c.get("latency_worker_url") or existing.get("latency_worker_url") or ""),
    "latency_monitor_id": str(c.get("latency_monitor_id") or existing.get("latency_monitor_id") or ""),
    "latency_worker_admin_token": str(c.get("latency_worker_admin_token") or existing.get("latency_worker_admin_token") or ""),
    "enabled_plugins": enabled_plugins,
    "vps_state_file": state_path,
})

# 仅在安装了对应可选插件时同步其联动参数，实现真正插件化脱钩
if "sing-box" in enabled_plugins and sb:
    out["mixed_port"] = int(sb.get("mixed_port") or existing.get("mixed_port") or 9504)
    out["https_proxy_port"] = int(sb.get("https_proxy_port") or existing.get("https_proxy_port") or 9507)
    out["proxy_username"] = str(sb.get("mixed_user") or existing.get("proxy_username") or "subd")
    out["proxy_password"] = str(sb.get("mixed_password") or existing.get("proxy_password") or str(sb.get("hy2_password", ""))[:24])

if "nps" in enabled_plugins:
    out["nps_domain"] = str(nps_cfg.get("web_host") or nps_cfg.get("nps_domain") or nps_cfg.get("public_host") or c.get("nps_domain") or existing.get("nps_domain") or "")
    out["nps_bridge_port"] = int(nps_cfg.get("bridge_port") or c.get("nps_bridge_port") or existing.get("nps_bridge_port", 9502) or 9502)

if "nas-index" in enabled_plugins:
    nas_ip = str(nas_cfg.get("nas_local_ip") or c.get("nas_local_ip") or existing.get("nas_local_ip") or "").strip()
    if nas_ip:
        out["nas_local_ip"] = nas_ip
    if nas_cfg.get("edit_token"):
        out["EditToken"] = str(nas_cfg.get("edit_token"))

tmp = dst + ".tmp"
with open(tmp, "w", encoding="utf-8") as f:
    json.dump(out, f, indent=2, ensure_ascii=False)
    f.write("\n")
os.chmod(tmp, 0o600)
os.replace(tmp, dst)
PYEOF

hub_apply_systemd_limits "subd" "96M" "256M" "64MiB" "180MiB"
systemctl daemon-reload
systemctl reset-failed subd >/dev/null 2>&1 || true
systemctl restart subd
hub_log "subd-panel 配置已同步并重启 ($(hub_cfg subd-panel listen 127.0.0.1:9506))"
