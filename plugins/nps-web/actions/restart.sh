#!/usr/bin/env bash
set -euo pipefail
systemctl restart nps
sleep 1
ACTIVE="$(systemctl is-active nps || true)"
printf '{"ok":true,"status":"%s","msg":"NPS 服务已重启（NPC 将自动重连）"}\n' "$ACTIVE"
