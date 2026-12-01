#!/usr/bin/env bash
set -euo pipefail

# Universal NPC client installer & VPS migration helper (Linux systemd / NAS conf-only)
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/shiranzby/vps-hub/main/scripts/npc-install.sh | \
#     sudo bash -s -- --server nps.example.com:9502 --vkey <VKEY> --type kcp
#   bash npc-install.sh --conf-only /volume3/docker/npc/npc.conf --server nps.example.com:9502 --vkey <VKEY> --type kcp

SERVER=""
VKEY=""
CONN_TYPE="kcp"
DISCONNECT_TIMEOUT="6"
NPC_VERSION="${NPC_VERSION:-0.26.39}"
BINARY_URL=""
INSTALL_DIR="/opt/npc"
CONF_ONLY=""

usage() {
  cat <<'EOF'
用法: npc-install.sh --server <host:port> --vkey <vkey> [选项]

必填:
  --server <host:port>        NPS 服务端地址与桥接端口（如 nps.example.com:9502）
  --vkey <vkey>               NPS 面板生成的客户端验证密钥

可选:
  --type <kcp|tcp>            桥接协议，默认 kcp
  --disconnect-timeout <sec>  断线重连检测超时（秒），默认 6
  --version <ver>             NPC 版本号，默认 0.26.39
  --binary-url <url>          自定义 npc 二进制或 tar.gz 下载地址（如 PR364 修复版）
  --install-dir <dir>         Linux 安装目录，默认 /opt/npc
  --conf-only <path>          仅生成/更新 npc.conf（适用于群晖 NAS Docker/Container Manager，自动备份旧配置）
  -h, --help                  显示帮助
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --server) SERVER="${2:-}"; shift 2 ;;
    --vkey) VKEY="${2:-}"; shift 2 ;;
    --type) CONN_TYPE="${2:-kcp}"; shift 2 ;;
    --disconnect-timeout) DISCONNECT_TIMEOUT="${2:-6}"; shift 2 ;;
    --version) NPC_VERSION="${2:-0.26.39}"; shift 2 ;;
    --binary-url) BINARY_URL="${2:-}"; shift 2 ;;
    --install-dir) INSTALL_DIR="${2:-/opt/npc}"; shift 2 ;;
    --conf-only) CONF_ONLY="${2:-}"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "未知参数: $1" >&2; usage; exit 1 ;;
  esac
done

if [[ -z "$SERVER" || -z "$VKEY" ]]; then
  echo "错误：必须指定 --server 与 --vkey" >&2
  usage
  exit 1
fi

write_conf() {
  local dst="$1"
  mkdir -p "$(dirname "$dst")"
  if [[ -f "$dst" ]]; then
    local bak="${dst}.bak-$(date +%Y%m%d%H%M%S)"
    cp -f "$dst" "$bak"
    echo "[npc-install] 已备份旧配置至: $bak"
  fi
  cat > "${dst}.tmp" <<EOF
[common]
server_addr=${SERVER}
conn_type=${CONN_TYPE}
vkey=${VKEY}
auto_reconnection=true
disconnect_timeout=${DISCONNECT_TIMEOUT}
EOF
  chmod 600 "${dst}.tmp"
  mv -f "${dst}.tmp" "$dst"
  echo "[npc-install] 已写入配置: $dst"
}

if [[ -n "$CONF_ONLY" ]]; then
  write_conf "$CONF_ONLY"
  echo "[npc-install] 配置已更新。若使用 Docker / 群晖 Container Manager，请重启对应 npc 容器使其生效。"
  exit 0
fi

detect_arch() {
  case "$(uname -m)" in
    x86_64|amd64) echo "amd64" ;;
    aarch64|arm64) echo "arm64" ;;
    armv7l|armv7) echo "arm_v7" ;;
    *) echo "不支持的架构: $(uname -m)" >&2; exit 1 ;;
  esac
}

ARCH="$(detect_arch)"
mkdir -p "$INSTALL_DIR"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

if [[ -n "$BINARY_URL" ]]; then
  echo "[npc-install] 从自定义地址下载 NPC: $BINARY_URL"
  curl -fsSL "$BINARY_URL" -o "$TMP/npc.pkg"
  if [[ "$BINARY_URL" == *.tar.gz || "$BINARY_URL" == *.tgz ]]; then
    tar -xzf "$TMP/npc.pkg" -C "$TMP"
    BIN="$(find "$TMP" -maxdepth 3 -type f -name npc | head -n 1)"
    [[ -n "$BIN" ]] || { echo "压缩包中未找到 npc 二进制" >&2; exit 1; }
    install -m 755 "$BIN" "${INSTALL_DIR}/npc"
  else
    install -m 755 "$TMP/npc.pkg" "${INSTALL_DIR}/npc"
  fi
else
  URL="https://github.com/yisier/nps/releases/download/v${NPC_VERSION}/linux_${ARCH}_client.tar.gz"
  echo "[npc-install] 下载 NPC v${NPC_VERSION} (linux_${ARCH})..."
  curl -fsSL "$URL" -o "$TMP/npc.tar.gz"
  tar -xzf "$TMP/npc.tar.gz" -C "$TMP"
  install -m 755 "$TMP/npc" "${INSTALL_DIR}/npc"
fi

write_conf "${INSTALL_DIR}/npc.conf"

if command -v systemctl >/dev/null 2>&1 && [[ -d /etc/systemd/system ]]; then
  cat > /etc/systemd/system/npc.service <<EOF
[Unit]
Description=NPC client managed by vps-hub
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
WorkingDirectory=${INSTALL_DIR}
ExecStart=${INSTALL_DIR}/npc -config=${INSTALL_DIR}/npc.conf
Restart=always
RestartSec=3s
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
EOF
  systemctl daemon-reload
  systemctl enable npc
  systemctl restart npc
  sleep 2
  systemctl is-active npc && echo "[npc-install] npc.service 已启动并设为开机自启"
else
  echo "[npc-install] 未检测到 systemd，可手动运行: ${INSTALL_DIR}/npc -config=${INSTALL_DIR}/npc.conf"
fi
