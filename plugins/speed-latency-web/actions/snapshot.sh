#!/usr/bin/env bash
set -euo pipefail
if [[ -f /var/lib/vps-hub-probe/latest.json ]]; then
  cat /var/lib/vps-hub-probe/latest.json
else
  echo '{"updated_at":0,"results":[]}'
fi
