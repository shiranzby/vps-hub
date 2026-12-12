#!/usr/bin/env bash
set -euo pipefail
journalctl -u vps-hub-monitor-agent -n 30 --no-pager 2>&1 || echo "暂无日志"
