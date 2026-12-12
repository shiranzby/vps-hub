#!/usr/bin/env bash
set -euo pipefail
wg show wg0 2>&1 || echo "wg0 未运行"
