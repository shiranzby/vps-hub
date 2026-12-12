#!/usr/bin/env bash
set -euo pipefail
if [[ -x /opt/easytier/easytier-cli ]]; then
  /opt/easytier/easytier-cli -o json peer 2>/dev/null || echo '[]'
else
  echo '[]'
fi
