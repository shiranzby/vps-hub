#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

python3 - "$STATE_FILE" <<'PYEOF'
import json, os, sys
with open(sys.argv[1], "r", encoding="utf-8") as f:
    st = json.load(f)
c = st.get("installed", {}).get("sing-box", {}).get("config", {})
sni = c.get("sni") or "www.apple.com"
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
            "users": [{"password": c.get("hy2_password", "")}],
            "obfs": {"type": "salamander", "password": c.get("hy2_obfs", "")},
            "tls": {
                "enabled": True,
                "certificate_path": "/etc/sing-box/hy2.crt",
                "key_path": "/etc/sing-box/hy2.key",
            },
        },
    ],
    "outbounds": [{"type": "direct", "tag": "direct"}],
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
