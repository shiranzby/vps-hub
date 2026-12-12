#!/usr/bin/env bash
# ============================================================================
# vps-hub 一键引导安装脚本
# 用法（将 OWNER 替换为你的 GitHub 用户名或组织名）：
#   curl -fsSL https://raw.githubusercontent.com/OWNER/vps-hub/main/install.sh | bash
#
# 支持非交互参数：
#   curl -fsSL .../install.sh | bash -s -- --plugins subd-panel,sing-box,sing-box-web,nps,nps-web
#   curl -fsSL .../install.sh | bash -s -- --restore /root/vps-hub-backup.tar.gz
#   VPS_HUB_REPO="https://github.com/OWNER/vps-hub.git" VPS_HUB_TOKEN="ghp_xxx" bash install.sh
# ============================================================================
set -euo pipefail

REPO_URL="${VPS_HUB_REPO:-https://github.com/shiranzby/vps-hub.git}"
REPO_BRANCH="${VPS_HUB_BRANCH:-main}"
INSTALL_DIR="${VPS_HUB_DIR:-/opt/vps-hub}"
STATE_DIR="${VPS_HUB_STATE_DIR:-/etc/vps-hub}"
STATE_FILE="$STATE_DIR/vps.json"
BIN_LINK="/usr/local/bin/vpsctl"

PLUGINS_ARG=""
RESTORE_ARG=""
NON_INTERACTIVE=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --repo)       REPO_URL="$2"; shift 2 ;;
    --branch)     REPO_BRANCH="$2"; shift 2 ;;
    --plugins)    PLUGINS_ARG="$2"; NON_INTERACTIVE=1; shift 2 ;;
    --restore)    RESTORE_ARG="$2"; NON_INTERACTIVE=1; shift 2 ;;
    --yes|-y)     NON_INTERACTIVE=1; shift ;;
    -h|--help)
      cat <<'EOF'
vps-hub 一键安装与迁移脚本
选项:
  --repo <url>         指定仓库地址（默认从 VPS_HUB_REPO 读取）
  --branch <branch>    指定分支（默认 main）
  --plugins <a,b,c>    非交互安装指定插件列表（逗号分隔）
  --restore <tar.gz>   从备份包恢复整机配置并自动重装全部插件
  --yes, -y            非交互模式，仅安装底座
环境变量:
  VPS_HUB_TOKEN        私有仓库认证 Token（可选）
EOF
      exit 0
      ;;
    *) echo "未知参数: $1" >&2; exit 1 ;;
  esac
done

if [[ "${EUID:-$(id -u)}" -ne 0 ]]; then
  echo "[ERROR] 请使用 root 权限运行 install.sh（如 sudo bash install.sh）" >&2
  exit 1
fi

log() { printf '\033[1;34m[vps-hub]\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33m[WARN]\033[0m %s\n' "$*"; }

