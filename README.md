# vps-hub

插件化、声明式、零硬编码的轻量级 VPS 服务、基础设施与 Web 管理面板仓库。

> **AI Agent 友好**：可直接将本仓库链接发给 AI（如 Antigravity / Claude Code / Codex），告诉它你要装哪些插件、分别放什么端口、绑定什么域名与证书。AI 请优先阅读 [AGENTS.md](./AGENTS.md)。

---

## 一、核心设计理念

1. **底座 + 双层插件解耦**
   - **纯服务脚本插件**（`plugins/<id>/`）：可独立安装运行，不强绑任何前端面板（适合 512MB 级小内存 VPS）。
   - **配套前端管理页插件**（`plugins/<id>-web/`）：安装脚本时加 `--with-web` 可顺带安装，自动热挂载到面板侧边栏，无需重新编译面板。
   - **唯一统一面板底座**（`subd-panel`）：零外部依赖 Go 单二进制，将瑞士极简双列链路看板（CPU/内存/磁盘/流量、延迟地图、多格式订阅、NPS/NAS 管理）与 `/hub` 声明式插件中心（自动发现全部 `*-web` 插件、按 `config_schema` 双向同步 `vps.json`、整机导出迁移）合二为一，彻底消除双面板分裂。
2. **单一真相源（`/etc/vps-hub/vps.json`）双向严格同步**
   - **文件 → 服务 → 前端**：直接编辑 `/etc/vps-hub/vps.json` 或执行 `vpsctl config set`，运行 `vpsctl apply` 即同步到底层服务，前端页面实时读取最新值。
   - **前端 → 文件 → 服务**：在面板修改任意配置点击「保存并应用生效」，后端先按 `config_schema` 校验并原子写回 `/etc/vps-hub/vps.json`（自动保留最近 20 份历史备份），再执行该插件 `apply.sh` 生效。
3. **内置系统级基础设施层（无独立服务插件的共享资产）**
   - **多账号 Cloudflare DNS 自动同步**：自动扫描 `/root/.secrets/cloudflare*.ini`，按最长后缀匹配 Zone，零硬编码域名。
   - **Let's Encrypt HTTPS 证书自动校验与 DNS-01 签发**：自动扫描 `/etc/letsencrypt/live/*/fullchain.pem` SAN，缺失时自动签发并续期。
   - **Nginx 声明式反代生成与安全回滚**：根据 `vps.json` 中 `infra.domains[].routes` 生成反代配置，`nginx -t` 不通过自动回滚。
4. **整机一键打包迁移**
   - `vpsctl export` 自动打包 `/etc/vps-hub/vps.json`、每个已装插件声明的 `backup_paths`、以及 `infra` 层声明的 Cloudflare 凭据、HTTPS 证书与 Nginx 配置。
   - 新 VPS 上一行 `install.sh --restore` 自动按依赖顺序重装所有插件并同步域名/证书/Nginx。

---

## 二、一键安装与迁移命令

### 1. 交互式安装（安装底座后勾选插件）
```bash
curl -fsSL https://raw.githubusercontent.com/shiranzby/vps-hub/main/install.sh | bash
```

### 2. 非交互指定插件安装（适合自动化与 AI 部署）
```bash
curl -fsSL https://raw.githubusercontent.com/shiranzby/vps-hub/main/install.sh | bash -s -- \
  --plugins subd-panel,sing-box,sing-box-web,nps,nps-web,easytier,easytier-web,static-site,firewall-hardening,swap-zram-tuner,backup-sync,notify-bot
```

### 3. 私有仓库拉取（可选 Token）
```bash
VPS_HUB_REPO="https://github.com/OWNER/vps-hub.git" \
VPS_HUB_TOKEN="ghp_your_token" \
curl -fsSL -H "Authorization: token $VPS_HUB_TOKEN" \
  https://raw.githubusercontent.com/OWNER/vps-hub/main/install.sh | bash
```

