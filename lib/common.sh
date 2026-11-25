#!/usr/bin/env bash
# 共享 Shell 辅助函数库（供各插件 install.sh / apply.sh / uninstall.sh 引用）
set -euo pipefail

HUB_DIR="${VPS_HUB_DIR:-/opt/vps-hub}"
STATE_FILE="${VPS_HUB_STATE_FILE:-/etc/vps-hub/vps.json}"
HELPER_PY="$HUB_DIR/lib/state.py"

hub_log()  { printf '[plugin] %s\n' "$*"; }
hub_warn() { printf '[plugin:WARN] %s\n' "$*" >&2; }

# 读取 /etc/vps-hub/vps.json 中某插件的单个配置键，或 host 字段
hub_cfg() {
  local scope="$1" key="$2" default="${3:-}"
  python3 "$HELPER_PY" get-val "$STATE_FILE" "$scope" "$key" "$default"
}

# 读取服务器内存档位（tiny / standard）
hub_mem_profile() {
  hub_cfg "host" "memory_profile" "standard"
}

# 自动生成 systemd MemoryMax / GOMEMLIMIT drop-in（适配 512M 轻量小鸡）
hub_apply_systemd_limits() {
  local svc="$1" tiny_mem="$2" std_mem="$3" gomem_tiny="${4:-}" gomem_std="${5:-}"
  local prof mem gomem
  prof="$(hub_mem_profile)"
  if [[ "$prof" == "tiny" ]]; then
    mem="$tiny_mem"
    gomem="$gomem_tiny"
  else
    mem="$std_mem"
    gomem="$gomem_std"
  fi
  mkdir -p "/etc/systemd/system/${svc}.service.d"
  {
    echo "[Service]"
    [[ -n "$mem" ]] && echo "MemoryMax=${mem}"
    if [[ -n "$gomem" ]]; then
      echo "Environment=GOMEMLIMIT=${gomem}"
      echo "Environment=GOGC=25"
    fi
  } > "/etc/systemd/system/${svc}.service.d/vps-hub-mem.conf"
}

# 检测系统架构（amd64 / arm64）
hub_arch() {
  case "$(uname -m)" in
    x86_64|amd64) echo "amd64" ;;
    aarch64|arm64) echo "arm64" ;;
    *) echo "$(uname -m)" ;;
  esac
}

# 安全卸载 systemd 服务
hub_remove_systemd() {
  local svc="$1"
  systemctl disable --now "$svc" >/dev/null 2>&1 || true
  rm -f "/etc/systemd/system/${svc}.service"
  rm -rf "/etc/systemd/system/${svc}.service.d"
  systemctl daemon-reload >/dev/null 2>&1 || true
}