ensure_deps() {
  local need=()
  for cmd in curl git python3 tar jq; do
    command -v "$cmd" >/dev/null 2>&1 || need+=("$cmd")
  done
  if [[ ${#need[@]} -gt 0 ]]; then
    log "安装基础依赖: ${need[*]}"
    if command -v apt-get >/dev/null 2>&1; then
      export DEBIAN_FRONTEND=noninteractive
      apt-get update -qq && apt-get install -y -qq "${need[@]}" ca-certificates openssl
    elif command -v dnf >/dev/null 2>&1; then
      dnf install -y -q "${need[@]}" ca-certificates openssl
    elif command -v yum >/dev/null 2>&1; then
      yum install -y -q "${need[@]}" ca-certificates openssl
    else
      echo "[ERROR] 请手动安装基础依赖: ${need[*]}" >&2
      exit 1
    fi
  fi
}

clone_or_update_repo() {
  local clone_url="$REPO_URL"
  if [[ -n "${VPS_HUB_TOKEN:-}" && "$clone_url" == https://* ]]; then
    clone_url="https://x-access-token:${VPS_HUB_TOKEN}@${clone_url#https://}"
  fi
  if [[ -d "$INSTALL_DIR/.git" ]]; then
    log "更新已有仓库 $INSTALL_DIR ($REPO_BRANCH)..."
    git -C "$INSTALL_DIR" fetch --depth 1 origin "$REPO_BRANCH"
    git -C "$INSTALL_DIR" checkout -q "$REPO_BRANCH"
    git -C "$INSTALL_DIR" reset --hard "origin/$REPO_BRANCH"
  elif [[ -f "./bin/vpsctl" && -f "./registry.json" && "$INSTALL_DIR" != "$(pwd)" ]]; then
    log "检测到本地仓库目录，同步到 $INSTALL_DIR..."
    mkdir -p "$INSTALL_DIR"
    cp -a ./. "$INSTALL_DIR/"
  elif [[ ! -f "$INSTALL_DIR/bin/vpsctl" ]]; then
    log "拉取仓库到 $INSTALL_DIR..."
    mkdir -p "$(dirname "$INSTALL_DIR")"
    git clone --depth 1 --branch "$REPO_BRANCH" "$clone_url" "$INSTALL_DIR"
  fi
  chmod +x "$INSTALL_DIR/bin/vpsctl" "$INSTALL_DIR/install.sh"
  find "$INSTALL_DIR/plugins" -type f -name "*.sh" -exec chmod +x {} + 2>/dev/null || true
  ln -sf "$INSTALL_DIR/bin/vpsctl" "$BIN_LINK"
}

init_state_file() {
  mkdir -p "$STATE_DIR" "$STATE_DIR/backups"
  if [[ -f "$STATE_FILE" ]]; then
    log "检测到已有整机状态文件 $STATE_FILE，保持不变"
    return
  fi
  local host_name pub_v4 pub_v6 mem_mb mem_profile
  host_name="$(hostname 2>/dev/null || echo vps-node)"
  pub_v4="$(curl -4 -fsS --max-time 4 https://api.ipify.org 2>/dev/null || hostname -I 2>/dev/null | awk '{print $1}' || true)"
  pub_v6="$(curl -6 -fsS --max-time 4 https://api6.ipify.org 2>/dev/null || true)"
  mem_mb="$(awk '/MemTotal/ {printf "%d", $2/1024}' /proc/meminfo 2>/dev/null || echo 1024)"
  if [[ "$mem_mb" -le 768 ]]; then
    mem_profile="tiny"
  else
    mem_profile="standard"
  fi

  python3 - "$STATE_FILE" "$REPO_URL" "$REPO_BRANCH" "$host_name" "$pub_v4" "$pub_v6" "$mem_profile" <<'PYEOF'
import json, sys
path, repo_url, branch, name, v4, v6, prof = sys.argv[1:8]
doc = {
    "schema_version": 1,
    "repo": {"url": repo_url, "branch": branch},
    "host": {
        "name": name,
        "domain": "",
        "ipv4": v4,
        "ipv6": v6,
        "memory_profile": prof,
        "nginx_sites_dir": "/etc/nginx/sites-enabled",
        "certs_dir": "/etc/letsencrypt/live",
        "secrets_dir": "/root/.secrets",
    },
    "infra": {
        "domains": [],
        "dns_sync": {"enabled": True, "proxied": False, "sync_ipv6": False},
        "extra_backup_paths": [
            "/etc/nginx/sites-available",
            "/etc/nginx/sites-enabled",
            "/etc/letsencrypt/renewal",
            "/etc/letsencrypt/archive",
        ],
    },
    "installed": {},
}
with open(path, "w", encoding="utf-8") as f:
    json.dump(doc, f, indent=2, ensure_ascii=False)
    f.write("\n")
PYEOF
  chmod 600 "$STATE_FILE"
  log "已初始化整机状态文件 $STATE_FILE (memory_profile=$mem_profile, ipv4=${pub_v4:-未检测到})"
}

interactive_menu() {
  echo ""
  echo "============================================================"
  echo "  vps-hub 底座已就绪 · 请选择要安装的插件"
  echo "============================================================"
  "$BIN_LINK" list
  echo ""
  echo "提示："
  echo "  - 输入插件 ID（逗号或空格分隔），如: subd-panel sing-box nps easytier"
  echo "  - 加上 --with-web 可自动附带安装配套的 <插件名>-web 管理页"
  echo "  - 直接回车跳过，后续随时运行 vpsctl install <插件名> [--with-web]"
  echo ""
  read -r -p "要安装的插件（可追加 --with-web，直接回车跳过）: " selection </dev/tty || true
  [[ -z "${selection// /}" ]] && return 0

  local with_web=0
  local items=()
  for tok in ${selection//,/ }; do
    if [[ "$tok" == "--with-web" ]]; then
      with_web=1
    elif [[ -n "$tok" ]]; then
      items+=("$tok")
    fi
  done
  if [[ ${#items[@]} -gt 0 ]]; then
    if [[ "$with_web" -eq 1 ]]; then
      "$BIN_LINK" install --with-web "${items[@]}"
    else
      "$BIN_LINK" install "${items[@]}"
    fi
  fi
}

main() {
  ensure_deps
  clone_or_update_repo
  init_state_file

  if [[ -n "$RESTORE_ARG" ]]; then
    log "从备份包恢复整机状态: $RESTORE_ARG"
    "$BIN_LINK" restore "$RESTORE_ARG"
    exit 0
  fi

  if [[ -n "$PLUGINS_ARG" ]]; then
    IFS=',' read -r -a plist <<< "$PLUGINS_ARG"
    "$BIN_LINK" install "${plist[@]}"
    exit 0
  fi

  if [[ "$NON_INTERACTIVE" -eq 0 && -t 0 || -e /dev/tty ]]; then
    if [[ "$NON_INTERACTIVE" -eq 0 ]]; then
      interactive_menu
    fi
  fi

  echo ""
  log "安装完成！常用命令："
  echo "  vpsctl list                          查看全部可用与已安装插件"
  echo "  vpsctl install nps --with-web        安装插件并自动附带 -web 面板页"
  echo "  vpsctl status                        查看已装插件与服务运行状态"
  echo "  vpsctl apply --all                   按 /etc/vps-hub/vps.json 同步全部服务配置"
  echo "  vpsctl export /root/vps-backup.tgz   导出整机状态与插件数据用于迁移"
  echo "  vpsctl restore /root/vps-backup.tgz  在新 VPS 上一键还原全部插件与配置"
}

main "$@"
