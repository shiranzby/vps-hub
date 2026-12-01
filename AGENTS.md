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
4. **NPS KCP 热更新与 NPC 迁移原则**：
   - `nps` 默认使用 `bridge_type=kcp`，客户端（vkey）、域名隧道、TCP/UDP 端口隧道均通过 `nps-web` 的热更新 API（或 NPS `127.0.0.1:9402` 本地管理 API）管理，避免无故 `systemctl restart nps` 导致客户端 KCP 会话卡死。
   - 若需规避上游 `v0.26.39` 关闭队列忙循环（PR364），可在 `vps.json` 中设置 `installed.nps.config.binary_url` 指向修复版二进制后重装。
   - 被穿透设备（Linux / 群晖 NAS）统一使用 `scripts/npc-install.sh`（支持 `--conf-only <path>` 自动备份并更新 `npc.conf`，或直接安装 `npc.service`），也可在 `nps-web` 面板点击「生成 NPC 配置」一键复制。
5. **EasyTier KCP 代理默认关闭**：
   - `easytier.config.enable_kcp_proxy` 保持 `false`（除非用户明确要求开启），避免部分 NAT/Wi-Fi 出现 Ping 通但 TCP 超时。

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
- 需要前台管理页时使用 `--with-web`（会自动先装 `panel-core` 依赖）：
```bash
vpsctl install --with-web sing-box nps easytier
```
- 需要完整原版瑞士双列链路看板（含带宽趋势图、ECharts 各地延迟地图、右侧六入口订阅栏、NAS 索引与代理统计）时，直接安装 `subd-panel` 插件（默认监听 `0.0.0.0:9506`，与 `panel-core` 二选一或错开端口并存）：
```bash
vpsctl install subd-panel
vpsctl config set subd-panel brand_name "SG-VPS"
vpsctl config set subd-panel subscribe_host "example.com"
vpsctl apply subd-panel
```
- 仅需纯后台脚本（例如小鸡只要探针）时直接安装：
```bash
vpsctl install shypanel-agent
```

### Step 3：按用户指定修改端口、密码与参数
使用 `vpsctl config set`（自动写回 `vps.json` 并触发该插件 `apply.sh`）：
```bash
vpsctl config set panel-core listen "127.0.0.1:9506"
vpsctl config set panel-core admin_user "<用户名>"
vpsctl config set panel-core admin_password "<强密码>"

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
- `cd core/panel-core && go test ./...` 通过。
- 仓库内零个人密钥、Token、私密域名或真实 IP 硬编码。
