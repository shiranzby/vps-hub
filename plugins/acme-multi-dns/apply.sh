#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

SECRETS_DIR="$(hub_cfg host secrets_dir /root/.secrets)"
DNSPOD_ID="$(hub_cfg acme-multi-dns dnspod_id '')"
DNSPOD_TOKEN="$(hub_cfg acme-multi-dns dnspod_token '')"
ALIYUN_AK="$(hub_cfg acme-multi-dns aliyun_access_key '')"
ALIYUN_SK="$(hub_cfg acme-multi-dns aliyun_access_key_secret '')"
SCHED="$(hub_cfg acme-multi-dns renew_schedule 'daily')"
PROP_SEC="$(hub_cfg acme-multi-dns propagation_seconds '20')"

mkdir -p "$SECRETS_DIR"
chmod 700 "$SECRETS_DIR"

if [[ -n "$DNSPOD_ID" && -n "$DNSPOD_TOKEN" ]]; then
  umask 077
  cat > "${SECRETS_DIR}/dnspod.ini.tmp" <<EOF
dns_dnspod_id = ${DNSPOD_ID}
dns_dnspod_token = ${DNSPOD_TOKEN}
EOF
  chmod 600 "${SECRETS_DIR}/dnspod.ini.tmp"
  mv -f "${SECRETS_DIR}/dnspod.ini.tmp" "${SECRETS_DIR}/dnspod.ini"
  hub_log "已更新 ${SECRETS_DIR}/dnspod.ini (chmod 600)"
fi

if [[ -n "$ALIYUN_AK" && -n "$ALIYUN_SK" ]]; then
  umask 077
  cat > "${SECRETS_DIR}/aliyun.ini.tmp" <<EOF
dns_aliyun_access_key = ${ALIYUN_AK}
dns_aliyun_access_key_secret = ${ALIYUN_SK}
EOF
  chmod 600 "${SECRETS_DIR}/aliyun.ini.tmp"
  mv -f "${SECRETS_DIR}/aliyun.ini.tmp" "${SECRETS_DIR}/aliyun.ini"
  hub_log "已更新 ${SECRETS_DIR}/aliyun.ini (chmod 600)"
fi

cat > /etc/systemd/system/vps-hub-acme-renew.service <<EOF
[Unit]
Description=vps-hub multi-DNS ACME certificate renewal
After=network-online.target
Wants=network-online.target

[Service]
Type=oneshot
Environment=VPS_HUB_DIR=${HUB_DIR}
Environment=VPS_HUB_STATE_FILE=${STATE_FILE}
Environment=VPS_HUB_ACME_PROPAGATION_SECONDS=${PROP_SEC}
ExecStart=/usr/bin/certbot renew --quiet --deploy-hook "systemctl reload nginx 2>/dev/null || true"
EOF

if [[ -n "$SCHED" ]]; then
  cat > /etc/systemd/system/vps-hub-acme-renew.timer <<EOF
[Unit]
Description=vps-hub multi-DNS ACME certificate renewal timer

[Timer]
OnCalendar=${SCHED}
RandomizedDelaySec=1800
Persistent=true

[Install]
WantedBy=timers.target
EOF
  systemctl daemon-reload
  systemctl enable --now vps-hub-acme-renew.timer
else
  systemctl disable --now vps-hub-acme-renew.timer 2>/dev/null || true
  systemctl daemon-reload
fi

hub_log "acme-multi-dns 已应用 (schedule=${SCHED:-disabled}, propagation=${PROP_SEC}s)"
