#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

mkdir -p /var/lib/vps-hub /usr/local/sbin
cat > /usr/local/sbin/vps-hub-ddns.sh <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
HUB_DIR="${VPS_HUB_DIR:-/opt/vps-hub}"
STATE_FILE="${VPS_HUB_STATE_FILE:-/etc/vps-hub/vps.json}"
exec python3 "$HUB_DIR/lib/infra.py" ddns "$STATE_FILE"
EOF
chmod 755 /usr/local/sbin/vps-hub-ddns.sh
hub_log "ddns-updater 执行脚本 (/usr/local/sbin/vps-hub-ddns.sh) 安装完成"
