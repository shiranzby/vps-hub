#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

EN_ZRAM="$(hub_cfg swap-zram-tuner enable_zram true)"
Z_PCT="$(hub_cfg swap-zram-tuner zram_percent 50)"
Z_ALGO="$(hub_cfg swap-zram-tuner zram_algo zstd)"
SWAPN="$(hub_cfg swap-zram-tuner swappiness 60)"
VFS="$(hub_cfg swap-zram-tuner vfs_cache_pressure 100)"
EN_BBR="$(hub_cfg swap-zram-tuner enable_bbr true)"
UDP_MB="$(hub_cfg swap-zram-tuner udp_buf_mb 8)"
UDP_BYTES=$(( UDP_MB * 1024 * 1024 ))

{
  echo "# Managed by vps-hub plugin: swap-zram-tuner"
  echo "vm.swappiness = ${SWAPN}"
  echo "vm.vfs_cache_pressure = ${VFS}"
  echo "net.core.rmem_max = ${UDP_BYTES}"
  echo "net.core.wmem_max = ${UDP_BYTES}"
  if [[ "$EN_BBR" == "true" ]]; then
    echo "net.core.default_qdisc = fq"
    echo "net.ipv4.tcp_congestion_control = bbr"
  fi
} > /etc/sysctl.d/99-vps-hub-tuner.conf
sysctl --system >/dev/null 2>&1 || true

cat > /etc/systemd/system/vps-hub-zram.service <<EOF
[Unit]
Description=vps-hub ZRAM compressed swap service
After=local-fs.target

[Service]
Type=oneshot
RemainAfterExit=yes
Environment=ZRAM_PERCENT=${Z_PCT}
Environment=ZRAM_ALGO=${Z_ALGO}
ExecStart=/usr/local/sbin/vps-hub-zram.sh start
ExecStop=/usr/local/sbin/vps-hub-zram.sh stop

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
if [[ "$EN_ZRAM" == "true" ]]; then
  systemctl enable --now vps-hub-zram.service || true
else
  systemctl disable --now vps-hub-zram.service 2>/dev/null || true
fi
hub_log "swap-zram-tuner 已生效 (zram=${EN_ZRAM}:${Z_PCT}%/${Z_ALGO}, bbr=${EN_BBR}, udp=${UDP_MB}MB)"
