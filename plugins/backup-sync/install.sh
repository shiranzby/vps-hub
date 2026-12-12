#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

mkdir -p /var/backups/vps-hub
cat > /usr/local/sbin/vps-hub-backup-sync.sh <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
STATE_FILE="${VPS_HUB_STATE_FILE:-/etc/vps-hub/vps.json}"
HUB_DIR="${VPS_HUB_DIR:-/opt/vps-hub}"
BACKUP_DIR="/var/backups/vps-hub"
mkdir -p "$BACKUP_DIR"

eval "$(python3 - "$STATE_FILE" <<'PYEOF'
import json, shlex, sys
st = json.load(open(sys.argv[1], encoding="utf-8"))
h = st.get("host", {})
c = st.get("installed", {}).get("backup-sync", {}).get("config", {})
for k, v in [
    ("HOST_NAME", h.get("name") or "vps"),
    ("PROVIDER", c.get("provider") or "local"),
    ("REMOTE_URL", c.get("remote_url") or ""),
    ("REMOTE_USER", c.get("remote_user") or ""),
    ("REMOTE_PASS", c.get("remote_password") or ""),
    ("ENC_PASS", c.get("encrypt_passphrase") or ""),
    ("KEEP_LOCAL", str(int(c.get("keep_local") or 5))),
]:
    print(f"{k}={shlex.quote(str(v))}")
PYEOF
)"

TS="$(date +%Y%m%d-%H%M%S)"
RAW_FILE="${BACKUP_DIR}/${HOST_NAME}-${TS}.tar.gz"
VPS_HUB_DIR="$HUB_DIR" VPS_HUB_STATE_FILE="$STATE_FILE" bash "${HUB_DIR}/bin/vpsctl" export "$RAW_FILE"
UPLOAD_FILE="$RAW_FILE"

if [[ -n "$ENC_PASS" ]]; then
  ENC_FILE="${RAW_FILE}.enc"
  openssl enc -aes-256-cbc -pbkdf2 -salt -in "$RAW_FILE" -out "$ENC_FILE" -pass "pass:${ENC_PASS}"
  rm -f "$RAW_FILE"
  UPLOAD_FILE="$ENC_FILE"
fi

case "$PROVIDER" in
  webdav)
    [[ -n "$REMOTE_URL" ]] || { echo "remote_url 未配置" >&2; exit 1; }
    BASE_URL="${REMOTE_URL%/}"
    DEST="${BASE_URL}/$(basename "$UPLOAD_FILE")"
    curl -fsSL -u "${REMOTE_USER}:${REMOTE_PASS}" -T "$UPLOAD_FILE" "$DEST"
    ;;
  rclone)
    [[ -n "$REMOTE_URL" ]] || { echo "remote_url 未配置" >&2; exit 1; }
    rclone copy "$UPLOAD_FILE" "$REMOTE_URL"
    ;;
  local) ;;
esac

# Rolling retention for local archives
ls -1t "${BACKUP_DIR}/${HOST_NAME}-"* 2>/dev/null | tail -n +"$((KEEP_LOCAL + 1))" | xargs -r rm -f
echo "[backup-sync] completed: $(basename "$UPLOAD_FILE") via ${PROVIDER}"
EOF
chmod 755 /usr/local/sbin/vps-hub-backup-sync.sh
hub_log "backup-sync 脚本已安装"
