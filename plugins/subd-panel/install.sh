#!/usr/bin/env bash
set -euo pipefail
source "${VPS_HUB_DIR:-/opt/vps-hub}/lib/common.sh"

BIN_DST="/usr/local/bin/subd"
SRC_DIR="$HUB_DIR/core/subd-panel"
RELEASE_BIN_PY="$HUB_DIR/lib/release_bin.py"
BIN_READY=0

mkdir -p /etc/subd /var/lib/nasidx /var/lib/shyvps

if [[ "${VPS_HUB_SOURCE_BUILD:-0}" != "1" ]] && [[ -f "$RELEASE_BIN_PY" ]]; then
  hub_log "尝试下载预编译 subd 二进制（SHA256 校验）..."
  if python3 "$RELEASE_BIN_PY" update \
    --hub-dir "$HUB_DIR" \
    --state-file "$STATE_FILE" \
    --dst "$BIN_DST"; then
    BIN_READY=1
  else
    hub_warn "预编译 subd 二进制下载或校验失败，将回退到本机 Go 源码编译"
  fi
fi

if [[ "$BIN_READY" -ne 1 ]]; then
  if ! command -v go >/dev/null 2>&1; then
    hub_log "未检测到 Go，正在安装 golang..."
    if command -v apt-get >/dev/null 2>&1; then
      apt-get update -qq && apt-get install -y -qq golang-go
    else
      hub_warn "请先安装 Go 1.24+ 后再重试"
      exit 1
    fi
  fi

  hub_log "编译 subd-panel 完整链路看板二进制..."
  build_commit="$(git -C "$HUB_DIR" rev-parse --short=7 HEAD 2>/dev/null || echo dev)"
  build_time="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  tmp_bin="${BIN_DST}.tmp.$$"
  trap 'rm -f "$tmp_bin"' EXIT
  (cd "$SRC_DIR" && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.buildCommit=${build_commit} -X main.buildTime=${build_time}" -o "$tmp_bin" .)
  chmod 755 "$tmp_bin"
  "$tmp_bin" --version >/dev/null
  mv -f "$tmp_bin" "$BIN_DST"
  trap - EXIT
fi

# 若管理员密码为空，自动生成并回写 vps.json
python3 - "$STATE_FILE" <<'PYEOF'
import json, os, secrets, sys
path = sys.argv[1]
with open(path, "r", encoding="utf-8") as f:
    st = json.load(f)
cfg = st.setdefault("installed", {}).setdefault("subd-panel", {}).setdefault("config", {})
if not cfg.get("admin_password"):
    cfg["admin_password"] = secrets.token_hex(12)
    tmp = path + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(st, f, indent=2, ensure_ascii=False); f.write("\n")
    os.replace(tmp, path)
PYEOF

cat > /etc/systemd/system/subd.service <<'EOF'
[Unit]
Description=subd full link dashboard & subscription panel (vps-hub)
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=0

[Service]
Type=simple
WorkingDirectory=/etc/subd
ExecStart=/usr/local/bin/subd -config /etc/subd/config.json
Restart=always
RestartSec=3s
LimitNOFILE=65535
UMask=0022

[Install]
WantedBy=multi-user.target
EOF

hub_apply_systemd_limits "subd" "96M" "256M" "64MiB" "180MiB"
systemctl daemon-reload
systemctl enable subd
hub_log "subd-panel 安装完成，接下来请运行 vpsctl apply subd-panel 生成配置并启动"
