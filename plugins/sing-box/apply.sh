#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

python3 - "$STATE_FILE" <<'PYEOF'
import json, os, sys
with open(sys.argv[1], "r", encoding="utf-8") as f:
    st = json.load(f)
h = st.get("host", {})
installed = st.get("installed", {})
c = installed.get("sing-box", {}).get("config", {})
subd_cfg = installed.get("subd-panel", {}).get("config", {})
sni = c.get("sni") or "www.apple.com"

# 收集需要走本机 127.0.0.1 回环的面板/订阅域名：
# 避免客户端连着本机代理时更新自身订阅或打开面板出现回环超时 / 运营商重置。
loopback_set = []
for raw in [
    c.get("loopback_domains", ""),
    h.get("domain", ""),
    subd_cfg.get("subscribe_host", ""),
]:
    for item in str(raw or "").replace(";", ",").split(","):
        dom = item.strip().lower().rstrip(".")
        if dom and dom not in loopback_set:
            loopback_set.append(dom)

loopback_ports = [80, 443]
for p in [subd_cfg.get("https_port")] + list(st.get("infra", {}).get("https_ports") or []):
    try:
        pi = int(p or 0)
        if 1 <= pi <= 65535 and pi not in loopback_ports:
            loopback_ports.append(pi)
    except Exception:
        pass

rules = [{"action": "sniff"}]
if loopback_set:
    rules.append({
        "domain": loopback_set,
        "port": loopback_ports,
        "action": "route-options",
        "override_address": "127.0.0.1",
    })
    rules.append({
        "domain": loopback_set,
        "port": loopback_ports,
        "outbound": "direct",
    })
rules.append({"ip_is_private": True, "outbound": "direct"})

sb = {
    "log": {"level": "warn", "timestamp": True},
    "inbounds": [
        {
            "type": "vless",
            "tag": "vless-reality-in",
            "listen": "::",
            "listen_port": int(c.get("vless_port", 443)),
            "users": [{"uuid": c.get("uuid", ""), "flow": "xtls-rprx-vision"}],
            "tls": {
                "enabled": True,
                "server_name": sni,
                "reality": {
                    "enabled": True,
                    "handshake": {"server": sni, "server_port": 443},
                    "private_key": c.get("reality_private_key", ""),
                    "short_id": [c.get("reality_short_id", "")],
                },
            },
        },
        {
            "type": "hysteria2",
            "tag": "hy2-in",
            "listen": "::",
            "listen_port": int(c.get("hy2_port", 9501)),
            "users": [{"name": "default", "password": c.get("hy2_password", "")}],
            "obfs": {"type": "salamander", "password": c.get("hy2_obfs", "")},
            "tls": {
                "enabled": True,
                "certificate_path": "/etc/sing-box/hy2.crt",
                "key_path": "/etc/sing-box/hy2.key",
            },
        },
        {
            "type": "mixed",
            "tag": "mixed-in",
            "listen": "::",
            "listen_port": int(c.get("mixed_port", 9504)),
            "users": [
                {
                    "username": str(c.get("mixed_user") or "subd"),
                    "password": str(c.get("mixed_password") or subd_cfg.get("subscribe_token") or c.get("hy2_password", "")[:24]),
                }
            ],
        },
    ],
    "outbounds": [{"type": "direct", "tag": "direct"}],
    "route": {
        "rules": rules,
        "final": "direct",
    },
}

https_port = int(c.get("https_proxy_port", 9507) or 0)
if https_port > 0 and os.path.exists("/etc/sing-box/hy2.crt") and os.path.exists("/etc/sing-box/hy2.key"):
    sb["inbounds"].append({
        "type": "http",
        "tag": "https-in",
        "listen": "::",
        "listen_port": https_port,
        "users": [
            {
                "username": str(c.get("mixed_user") or "subd"),
                "password": str(c.get("mixed_password") or subd_cfg.get("subscribe_token") or c.get("hy2_password", "")[:24]),
            }
        ],
        "tls": {
            "enabled": True,
            "certificate_path": "/etc/sing-box/hy2.crt",
            "key_path": "/etc/sing-box/hy2.key",
        },
    })

dns_server = str(c.get("dns_server") or "").strip()
if dns_server:
    sb["dns"] = {
        "servers": [{"type": "udp", "tag": "local-dns", "server": dns_server}],
        "final": "local-dns",
        "strategy": "ipv4_only",
    }
    sb["route"]["default_domain_resolver"] = "local-dns"

clash_api = str(c.get("clash_api_listen") or "").strip()
if not clash_api and isinstance(installed.get("agent-stats"), dict) and installed.get("agent-stats", {}).get("enabled", True) is not False:
    clash_api = "127.0.0.1:9090"
if clash_api:
    sb["experimental"] = {
        "clash_api": {
            "external_controller": clash_api,
        }
    }

os.makedirs("/etc/sing-box", exist_ok=True)
tmp = "/etc/sing-box/config.json.tmp"
with open(tmp, "w", encoding="utf-8") as f:
    json.dump(sb, f, indent=2, ensure_ascii=False); f.write("\n")
os.replace(tmp, "/etc/sing-box/config.json")
PYEOF

sing-box check -c /etc/sing-box/config.json
hub_apply_systemd_limits "sing-box" "96M" "256M" "64MiB" "180MiB"
systemctl daemon-reload
systemctl restart sing-box
hub_log "sing-box 配置已从 vps.json 同步并重启成功"
