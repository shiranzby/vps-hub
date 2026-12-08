# AGENTS.md — AI Agent 部署与运维操作手册

当用户把本仓库链接交给你并要求在 VPS 上安装指定插件、定制端口、配置域名/证书或做整机迁移时，请严格遵循以下确定性流程，**不要绕过 `/etc/vps-hub/vps.json` 手改底层配置或硬编码个人域名/密钥**。

---

## 1. 铁律（Invariant Rules）

1. **单一真相源**：所有主机元数据、基础设施域名/证书/路由、已装插件参数必须写入 `/etc/vps-hub/vps.json`。改完文件后通过 `vpsctl apply` 或 `vpsctl infra sync` 下发到底层服务，确保文件、底层服务、Web 面板三端永远一致。
2. **端口冲突预检**：
   - 若同时启用 Nginx HTTPS（443）和 `sing-box`，务必把 `sing-box.config.vless_port` 改为非 443 端口（如 `8443` / `9443`），或另行配置 Nginx stream 分流。
   - 修改任何端口前先用 `ss -tulnp` 核对本机端口占用。
3. **低内存保护（<= 768 MiB RAM）**：
   - `install.sh` 会自动将 `host.memory_profile` 设为 `tiny`，各插件的 `apply.sh` 会自动注入 `MemoryMax` 与 `GOMEMLIMIT`/`GOGC=25`。不要删掉 systemd drop-in 内存限额。
   - `subd-panel` 安装（`plugins/subd-panel/install.sh`）与底座更新（`vpsctl self-update`）默认通过 `lib/release_bin.py` 从 GitHub Releases 拉取预编译 `subd-linux-{amd64,arm64}` 并完成 SHA256 校验、`/usr/local/bin/subd --version` 自检与原子替换，避免小内存机器安装 `golang-go` 或本地 `go build` 触发 OOM；仅在显式传入 `vpsctl self-update --build-local`（或安装时 `VPS_HUB_SOURCE_BUILD=1`）时回退本机 Go 编译。可用 `vpsctl self-update --repo-only` 仅更新仓库脚本，或 `--force-bin` 强制重拉并重启 `subd`。
4. **NPS KCP 热更新与 NPC 迁移原则**：
   - `nps` 默认使用 `bridge_type=kcp`，客户端（vkey）、域名隧道、TCP/UDP 端口隧道均通过 `nps-web` 的热更新 API（或 NPS `127.0.0.1:9402` 本地管理 API）管理，避免无故 `systemctl restart nps` 导致客户端 KCP 会话卡死。
   - 若需规避上游 `v0.26.39` 关闭队列忙循环（PR364），可在 `vps.json` 中设置 `installed.nps.config.binary_url` 指向修复版二进制后重装。
   - 被穿透设备（Linux / 群晖 NAS）统一使用 `scripts/npc-install.sh`（支持 `--conf-only <path>` 自动备份并更新 `npc.conf`，或直接安装 `npc.service`），也可在 `nps-web` 面板点击「生成 NPC 配置」一键复制。
5. **EasyTier KCP 代理默认关闭**：
   - `easytier.config.enable_kcp_proxy` 保持 `false`（除非用户明确要求开启），避免部分 NAT/Wi-Fi 出现 Ping 通但 TCP 超时。
6. **链路看板（`subd-panel`）标准 `PanelPlugin` 槽位插件化**：
   - `subd-panel` 通过 [plugin_registry.go](core/subd-panel/plugin_registry.go) 与 [plugins_builtin.go](core/subd-panel/plugins_builtin.go) 实现标准插件自注册；底座仅负责登录鉴权、主机概览与 `/`、`/settings` 核心路由。
   - 导航、主栏卡片、右侧 390px 通顶栏卡片、`/speed` 测速子模块及底部进程状态条均按 `enabled_plugins`（兼容 `/etc/vps-hub/vps.json`）动态插槽装配，未启用时零渲染且接口返回 `404`：
     - `sing-box` → 右侧栏客户端订阅 / 代理链接（HY2·VLESS·SOCKS5·HTTP·HTTPS）/ 代理凭据 / 扫码导入（支持 `direct_only: true` 隐藏 CF）
     - `bandwidth-test` → 首页「带宽趋势」+ `/speed` 带宽历史 + `/api/speed/toggle`
     - `latency-probe` → 首页「各地延迟」KKCE 地图 + `/speed` 延迟观测 + `/api/latency/latest`（局部无刷新）+ `/api/latency/run`
     - `ai-reach` → 首页「AI 服务可达性」卡片（默认开启，可用 `-ai-reach` 关闭）
     - `outbound-guard` → 右侧栏「出站保护」卡片（如 GCP 190 GiB/月）并同步至月流量/订阅信息
     - `nps` → `/nps`；`nas-index` → `/nas`；`agent-stats` → `/agent`；`shypanel-agent` → 探针状态条
   - 节点预设模板见 `examples/preset-{full-vps,gcp-free,minimal-probe}.json`；后续新增功能只需新增 1 个实现 `PanelPlugin` 的文件并 `init()` 注册，无需改动底座。
