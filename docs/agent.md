# Agent 设计与接口契约

本文档定义 Moshiro Agent 的初始化部署、控制面协议、状态机、安全边界、数据上报、更新策略与 TCP/QUIC 窗口测量契约。`agent/` 作为独立 Go 模块（`agent/go.mod`）构建和维护，保持零重型依赖、轻量化交付。

协议细节拆分为两份独立规范：
- Backend 对 Agent 暴露的 REST + WSS 规范：[backend-agent-api.md](backend-agent-api.md)
- Agent 自身的本地轻量 REST 规范：[agent-local-api.md](agent-local-api.md)

## 1. 一键部署与节点认领

管理员在管理端填写节点信息（名称、区域/标签、探测地址与端口、允许协议）后，后端签发**短期一次性认领令牌**（默认 15 分钟有效，兑换即失效），并生成两条安装指令。每条链接使用独立的五位短码，包含大小写字母和数字，区分大小写。任选一条执行即可，认领成功或重签后两条链接同时失效。请勿分享链接。

- Linux / OpenWrt / macOS：
  ```sh
  curl -fsSL https://<origin>/<shell_code> | sh
  ```
- Windows（PowerShell）：
  ```powershell
  irm https://<origin>/<windows_code> | iex
  ```

### 单文件运行

Agent 只需要一个可执行文件。服务端通过 WSS 下发节点身份、探测端口、协议、对端授权、任务计划、上报周期和更新策略。首次收到配置后才启动探测监听，进程重启后重新同步。运行配置只驻留内存。

已有长期凭据时可直接启动。命令行参数可能出现在进程列表或终端历史中，长期运行建议使用安装脚本。

```sh
moshiro-agent -backend "$BACKEND" -credential "$CREDENTIAL"
```

持有一次性令牌时，可先兑换凭据。以下命令适用于已安全设置 `BACKEND` 和 `TOKEN` 的 POSIX Shell 环境。请勿直接将兑换结果输出到终端或日志。需要反复启动时，应将凭据存入受限的服务凭据存储。

```sh
MOSHIRO_CREDENTIAL="$(printf '%s\n' "$TOKEN" | moshiro-agent enroll -backend "$BACKEND")" || exit 1
unset TOKEN
export MOSHIRO_CREDENTIAL
exec moshiro-agent -backend "$BACKEND" -credential-env
```

| 参数 | 含义 |
| --- | --- |
| `-backend` | 管理入口地址，生产环境使用 HTTPS |
| `-credential`、`-credential-env`、`-credential-file` | 三选一，直接传入、读取环境变量 `MOSHIRO_CREDENTIAL`、读取只含凭据的文件 |
| `-listen` | 本地只读 API，默认 `127.0.0.1:19401`，仅允许环回地址 |
| `-check` | 只检查服务端连通性 |
| `-update-api` | 覆盖仓库 API 根地址，供查询发行版本使用 |
| `-github-mirror` | 首次同步前的 GitHub 镜像前缀，`off` 表示直连 |
| `-audit-collect=false` | 关闭本机变更审计 |
| `-allow-ops-patch`、`-allow-shell-exec`、`-allow-shell-reboot` | 本机运维权限，默认关闭，服务端不能通过配置同步开启 |
| `-ops-helper-path`、`-ops-helper-socket`、`-ops-allowed-packages` | 本机辅助程序、套接字、允许升级的包名列表（逗号分隔） |
| `-user-task` | 由 Windows 当前用户的登录任务启动 |
| `-service` | 由 Windows 服务控制管理器启动，从受限注册表项读取凭据 |

### 服务安装

脚本在认领前检查托管器并校验对应架构的发行包 SHA-256。自动注册服务后等待控制连接与探测端口就绪。长效凭据用于重启后连接，认领令牌只使用一次。