### 4. 旧机导出与新机一键迁移
```bash
# 旧 VPS 导出整机状态（含 vps.json、密钥、证书、Nginx 与各插件持久化目录）
vpsctl export /root/vps-hub-backup.tar.gz

# 新 VPS 一键还原全部插件、配置与基础设施
curl -fsSL https://raw.githubusercontent.com/shiranzby/vps-hub/main/install.sh | bash -s -- \
  --restore /root/vps-hub-backup.tar.gz
```

---

## 三、给 AI 丢链接时的常用指令示例

直接把本仓库地址发给 AI，并按需求描述即可：

> 「按 `https://github.com/shiranzby/vps-hub` 的 `AGENTS.md` 帮我部署这台 VPS：
> - 安装 `subd-panel`（唯一面板底座，监听 `127.0.0.1:9506`，密码设 `xxxx`）
> - 安装 `sing-box` + `sing-box-web`（VLESS Reality 放 `8443`，Hysteria2 放 `9501`）
> - 安装 `nps` + `nps-web`（KCP 桥接 `9502`，管理端 `9402`，HTTP 汇聚 `9403`）
> - 安装 `easytier` + `easytier-web`（端口 `11010`，关闭 KCP 代理）
> - 域名 `vps.example.com` 与 `*.nas.example.com`，Cloudflare Token 是 `...`，配好 DNS、泛域名证书和 Nginx 反代。」

---

## 四、插件清单与端口自定义速查表

所有端口与参数均可在安装后通过 `vpsctl config set <插件ID> <参数名> <值>` 或直接在 Web 面板 / `/etc/vps-hub/vps.json` 修改，**无任何写死端口**。

| 服务插件 | 配套 `-web` 插件 | 默认端口 / 协议 | 关键可配置参数（`vpsctl config set`） | 备份路径（`backup_paths`） |
|---|---|---|---|---|
| `subd-panel` | （唯一统一底座 + `/hub`） | `127.0.0.1:9506` TCP | `listen`, `brand_name`, `profile_title`, `subscribe_host`, `https_port`, `traffic_gb`, `expire_date` | `/etc/subd`, `/etc/vps-hub/vps.json` |
| `sing-box` | `sing-box-web` | `443` TCP (VLESS)<br>`9501` UDP (Hy2) | `vless_port`, `hy2_port`, `node_name`, `node_host`, `sni`, `loopback_domains`, `dns_server` | `/etc/sing-box` |
| `nps` | `nps-web` | `9502` UDP/TCP (桥接)<br>`127.0.0.1:9402` (管理)<br>`127.0.0.1:9403` (汇聚) | `bridge_type` (`kcp`/`tcp`), `bridge_port`, `http_proxy_port`, `web_port`, `web_username`, `web_password`, `disconnect_timeout` | `/opt/nps/conf` |
| `frp` | `frp-web` | `7000` TCP/KCP<br>`7001` QUIC<br>`127.0.0.1:7500` (管理) | `bind_port`, `kcp_bind_port`, `quic_bind_port`, `vhost_http_port`, `dashboard_port`, `auth_token` | `/etc/frp/frps.toml` |
| `static-site` | `static-site-web` | `0 MB` 常驻（Nginx 托管） | `domain`, `include_www`, `site_title`, `icp_number`, `mps_number`, `web_root`, `https_ports` | `/etc/nginx/sites-available/vps-hub-static.conf` |
| `caddy-proxy` | — | `80 / 443`（自动 HTTPS） | `acme_email`, `https_port`（可选替代 Nginx + certbot） | `/etc/caddy/Caddyfile` |
| `firewall-hardening` | `firewall-web` | `nftables` 内核级 | `ssh_port`, `allow_http_https`, `extra_tcp_ports`, `extra_udp_ports`, `disable_ssh_password` | `/etc/nftables.d/vps-hub.nft` |
| `swap-zram-tuner` | — | `0 MB` 常驻（一次性调优） | `enable_zram`, `zram_percent`, `zram_algo`, `swappiness`, `enable_bbr`, `udp_buf_mb` | `/etc/sysctl.d/99-vps-hub-tuner.conf` |
| `backup-sync` | — | `0 MB` 常驻（systemd timer） | `schedule`, `provider` (`local`/`webdav`/`rclone`), `remote_url`, `encrypt_passphrase`, `keep_local` | `/etc/vps-hub/backup-sync.env` |
| `notify-bot` | — | `0 MB` 常驻（告警通知） | `channel` (`telegram`/`wecom`/`bark`/`webhook`), `bot_token`, `chat_id`, `webhook_url`, `check_schedule` | `/usr/local/bin/vps-hub-notify` |
| `nas-index` | （挂载至 `subd-panel`） | 无独立监听 | `nas_local_ip`, `edit_token`（安装后侧边栏才出现 `/nas` 并注入订阅回源规则） | `/var/lib/nasidx` |
| `agent-stats` | （挂载至 `subd-panel`） | 无独立监听 | 无（安装后侧边栏才出现 `/agent` 代理访问统计） | `/var/lib/agentstats` |
| `easytier` | `easytier-web` | `11010` TCP/UDP<br>`11012` TCP (WS) | `hostname`, `ipv4`, `network_name`, `network_secret`, `port`, `ws_port`, `enable_kcp_proxy`, `relay_all_peer_rpc` | `/opt/easytier/config.toml` |
| `rustdesk` | `rustdesk-web` | `21115-21119` TCP<br>`21116` UDP | `relay_host`, `key_only`, `always_use_relay` | `/opt/rustdesk/id_ed25519*` |
| `wireguard` | `wireguard-web` | `51820` UDP | `address`, `listen_port`, `private_key`, `public_key`, `peers_json` | `/etc/wireguard` |
| `shypanel-agent` | `shypanel-agent-web` | 无监听（主动上报） | `panel_url`, `node_id`, `node_secret`, `interval_sec`, `agent_download_url` | `/opt/vps-hub-monitor/config.json` |
| `speed-latency` | `speed-latency-web` | 无监听（定时采集） | `interval_min`, `targets`, `speed_test_url` | `/var/lib/vps-hub-probe/latest.json` |

