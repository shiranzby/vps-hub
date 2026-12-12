#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"
URL="$(hub_cfg speed-latency speed_test_url https://speed.cloudflare.com/__down?bytes=10000000)"
RES="$(curl -fsSL -o /dev/null --max-time 20 -w '{"speed_mbps":%{speed_download},"time_sec":%{time_total},"bytes":%{size_download}}' "$URL")"
python3 -c 'import json,sys; d=json.loads(sys.argv[1]); d["speed_mbps"]=round(d["speed_mbps"]*8/1000000,2); print(json.dumps(d))' "$RES"
