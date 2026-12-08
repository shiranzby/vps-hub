#!/usr/bin/env bash
set -euo pipefail
HUB_DIR="${VPS_HUB_DIR:-/opt/vps-hub}"
STATE_FILE="${1:-${VPS_HUB_STATE_FILE:-/etc/vps-hub/vps.json}}"

python3 - "$HUB_DIR" "$STATE_FILE" <<'PYEOF'
import json
import os
import sys

hub_dir, state_file = sys.argv[1], sys.argv[2]
units = []

def add_unit(name):
    u = str(name or "").strip()
    if u and u not in units:
        units.append(u)

if os.path.isfile(state_file):
    try:
        st = json.load(open(state_file, "r", encoding="utf-8"))
        installed = st.get("installed") or {}
    except Exception:
        installed = {}
else:
    installed = {}

plugins_dir = os.path.join(hub_dir, "plugins")
for pid in sorted(installed.keys()):
    mpath = os.path.join(plugins_dir, pid, "plugin.json")
    if not os.path.isfile(mpath):
        continue
    try:
        m = json.load(open(mpath, "r", encoding="utf-8"))
    except Exception:
        continue
    if m.get("systemd_service"):
        add_unit(m["systemd_service"])
    for s in (m.get("systemd_services") or []):
        add_unit(s)

for base_unit in ("subd", "nginx", "sshd", "systemd-journald"):
    add_unit(base_unit)

print(json.dumps({"units": units}, ensure_ascii=False))
PYEOF