| 系统 | 程序路径 | 托管方式与凭据 |
| --- | --- | --- |
| Linux 系统级 | `/opt/moshiro` | systemd 系统单元优先使用主机加密凭据，缺少支持时使用 `/etc/moshiro/agent.credential`（0600） |
| Linux 用户级 | `~/.local/bin/moshiro-agent` | systemd 用户单元，`~/.config/moshiro/agent.credential`（0600），注销后继续运行需启用 linger |
| OpenRC / OpenWrt | 分别为 `/opt/moshiro` 和 `/usr/bin/moshiro-agent` | root 安装到 `/etc/init.d/moshiro-agent`，使用 `/etc/moshiro/agent.credential`（0600） |
| macOS 系统级 | `/opt/moshiro` | launchd 系统服务，`/Library/LaunchDaemons/io.moshiro.agent.plist`（0600） |
| macOS 用户级 | `~/Library/Application Support/Moshiro/moshiro-agent` | launchd 用户服务，`~/Library/LaunchAgents/io.moshiro.agent.plist`（0600），随图形会话登录启动 |
| Windows 当前用户 | `%LOCALAPPDATA%\Programs\Moshiro\Agent\moshiro-agent.exe` | 登录计划任务，使用当前用户的 DPAPI 加密凭据并存入 HKCU |
| Windows 所有用户 | `%ProgramFiles%\Moshiro\Agent\moshiro-agent.exe` | 管理员 PowerShell 安装自动启动的 `MoshiroAgent` 服务，凭据保存在仅 SYSTEM 和管理员可读的服务 Parameters 注册表项 |

Linux 和 macOS 系统级安装直接将可执行文件写入 `/opt/moshiro`。若该路径已有旧版目录，请先迁移或用 `MOSHIRO_AGENT_DIR` 指定其他目录。其他目录下的文件名为 `moshiro-agent`。默认安装时，若 `/usr/local/bin` 存在且命令名空闲，会创建 `moshiro-agent` 命令链接。

Windows 安装脚本提示选择范围，直接回车或输入 `1` 安装给当前用户，输入 `2` 为所有用户安装。用户级需要登录会话，注销后停止。全局服务开机运行。无人值守时可预设 `$env:MOSHIRO_INSTALL_SCOPE = 'user'` 或 `'system'`。更换范围前先卸载旧实例，避免端口冲突。

macOS 的 plist 通过环境变量提供凭据，请勿分享文件内容或完整的 launchctl 输出。

### 安装代理

在安装指令面板填写目标机器可访问的 HTTP 代理，例如 `http://127.0.0.1:7890`。仅支持不含凭据的主机名或 IPv4 与端口。下列命令中的地址为示例，实际使用面板生成的短链。

```sh
curl --proxy http://127.0.0.1:7890 --noproxy '' -fsSL https://example.com/Ab3De | MOSHIRO_BACKEND_PROXY=http://127.0.0.1:7890 sh
```

```powershell
& { $MoshiroProxy = 'http://127.0.0.1:7890'; irm -Proxy $MoshiroProxy https://example.com/Xy7Za | iex }
```

安装器下载和认领均使用该代理，并将 `-backend-proxy=http://127.0.0.1:7890` 写入服务启动参数。该参数也适用于 `enroll` 和 `-check`。运行期仅管理连接使用此参数，不修改系统代理、对端探测或自更新下载策略。系统服务须在用户未登录时也能访问代理。

### GitHub 更新镜像

在「更新源与镜像加速」分别设置 Backend 镜像和 Agent 默认镜像。旧版的共用设置会作为两者的初始值。修改 Backend 镜像不会改变节点的下载线路。

在「节点 → 配置 → 更新策略」选择跟随 Agent 默认设置、仅直连 GitHub 或自定义 HTTPS 镜像。新建节点也可设置。安装脚本在获取时读取节点设置。运行中的优先级从高到低为本机 JSON、节点设置、Agent 默认镜像。更改节点设置不会影响其他节点或探测流量。

安装器将镜像前缀或 `off` 写入服务启动参数。Agent 启动时使用 `-github-mirror`，未指定时读取 `MOSHIRO_GITHUB_MIRROR`，再使用内置默认值。连接后通过 WSS 同步节点线路，本机 JSON 覆盖仍然优先。保存后在线节点自动同步，进行中的更新沿用开始时的线路配置。

