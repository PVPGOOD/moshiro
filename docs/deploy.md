# 容器与部署说明

CI/CD 在推送 `v*` 标签后统一构建交付产物：

1. **原生发行包**：[GitHub Releases](https://github.com/PVPGOOD/moshiro/releases)
2. **多架构容器镜像**（复用同一批原生二进制打包，支持 `linux/amd64`、`linux/arm64`）：
   - `ghcr.io/pvpgood/moshiro-backend:<version>`（及 `:latest`，同时内置访客端与管理端静态产物）
   - `ghcr.io/pvpgood/moshiro-agent:<version>`（及 `:latest`）

### 原生发行包迁移

从 v0.7.22 的合并包首次升级到分包版本时，旧 Backend 会把新版本识别为仅更新前端。原生部署请手动升级一次。

1. 下载同一版本的 Backend、展示端和管理端压缩包，用 `SHA256SUMS` 校验后解压到临时目录。
2. 停止 Backend，备份原程序、前端目录和数据。替换原可执行文件及两个前端目录，保留文件权限、数据库、配置和启动参数。
3. 启动并确认版本，再从管理端获取新的节点安装命令。旧脚本仍会请求合并包。v0.7.22 Agent 已支持独立包，可自动升级。

后续 Backend 可自行更新程序和两份前端资源。容器部署方式不变。

### 首次设置

通过 HTTPS 打开展示端首页，填写本次启动日志中的 `claim_code`、用户名、邮箱和密码，提交后自动显示节点。完成前重启后端会更换认领码。

双端口模式下，展示端每个来源 IP 最多可连续提交 5 次，每 30 秒恢复一次机会。完成后，展示端的 `/setup` 和初始化接口返回 404。日常管理使用独立的管理端口。Agent 接入路径 `/api/v1/agent/` 转至管理端口，并保留 WebSocket 升级头。

### 同域登录

展示端从 `/api/v1/auth/status` 读取当前会话角色。访客可点击「登录」，管理员登录后可点击「进入后台」。同域部署时，反向代理将 `/login`、`/register`、管理页面及 `/api/v1/admin/` 转至管理端口，保留后端的管理员鉴权。两端共用 `/assets/`，展示端找不到的静态资源需回源管理端。认证接口统一走展示端口。独立私网部署时需单独配置登录和管理页面的路由。

### 原生服务自动更新

在托管服务中设置 `MOSHIRO_RUNTIME=managed` 和 `MOSHIRO_AUTO_UPDATE=1`，授予服务账号替换程序和网页目录的权限，并设置 systemd 的 `Restart=always`。服务启动一分钟后首次检查，之后每 15 分钟检查 GitHub 最新正式 Release。只有版本更高、标签符合 `vX.Y.Z` 且安装包和校验清单齐全时才自动安装。每个目标版本只自动尝试一次，失败后可以在管理端手动重试。去掉自动更新变量并重启即可停用。

管理端和 MCP 的检查更新操作只查询版本。手动更新节点可在节点页单独或批量触发。

新版本后端通过启动检查并确认完整发行包后，通过 WSS 通知版本落后的在线节点，离线节点重新连接时补发。节点自行下载并校验，默认每 6 小时独立检查一次作为兜底。Agent 的静默更新由节点配置单独控制。稳定通道使用最新 Release，固定版本按指定标签查找 Release。纯 `dev` 构建不参加稳定版比较，开发部署可用 `git describe --tags --long --match 'v*'` 作为版本号，按最近正式版的主、次、补丁版本比较。

### 低内存部署

后端启动时不再解压或下载 IP 库。首次查询使用已有索引，并触发后台检查。缺少索引时暂时使用其他可用数据源。ip2asn、RIPE IPmap 与 bgp.tools ASN 目录 按行导入磁盘上的 SQLite 索引，构建期间需为新旧两份索引预留空间。后台检查按需触发，默认间隔 24 小时。

设置后端环境变量 `MOSHIRO_DISABLE_ASN=1` 可跳过本地 IP 归属数据库加载与自动刷新，保留已下载的缓存。此时后端 IP 归属查询和路由归属补全不可用，节点连接和遥测不受影响。移除变量并重启后恢复。

### 双端口访客 / 管理隔离（原生直连 Tunnel）

`moshiro-backend` 原生支持双端口隔离监听，无需额外搭建反向代理分流管理端：

- **`-listen`（默认 `8080`）**：访客端静态页（`web/display`）与公开接口；启用 `-admin-listen` 时自动拦截 `/api/v1/admin/*`、`/api/v1/agent/*` 与 `/api/v1/mcp`（返回 404）。
- **`-admin-listen`（容器默认 `8081`）**：管理端 SPA（`web/admin`）与管理 / 鉴权 / MCP / **Agent 接入与配置下发接口（`/api/v1/agent/*`）**；可直接通过 Cloudflare Tunnel 分别将 `8080` 与 `8081` 映射到不同的访客域名与管理域名，访客入口不再暴露任何 Agent 控制面。
- 如需覆盖管理端与 MCP 签发的 Agent 安装/接入域名，可通过环境变量 `MOSHIRO_AGENT_ORIGIN` 指定。各平台安装目录、服务托管与重装步骤详见 [Agent 单文件运行](agent.md#单文件运行)。

## Docker Compose

配置文件：[deploy/compose/compose.yaml](../deploy/compose/compose.yaml)

```sh
docker compose -f deploy/compose/compose.yaml up -d
# 可选：预先设置 MOSHIRO_CREDENTIAL，再启动 Agent
docker compose -f deploy/compose/compose.yaml --profile agent up -d
```

可通过环境变量 `MOSHIRO_VERSION` 指定镜像版本、`MOSHIRO_BACKEND_URL` 指定 Agent 连接的 Backend 地址，弱网环境可设置 `MOSHIRO_IMAGE_PREFIX=docker.qwq.lu/` 通过镜像加速源拉取 Backend 与 Agent 镜像。

Compose 默认创建启用 IPv4 和 IPv6 的 `moshiro` 网络；Agent 上报公网 IPv6 仍需要宿主机支持 IPv6 出站连接。

## Podman Quadlet

单元文件：[deploy/quadlet/](../deploy/quadlet/)

```sh
cp deploy/quadlet/moshiro-*.container deploy/quadlet/moshiro-data.volume deploy/quadlet/moshiro.network ~/.config/containers/systemd/
systemctl --user daemon-reload
systemctl --user start moshiro-backend.service
```

如需运行 Agent，先将长期凭据通过标准输入交给 `podman secret create moshiro-agent-credential -`，再编辑 `moshiro-agent.container` 中的 `-backend` 地址，再启动 `moshiro-agent.service`。

Quadlet 使用启用 IPv4 和 IPv6 的 Podman 网络。Agent 上报公网 IPv6 仍需要宿主机有可用的 IPv6 出站连接。升级已有部署时，复制新版单元后执行 `systemctl --user daemon-reload`，再重启已运行的 Moshiro 服务以接入新网络。

### Quadlet 静默自动更新（每 5 分钟）与后台秒级触发

单元文件已启用 `AutoUpdate=registry`。在宿主机一次性安装更新脚本并启用定时器、`.path` 秒级触发器与 linger 后：
- **静默自动更新**：每 5 分钟自动检查镜像更新、拉取并重启（失败由 Podman 自动回滚）。
- **后台秒级触发与实时进度**：在管理端点击 **立即更新**（或通过 MCP 调用 `update_apply`）时，Backend 会写入 `/data/.podman-update-trigger`（零特权、无需挂载 Podman socket）；宿主机 `moshiro-auto-update.path` 立即启动 `moshiro-auto-update.sh`：
  - 优先探测 `python3` 并调用 `moshiro-auto-update.py`（在 PTY 下执行 `podman pull`，实时解析层下载字节进度回传管理端）；若宿主机未安装 `python3`，自动回落到内置纯 POSIX `sh` 兜底实现（支持阶段进度、超时与回滚）；
  - **支持 `docker.qwq.lu` 容器镜像兜底与切换**：同时覆盖 `moshiro-backend` 与 `moshiro-agent`，支持在管理端或 MCP（`update_container_policy`）切换 `直连优先 + 镜像兜底`（默认）、`镜像优先 + 直连兜底` 或 `仅直连官方源`（拉取加速源镜像后自动 tag 回官方镜像名）；
  - 通过 `podman unshare` 原子写回状态与日志（彻底规避 rootless Podman subuid 权限问题）；
  - 更新前自动备份上一版本镜像标签，遇到拉取失败、启动异常或超过 **10 分钟**未完成时自动取消触发并强制回退至上一版本；
  - 完整执行日志写入 `/data/.podman-update.log`，可在管理端与 MCP（`update_logs`）直接排查，卡住时亦可通过管理端或 MCP（`update_cancel`）随时取消触发。

```sh
mkdir -p ~/.local/bin ~/.config/systemd/user
install -m 0755 deploy/quadlet/moshiro-auto-update.sh ~/.local/bin/moshiro-auto-update.sh
install -m 0755 deploy/quadlet/moshiro-auto-update.py ~/.local/bin/moshiro-auto-update.py
cp deploy/quadlet/moshiro-auto-update.path deploy/quadlet/moshiro-auto-update.service ~/.config/systemd/user/
mkdir -p ~/.config/systemd/user/podman-auto-update.timer.d
cat > ~/.config/systemd/user/podman-auto-update.timer.d/override.conf <<'EOF'
[Timer]
OnCalendar=
OnCalendar=*:0/5
RandomizedDelaySec=30
EOF
systemctl --user daemon-reload
systemctl --user enable --now podman-auto-update.timer moshiro-auto-update.path
loginctl enable-linger "$USER"
```

如需手动立即检查并更新，也可执行 `systemctl --user start podman-auto-update.service`（或 `podman auto-update`）。
