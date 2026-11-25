#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

python3 - "$STATE_FILE" <<'PYEOF'
import json, os, sys
st = json.load(open(sys.argv[1], "r", encoding="utf-8"))
c = st.get("installed", {}).get("shypanel-agent", {}).get("config", {})
os.makedirs("/opt/vps-hub-monitor", exist_ok=True)
with open("/opt/vps-hub-monitor/config.json.tmp", "w", encoding="utf-8") as f:
    json.dump(c, f, indent=2, ensure_ascii=False); f.write("\n")
os.replace("/opt/vps-hub-monitor/config.json.tmp", "/opt/vps-hub-monitor/config.json")
PYEOF

systemctl restart vps-hub-monitor-agent
hub_log "探针配置已同步并重启"
