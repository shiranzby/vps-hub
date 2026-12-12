#!/usr/bin/env bash
set -euo pipefail
python3 - "$1" <<'PYEOF'
import json, os, sys
st = json.load(open(sys.argv[1], "r", encoding="utf-8"))
h = st.get("host", {})
c = st.get("installed", {}).get("rustdesk", {}).get("config", {})
host = (c.get("relay_host") or h.get("domain") or h.get("ipv4") or "").strip()
pub = ""
if os.path.exists("/opt/rustdesk/id_ed25519.pub"):
    pub = open("/opt/rustdesk/id_ed25519.pub", "r", encoding="utf-8").read().strip()
print(json.dumps({"id_server": host, "relay_server": host, "key": pub}, ensure_ascii=False))
PYEOF
