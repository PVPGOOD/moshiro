# Agent 设计与接口契约

本文档定义 Moshiro Agent 的初始化部署、控制面协议、状态机、安全边界、数据上报、更新策略与 TCP/QUIC 窗口测量契约。`agent/` 作为独立 Go 模块（`agent/go.mod`）构建和维护，保持零重型依赖、轻量化交付。

协议细节拆分为两份独立规范：
- Backend 对 Agent 暴露的 REST + WSS 规范：[backend-agent-api.md](backend-agent-api.md)
- Agent 自身的本地轻量 REST 规范：[agent-local-api.md](agent-local-api.md)

## 1. 一键部署与节点认领

管理员在管理端填写节点信息（名称、区域/标签、探测地址与端口、允许协议）后，后端签发**短期一次性认领令牌**（默认 15 分钟有效，兑换即失效），并生成短指令：

- Linux / OpenWrt / macOS：
  ```sh
  curl -fsSL https://<origin>/api/v1/agent/install/<short_token> | sh
  ```
- Windows（PowerShell）：
  ```powershell
  irm https://<origin>/api/v1/agent/install/<short_token>.ps1 | iex
  ```

安装脚本执行流程：
1. 自动探测 `OS / arch`（Linux `amd64`/`arm64`、Windows `amd64`/`arm64`、OpenWrt 等）。
2. 从 GitHub Release 或后端代理下载对应 `moshiro-agent` 产物并校验 SHA-256。
3. 调用 `POST /api/v1/agent/enroll` 使用一次性令牌兑换独立长效节点凭据（`msa_<hex>`，后端仅存 SHA-256 哈希）。
4. 写入本地配置文件（权限 `0600`），通过系统托管器（`systemd` / `launchd` / `procd` / Windows SCM）启动并开启自启。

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
| Backend → Agent | `config.sync` / `config.ack` | 下发与回执节点配置（探测端口、采样策略、更新策略与暂停开关） |
| Backend → Agent | `update.trigger` / `update.status` | 下发更新检查指令并上报更新状态机进度 |
| Backend → Agent | `agent.uninstall` | 下发远程无残留卸载指令 |
| Backend → Agent | `probe.trigger` | 通知发送端发起双栈 TCP / TLS / QUIC 探测 |
| Agent → Backend | `probe.report` / `probe.ack` | 上报分方向分栈探测结果（幂等去重）并确认落库 |
| Agent → Backend | `probe.light_batch` | 批量上报轻量探测样本 |
| Agent → Backend | `proc.report` / `proc.snapshot.result` | 上报周期/按需 Top-K 进程快照 |
| Backend → Agent | `proc.snapshot` | 请求立即采集进程快照 |
| Backend → Agent | `diag.run` | 触发即时或周期诊断（`http` / `dns` / `dot` / `doh` / `pmtu` / `ping` / `trace`） |
| Agent → Backend | `diag.event` / `diag.result` | 实时流式诊断事件与最终结构化结果 |

连接规则：
- 每个节点仅保留一个有效 WSS 连接，新连接建立时踢掉旧连接。
- 断线后指数退避 + 随机抖动重连（`1s → 2s → 4s → ... → 30s`）。
- 禁用或删除节点时立即关闭活跃连接并拒绝后续握手；卸载或收到 `410` / 连续两次 `401` 时自动执行无残留自清理退出（也支持 `moshiro-agent uninstall`）。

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
- `agent/internal/enroll/`：一次性认领令牌兑换与 `0600` 配置持久化。
- `agent/internal/control/`：WSS 控制面连接、退避重连、配置热重载与任务分发。
- `agent/internal/probe/`：TCP / TLS / QUIC 数据面探测与自适应采样。
- `agent/internal/diag/`：ICMP / Ping / Trace / DNS / DoT / DoH / HTTP / PMTU 即时诊断。
- `agent/internal/telemetry/`：跨平台主机遥测、CPU 频率与 Top-K 进程快照采集。
- `agent/internal/localapi/`：回环轻量只读 REST API（见 [agent-local-api.md](agent-local-api.md)）。
- `agent/internal/selfupdate/`、`agent/internal/uninstall/`：镜像优先自更新、重启保护与无残留卸载。
