#!/usr/bin/env bash
set -euo pipefail

PAYLOAD="$(cat || true)"

readarray -t PARSED < <(python3 - "$PAYLOAD" <<'PYEOF'
import json
import re
import sys

raw = (sys.argv[1] if len(sys.argv) > 1 else "").strip()
try:
    data = json.loads(raw) if raw else {}
    if not isinstance(data, dict):
        data = {}
except Exception:
    sys.stderr.write("请求体必须是合法 JSON\n")
    sys.exit(1)

unit = str(data.get("unit") or "").strip()
if not unit or len(unit) > 128 or not re.fullmatch(r"[A-Za-z0-9@._:-]+", unit):
    sys.stderr.write("无效的 systemd unit 名称\n")
    sys.exit(1)

try:
    lines = int(data.get("lines", 100))
except Exception:
    lines = 100
lines = max(10, min(500, lines))

prio = str(data.get("priority") or "").strip().lower()
allowed_prios = {"", "emerg", "alert", "crit", "err", "warning", "notice", "info", "debug"}
if prio not in allowed_prios:
    sys.stderr.write("无效的日志级别 priority\n")
    sys.exit(1)

print(unit)
print(lines)
print(prio)
PYEOF
)

UNIT="${PARSED[0]:-}"
LINES="${PARSED[1]:-100}"
PRIO="${PARSED[2]:-}"

CMD=(journalctl -u "$UNIT" -n "$LINES" --no-pager -o short-iso)
if [[ -n "$PRIO" ]]; then
  CMD+=(-p "$PRIO")
fi

exec "${CMD[@]}"
