#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

cat > /usr/local/sbin/vps-hub-zram.sh <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
ACTION="${1:-start}"
PERCENT="${ZRAM_PERCENT:-50}"
ALGO="${ZRAM_ALGO:-zstd}"
DEV="/dev/zram0"

if [[ "$ACTION" == "stop" ]]; then
  swapoff "$DEV" 2>/dev/null || true
  [[ -w /sys/block/zram0/reset ]] && echo 1 > /sys/block/zram0/reset || true
  exit 0
fi

modprobe zram num_devices=1 2>/dev/null || true
[[ -e /sys/block/zram0 ]] || { echo "kernel lacks zram module" >&2; exit 0; }
swapoff "$DEV" 2>/dev/null || true
echo 1 > /sys/block/zram0/reset 2>/dev/null || true
if grep -qw "$ALGO" /sys/block/zram0/comp_algorithm 2>/dev/null; then
  echo "$ALGO" > /sys/block/zram0/comp_algorithm
fi
MEM_KB="$(awk '/MemTotal:/ {print $2}' /proc/meminfo)"
SIZE_BYTES=$(( MEM_KB * 1024 * PERCENT / 100 ))
echo "$SIZE_BYTES" > /sys/block/zram0/disksize
mkswap "$DEV" >/dev/null
swapon -p 100 "$DEV"
EOF
chmod 755 /usr/local/sbin/vps-hub-zram.sh
hub_log "swap-zram-tuner 脚本已安装"