> **端口冲突提示**：如果本机同时部署 Nginx HTTPS（`443`）与 `sing-box` VLESS Reality，请将 `sing-box` 的 `vless_port` 改为非 443 端口（如 `8443` 或 `9443`），或者使用 Nginx stream SNI 分流。

---

## 五、域名、HTTPS 证书与 Nginx 基础设施层（`infra`）

对于不属于单个插件但整机必须同步的系统级资产（域名 DNS、HTTPS 证书、Nginx 反代、额外备份目录），统一声明在 `/etc/vps-hub/vps.json` 的 `infra` 字段中（完整范本见 [examples/vps.example.json](./examples/vps.example.json)）：

### 1. 放置 Cloudflare 凭据（支持多账号自动发现）
在 `/root/.secrets/` 下按账号放置 `cloudflare*.ini`（权限 `600`）：
```ini
# 方式 A：API Token（推荐）
dns_cloudflare_api_token = your_cloudflare_api_token
```
```ini
# 方式 B：Global API Key
dns_cloudflare_email = you@example.com
dns_cloudflare_api_key = your_global_api_key
```

### 2. 在 `/etc/vps-hub/vps.json` 声明域名与路由
```json
"infra": {
  "domains": [
    {
      "domain": "vps.example.com",
      "wildcard": true,
      "cert_name": "vps-main",
      "cf_ini": "/root/.secrets/cloudflare.ini",
      "routes": [
        { "host": "vps.example.com", "upstream": "127.0.0.1:9506", "websocket": true },
        { "host": "nps.vps.example.com", "upstream": "127.0.0.1:9402", "websocket": true },
        { "host": "*.vps.example.com", "upstream": "127.0.0.1:9403", "websocket": true }
      ]
    }
  ],
  "dns_sync": {
    "enabled": true,
    "proxied": false,
    "sync_ipv6": false
  },
  "extra_backup_paths": [
    "/etc/nginx/sites-available",
    "/etc/nginx/sites-enabled",
    "/etc/letsencrypt/renewal",
    "/etc/letsencrypt/archive"
  ]
}
```

