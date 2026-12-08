#!/usr/bin/env bash
set -euo pipefail
nft list table inet vps_hub_fw 2>&1 || echo "vps_hub_fw 表尚未加载"