安装脚本与新版 Agent 优先通过镜像访问 GitHub，失败时直连。版本信息、校验文件和安装包分别尝试。Agent 单次请求连续 45 秒没有数据时切换线路或报告失败，持续收到数据时不再受两分钟总时长限制。自定义仓库 API 独立配置，非 GitHub 地址不会拼接镜像前缀。只使用可信镜像，安装包及其校验文件可能来自同一来源。

### 本机启动覆盖

在实际可执行文件旁创建可选的 `moshiro-agent.json`。Linux 和 macOS 系统级默认路径为 `/opt/moshiro-agent.json`。Windows 当前用户安装时为 `%LOCALAPPDATA%\Programs\Moshiro\Agent\moshiro-agent.json`，全局安装时为 `%ProgramFiles%\Moshiro\Agent\moshiro-agent.json`。安装器不会自动创建该文件。更新时仅替换程序，保留本机设置。

```json
{
  "backend-proxy": "http://127.0.0.1:7890",
  "github-mirror": "https://mirror.example.com/",
  "listen": "127.0.0.1:19401"
}
```

只写需要覆盖的字段，示例地址请换成目标机器可用的地址。启动时读取一次，修改后重启服务。文件优先于服务参数和对应的后台设置。删除字段再重启可恢复原有策略。

| 字段 | 用途 |
| --- | --- |
| `backend-proxy` | 管理连接 HTTP 代理，填 `off` 取消启动参数中的代理。不影响安装器和探测。 |
| `github-mirror` | 固定本机 GitHub HTTPS 镜像前缀，填 `off` 仅直连。省略时跟随后台。 |
| `update-api` | 自定义 HTTPS 仓库 API 根地址，Agent 自动追加版本查询路径。通常省略。 |
| `listen` | 本地 API 的环回 IP 与端口，状态和健康检查命令会自动读取。 |

使用 Agent 的 `-check-overrides` 选项离线检查文件。文件必须是 UTF-8 普通文件，最大 16 KiB，不能是软链接。只支持表中字段，不能设置服务端地址、凭据或执行权限。校验失败时服务忽略整份文件并记录警告。

系统级安装仍需管理员维护文件，无需改服务定义。Linux 和 macOS 使用服务账户或 root 所有的文件，建议权限 0600，不允许组或其他用户写入。Windows 用户级安装允许当前用户写入，系统服务的文件所有者和写入权限应限于 SYSTEM 和 Administrators。只使用可信更新源。

### 进程权限

管理端在节点配置的「进程」页分别开启实时查看、启动参数摘要和历史采集。三项默认关闭。实时查看也授权具有遥测读取权限的 MCP。管理员页面每 3 秒请求一次，多个查看者共享 2 秒内的采样，离开页面停止。每次最多传输约 480 KiB，超限时优先显示 CPU 和内存占用高的进程。首次采样后才能计算速率，系统权限不足时部分指标可能为零。

历史采集独立开启，按遥测上报周期检查采样间隔，异常事件也可附带 Top-K。历史记录不返回启动参数。关闭历史采集会停止写入并隐藏已有历史，原记录仍按保留策略清理。

### 迁移和检查

先升级 Backend，再用新安装脚本重新认领，或将已有节点凭据转入新的启动参数。旧版 `-config`、`-enroll-token`、本地配置写入及热重载接口已移除。脚本不会读取或删除旧 `agent.json`，确认新服务可用后应安全清理旧凭据。变更本机权限后重启服务，服务端任务变化自动生效。

使用 `moshiro-agent health`、`moshiro-agent status`、`moshiro-agent config` 检查连接、节点身份和生效配置。卸载时在原安装账户下运行对应路径的 `moshiro-agent uninstall`。

## 2. 节点状态机（后端单一真源）

后端统一下发 `code` / `label` / `tone`，前端仅消费：

| 状态 `code` | 标签 `label` | 语义 `tone` | 说明 |
| --- | --- | --- | --- |
| `pending` | 待接入 | `warning` | 已预登记，等待一键安装兑换凭据 |
| `online` | 在线 | `success` | WSS 已连接且心跳正常（未超过离线阈值） |
| `degraded` | 异常 | `warning` | 连接在线，但探测端口未就绪或连续异常 |
| `offline` | 离线 | `danger` | 已认领节点断连或心跳超时（超过 45 秒与两倍遥测上报周期中的较大值） |
| `updating` | 更新中 | `info` | 正在下载校验或应用自更新 |
| `disabled` | 已禁用 | `neutral` | 管理员禁用，立即断开 WSS 并拒绝重连 |