### 3. 一键同步与校验
```bash
vpsctl infra check   # 检查当前已发现的 Cloudflare 凭据、证书 SAN 与声明域名
vpsctl infra dns     # 按 host.ipv4 / ipv6 同步 Cloudflare A/AAAA 记录
vpsctl infra cert    # 校验证书 SAN，缺失时自动调用 certbot dns-cloudflare 签发
vpsctl infra nginx   # 生成 /etc/nginx/sites-available/vps-hub-managed.conf，nginx -t 通过后重载
vpsctl infra sync    # 依次执行 dns -> cert -> nginx 全量同步
```
以上操作同样在 Web 面板「整机配置与迁移」页提供了一键按钮。

---

## 六、常用 CLI 命令 (`vpsctl`)

```bash
vpsctl list                                  # 列出仓库全部插件与当前安装状态
vpsctl status                                # 查看已安装插件与 systemd 运行状态
vpsctl install [--with-web] <id...>          # 安装插件（加 --with-web 自动装配套前台页）
vpsctl remove <id...>                        # 卸载插件（自动联动卸载配套 -web）
vpsctl config get [plugin-id|host]           # 查看整机或单插件声明式配置
vpsctl config set <plugin-id|host> <k> <v>   # 修改配置并立即调用 apply.sh 同步
vpsctl apply [--all | <id...>]               # 按 /etc/vps-hub/vps.json 同步底层配置
vpsctl infra <check|dns|cert|nginx|sync>     # 同步 DNS / HTTPS 证书 / Nginx 反代
vpsctl export [output.tar.gz]                # 导出整机迁移包
vpsctl restore <backup.tar.gz>               # 在新 VPS 上一键还原整机
vpsctl self-update [--repo-only] [--force-bin] [--build-local]
                                             # 拉取仓库最新代码，并自动 SHA256 校验更新预编译 subd 二进制
```

> **预编译二进制说明**：`plugins/subd-panel/install.sh` 与 `vpsctl self-update` 默认从 GitHub Releases（`subd-latest`）拉取与本机架构匹配的 `subd-linux-{amd64,arm64}` 预编译二进制并执行 SHA256 校验与 `--version` 原子替换，无需在 VPS 安装 `golang-go`（避免小内存主机编译 OOM）。如需强制本机源码编译，可在安装时设置 `VPS_HUB_SOURCE_BUILD=1`，或在更新时传入 `vpsctl self-update --build-local`；若仅更新仓库脚本请使用 `--repo-only`。

---

## 七、扩展新插件规范

1. 在 `plugins/<id>/` 新建目录并在 `registry.json` 中登记。
2. **服务插件**需包含：
   - `plugin.json`：声明 `id`, `name`, `type: "service"`, `web_plugin`, `systemd_service`（或 `systemd_services`）, `backup_paths`, `config_schema`。
   - `install.sh`：安装二进制与 systemd 单元（调用 `lib/common.sh` 的 `hub_apply_systemd_limits` 自动适配 `tiny`/`standard` 内存档位）。
   - `apply.sh`：仅从 `/etc/vps-hub/vps.json` 读取配置并幂等渲染服务配置、热重载/重启服务。
   - `uninstall.sh`：移除 systemd 服务（保留数据目录便于误操作恢复）。
3. **配套前端插件（`<id>-web`）**需包含：
   - `plugin.json`：声明 `type: "web"`, `requires: ["subd-panel", "<id>"]`, `target_service: "<id>"`, `menu`, `ui: "ui/index.html"`, `actions: { ... }`。
   - `ui/index.html`：轻量 HTML/JS 片段，通过 `window.vpsHub.action('<id>-web', '<action>', payload)` 调用白名单脚本；下方声明式配置表单由统一底座 `subd-panel` 插件中心 (`/hub`) 自动根据 `target_service` 的 `config_schema` 渲染并双向同步。