7. **代理自订阅回环、服务端真链式、协议对齐与 GCP \$0 账单红线**：
   - **多节点协议对齐标准**：所有代理节点在部署 `sing-box` 时必须统一对齐完整入站协议：**VLESS Reality**（`8443`/`9501` TCP）、**Hysteria2**（`9501` UDP）、**Mixed（HTTP + SOCKS5）**（`9504` TCP，带 `users` 鉴权）、以及 **HTTPS 代理**（`9507` TCP TLS）；同时每个节点需保留一个**灰云直连域名**（如 `direct.<主域名>`）供 SOCKS5/HTTP/HY2/VLESS 直连，避免橙云阻断非 HTTP 流量。
   - **自订阅回环**：客户端订阅规则将面板域名指向代理组时，`sing-box` 服务端通过 `route-options (override_address: "127.0.0.1")` + `direct` 承接本机面板域名 `80/443`，确保连着本机代理也能毫秒级更新自身订阅。
   - **链式落地代理**：优先采用服务端 `sing-box` `hysteria2` 多用户 `auth_user` 路由转发（单跳客户端→中转机→美西落地，延迟仅增加两机间内网 RTT）；**禁止**用客户端 `dialer-proxy` 套娃双层握手（会引入多次跨洋 RTT 与 HY2-over-HY2 抖动）。
   - **GCP 永久免费主机红线**：DNS 仅用灰云（`proxied: false`，避免被橙云触发 Carrier Peering 回源计费）；Nginx 默认开启未知 Host / 直连 IP 零字节丢弃（`return 444` + `ssl_reject_handshake on`）；代理出口对 Cloudflare/Fastly/Akamai CIDR 先 `resolve (ipv4_only)` 再分流至非 CF 落地节点；监控探针经本机代理上报；严守 190 GiB/月 硬熔断上限。

---

## 2. 标准部署流程（从零到上线）

### Step 1：拉取并初始化底座
```bash
curl -fsSL https://raw.githubusercontent.com/shiranzby/vps-hub/main/install.sh | bash -s -- --yes
```
检查生成的 `/etc/vps-hub/vps.json` 中 `host.ipv4`、`host.memory_profile` 是否准确；按用户要求设置 `host.name` 与 `host.domain`：
```bash
vpsctl config set host name "<主机名>"
vpsctl config set host domain "<主域名>"
```

### Step 2：按需安装用户指定的插件
- 统一唯一面板底座为 `subd-panel`（内建链路看板、多格式订阅与 `/hub` 插件中心，支持动态挂载全部 `*-web` 插件与双向同步 `vps.json`）；加 `--with-web` 会自动先装 `subd-panel` 依赖：
```bash
vpsctl install --with-web sing-box nps easytier static-site firewall-hardening
```
- 自定义面板基础信息：
```bash
vpsctl config set subd-panel brand_name "VPS-Panel"
vpsctl config set subd-panel subscribe_host "<主域名>"
vpsctl apply subd-panel
```
- 仅需纯后台脚本（例如小鸡只要探针）时直接安装：
```bash
vpsctl install shypanel-agent
```

### Step 3：按用户指定修改端口、密码与参数
使用 `vpsctl config set`（自动写回 `vps.json` 并触发该插件 `apply.sh`）：
```bash
vpsctl config set subd-panel listen "127.0.0.1:9506"
vpsctl config set subd-panel admin_user "<用户名>"
vpsctl config set subd-panel admin_password "<强密码>"

vpsctl config set sing-box vless_port 8443
vpsctl config set sing-box hy2_port 9501
vpsctl config set nps bridge_port 9502
vpsctl config set easytier port 11010
```
（或直接原子更新 `/etc/vps-hub/vps.json` 后执行 `vpsctl apply --all`。）

### Step 4：配置域名、Cloudflare DNS、HTTPS 证书与 Nginx 反代
1. 将用户提供的 Cloudflare Token/Key 写入 `/root/.secrets/cloudflare.ini`（多账号可放 `cloudflare-<name>.ini`，权限 `chmod 600`）。
2. 将域名与反代路由写入 `/etc/vps-hub/vps.json` 的 `infra.domains`（参考 `examples/vps.example.json`）。
3. 确保已安装 Nginx（`apt-get install -y nginx`），执行一键同步：
```bash
vpsctl infra sync
```
若仅想分步验证，依次执行：`vpsctl infra dns` → `vpsctl infra cert` → `vpsctl infra nginx`。

### Step 5：放行防火墙并做最终验收
必须验证并向用户汇报以下真实输出（禁止跳过实测）：
1. `vpsctl status`：所有已装插件对应 `systemd` 服务为 `active`。
2. `ss -tulnp`：确认所有用户指定的端口处于 `LISTEN`。
3. `nginx -t` 与 `curl -skI https://<domain>/`：确认 HTTPS 证书有效、反代返回正常状态码。
4. `free -h`：确认小内存机器内存余量健康。

---

## 3. 整机迁移流程（旧 VPS → 新 VPS）

1. **旧机导出**：
   ```bash
   vpsctl export /root/vps-hub-backup.tar.gz
   ```
2. **传到新机并还原**：
   ```bash
   curl -fsSL https://raw.githubusercontent.com/shiranzby/vps-hub/main/install.sh | bash -s -- \
     --restore /root/vps-hub-backup.tar.gz
   ```
3. **如新机公网 IP 变更**：
   更新 `host.ipv4`（及 `host.ipv6`）后同步 DNS 与各插件：
   ```bash
   vpsctl config set host ipv4 "<新公网IPv4>"
   vpsctl apply --all
   vpsctl infra sync
   ```

---

## 4. 新增插件开发检查清单

修改或新增 `plugins/<id>/` 后，在提交前必须校验：
- `registry.json` 与 `plugins/<id>/plugin.json` 的 `id`、`type`、`web_plugin` / `target_service` 一致。
- 所有 `.sh` 与 `bin/vpsctl` 使用 LF 换行符并通过 `bash -n`。
- 所有 HTML 内联 `<script>` 通过 `node --check`，不使用多余装饰性 SVG/Emoji。
- `cd core/subd-panel && go test -count=1 ./...` 全部通过（含插件清单一致性、双向配置同步与全仓防硬编码守卫测试）。
- 仓库内零个人密钥、Token、私密域名或真实 IP 硬编码。