工作态（`work_state`）：`idle`（空闲）/ `probing`（测量中）/ `updating`（更新中）/ `paused`（已暂停）。

## 3. REST 与控制面 API 契约

### Agent 侧接口（`/api/v1/agent/`）

| 方法 | 路径 | 鉴权 | 说明 |
| --- | --- | --- | --- |
| `GET` | `/{code}` | 五位短码 | 同域跳转至安装脚本，自动匹配平台 |
| `GET` | `/api/v1/agent/install/{token}` | 短令牌 | 返回 `sh` 一键安装与注册脚本 |
| `GET` | `/api/v1/agent/install/{token}.ps1` | 短令牌 | 返回 PowerShell 安装与注册脚本 |
| `POST` | `/api/v1/agent/install/{token}/status` | 安装上报令牌 | 上报安装阶段、进度与错误信息（仅管理端口暴露） |
| `POST` | `/api/v1/agent/enroll` | 一次性令牌 | 兑换独立节点凭据 `msa_...` 与初始配置 |
| `GET` | `/api/v1/agent/connect` | `Bearer msa_...` | 升级为 WSS 长连接 |

### 管理端接口（`/api/v1/admin/agents`）

| 方法 | 路径 | 权限/策略 | 说明 |
| --- | --- | --- | --- |
| `GET` | `/api/v1/admin/agents` | `admin` | 节点列表（状态、版本、工作态、最近心跳、配置） |
| `POST` | `/api/v1/admin/agents` | `admin` + `StepUp` + `Sensitive` | 预登记节点并返回一次性安装指令 |
| `PATCH` | `/api/v1/admin/agents/{id}` | `admin` + `StepUp` + `Sensitive` | 修改节点设置（名称、区域、探测地址/端口、带宽/并发上限、协议、暂停/禁用） |
| `POST` | `/api/v1/admin/agents/{id}/token` | `admin` + `StepUp` + `Sensitive` | 重新签发安装认领令牌（未接入或轮换凭据） |
| `POST` | `/api/v1/admin/agents/{id}/update` | `admin` + `StepUp` + `Sensitive` | 触发指定在线节点检查并应用更新 |
| `POST` | `/api/v1/admin/agents/update-all` | `admin` + `StepUp` + `Sensitive` | 批量向所有在线节点下发更新检查指令 |
| `POST` | `/api/v1/admin/agents/{id}/uninstall` | `admin` + `StepUp` + `Sensitive` | 触发远程无残留卸载并吊销凭据（返回 `HTTP 410`） |
| `DELETE` | `/api/v1/admin/agents/{id}` | `admin` + `StepUp` + `Sensitive` | 移除节点并立即吊销凭据、断开连接 |
| `GET` / `POST` / `PATCH` / `DELETE` | `/api/v1/admin/agent-tasks[/{id}]` | `admin`（写操作需 `StepUp` + `Sensitive`） | 节点互测任务 CRUD（另有 `/{id}/run` 立即触发） |
| `GET` / `POST` / `PATCH` / `DELETE` | `/api/v1/admin/agent-diag-tasks[/{id}]` | `admin`（写操作需 `StepUp` + `Sensitive`） | 周期诊断任务 CRUD（另有 `/{id}/run`） |
| `POST` | `/api/v1/admin/agent-diag/run`、`/stream` | `admin` | 单次即时诊断与实时 SSE 流式回传 |

## 4. WSS 长连接消息协议（`v: 1`）

完整帧格式与字段规范见 [Backend Agent 接口规范](backend-agent-api.md)。

