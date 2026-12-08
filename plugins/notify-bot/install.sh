#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

cat > /usr/local/bin/vps-hub-notify <<'PYEOF'
#!/usr/bin/env python3
"""Zero-dependency notifier reading /etc/vps-hub/vps.json -> installed.notify-bot.config."""
import json, os, sys, urllib.parse, urllib.request

state_path = os.environ.get("VPS_HUB_STATE_FILE", "/etc/vps-hub/vps.json")
st = json.load(open(state_path, encoding="utf-8"))
h = st.get("host", {})
c = st.get("installed", {}).get("notify-bot", {}).get("config", {})
title = sys.argv[1] if len(sys.argv) > 1 else f"[{h.get('name') or 'VPS'}] 运维通知"
body = sys.argv[2] if len(sys.argv) > 2 else sys.stdin.read().strip()
text = f"{title}\n{body}".strip()

ch = str(c.get("channel") or "telegram").lower()
if ch == "telegram":
    tok, cid = c.get("bot_token", ""), c.get("chat_id", "")
    if not tok or not cid:
        raise SystemExit("Telegram bot_token/chat_id 未配置")
    url = f"https://api.telegram.org/bot{tok}/sendMessage"
    data = json.dumps({"chat_id": cid, "text": text}).encode()
    req = urllib.request.Request(url, data=data, headers={"Content-Type": "application/json"})
    urllib.request.urlopen(req, timeout=15).read()
elif ch == "wecom":
    url = c.get("webhook_url", "")
    if not url:
        raise SystemExit("企微 webhook_url 未配置")
    data = json.dumps({"msgtype": "text", "text": {"content": text}}).encode()
    req = urllib.request.Request(url, data=data, headers={"Content-Type": "application/json"})
    urllib.request.urlopen(req, timeout=15).read()
elif ch == "bark":
    url = str(c.get("webhook_url") or "").rstrip("/")
    if not url:
        raise SystemExit("Bark webhook_url 未配置")
    full = f"{url}/{urllib.parse.quote(title)}/{urllib.parse.quote(body or title)}"
    urllib.request.urlopen(full, timeout=15).read()
else:
    url = c.get("webhook_url", "")
    if not url:
        raise SystemExit("webhook_url 未配置")
    data = json.dumps({"title": title, "message": body, "host": h.get("name", "")}).encode()
    req = urllib.request.Request(url, data=data, headers={"Content-Type": "application/json"})
    urllib.request.urlopen(req, timeout=15).read()
print("notify sent via", ch)
PYEOF
chmod 755 /usr/local/bin/vps-hub-notify
hub_log "notify-bot CLI (/usr/local/bin/vps-hub-notify) 安装完成"