| 方向 | `type` | 用途 |
| --- | --- | --- |
| Agent → Backend | `agent.hello` | 连接握手，上报版本、Commit、OS/arch、运行方式、支持协议与探测就绪状态 |
| Agent → Backend | `agent.heartbeat` | 周期心跳，附带工作态、探测端口状态与主机遥测（含 CPU 频率） |
| Agent → Backend | `agent.uninstalled` | 卸载前确认回执 |
| Backend → Agent | `config.sync` / `config.ack` | 下发与回执节点配置（节点编号与名称、探测端口、采样策略、更新策略与暂停开关） |
| Backend → Agent | `update.trigger` / `update.status` | 下发更新检查指令并上报更新状态机进度 |
| Backend → Agent | `agent.uninstall` | 下发远程无残留卸载指令 |
| Backend → Agent | `probe.trigger` | 通知发送端发起双栈 TCP / TLS / QUIC 探测 |
| Agent → Backend | `probe.report` / `probe.ack` | 上报分方向分栈探测结果（幂等去重）并确认落库 |
| Agent → Backend | `probe.light_batch` | 批量上报轻量探测样本 |
| Agent → Backend | `proc.report` / `proc.snapshot.result` | 按授权上报历史 Top-K 或临时实时进程列表 |
| Backend → Agent | `proc.snapshot` | 请求立即采集进程快照 |
| Backend → Agent | `diag.run` | 触发即时或周期诊断（`http` / `dns` / `dot` / `doh` / `pmtu` / `ping` / `trace`） |
| Agent → Backend | `diag.event` / `diag.result` | 实时流式诊断事件与最终结构化结果 |

连接规则：
- 每个节点仅保留一个有效 WSS 连接，新连接建立时踢掉旧连接。
- 断线后指数退避 + 随机抖动重连（`1s → 2s → 4s → ... → 30s`）。
- 禁用或删除节点会断开连接。收到卸载指令或 HTTP 410 时执行卸载。HTTP 401 只记录鉴权失败并退避重连。

## 5. TCP 与 QUIC 窗口测量口径

数据面使用独立探测端口（与控制面 WSS 分离），每次探测必须携带任务级短期令牌并校验对端地址、最大时长与最大字节数：

- **TCP 测量**
  - 双向建连耗时（`connect_ms`）、建连成功/失败原因。
  - 吞吐统计（发送端/接收端有效字节数，以接收侧为准）。
  - 往返时延（`rtt_ms` / `min_rtt_ms`）与重传/窗口指标（支持平台通过系统套接字统计采集，其余平台保留建连与吞吐口径）。
- **QUIC 测量**
  - 握手耗时（`handshake_ms`）、建连成功/失败原因。
  - RTT 分布（`rtt_ms` / `min_rtt_ms` / `rtt_var_ms`）。
  - 拥塞窗口采样（`cwnd_bytes`、`max_cwnd_bytes`、`in_flight_bytes`）。
  - 发包/确认/丢包计数与方向丢包率（`loss_rate`）。

## 6. 安全边界

- **凭据隔离**：节点认领令牌一次性、15 分钟过期；节点长效凭据 `msa_...` 仅存 SHA-256 哈希，使用恒定时间比对。
- **控制面与数据面分离**：WSS 控制面仅传信令与汇总；探测流量仅在授权窗口内开放并强制字节/时长/并发上限。
- **更新安全**：复用现有 `internal/update` 校验与回滚机制，校验 SHA-256 后替换，启动异常自动回滚，支持全局暂停开关。
- **审计联动**：节点创建、签发令牌、禁用、删除、配置变更与凭据吊销均写入业务审计并可联动 Webhook 通知。

## 7. 当前模块结构

- `agent/cmd/agent/`：CLI 入口（连通性检测、认领注册、守护进程、`uninstall`）。
- `agent/internal/enroll/`：一次性令牌兑换和节点凭据验证。
- `agent/internal/control/`：WSS 控制面连接、退避重连、配置热重载与任务分发。
- `agent/internal/probe/`：TCP / TLS / QUIC 数据面探测与自适应采样。
- `agent/internal/diag/`：ICMP / Ping / Trace / DNS / DoT / DoH / HTTP / PMTU 即时诊断。
- `agent/internal/telemetry/`：跨平台主机遥测、CPU 频率与 Top-K 进程快照采集。
- `agent/internal/localapi/`：回环轻量只读 REST API（见 [agent-local-api.md](agent-local-api.md)）。
- `agent/internal/selfupdate/`、`agent/internal/uninstall/`：镜像优先自更新、重启保护与无残留卸载。
