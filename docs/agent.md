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
| `online` | 在线 | `success` | WSS 已连接且心跳正常（`< 45s`） |
| `degraded` | 异常 | `warning` | 连接在线，但探测端口未就绪或连续异常 |
| `offline` | 离线 | `danger` | 已认领节点断连或心跳超时（`>= 45s`） |
| `updating` | 更新中 | `info` | 正在下载校验或应用自更新 |
| `disabled` | 已禁用 | `neutral` | 管理员禁用，立即断开 WSS 并拒绝重连 |

工作态（`work_state`）：`idle`（空闲）/ `probing`（测量中）/ `updating`（更新中）/ `paused`（已暂停）。

## 3. REST 与控制面 API 契约

### Agent 侧接口（`/api/v1/agent/`）

| 方法 | 路径 | 鉴权 | 说明 |
| --- | --- | --- | --- |
| `GET` | `/api/v1/agent/install/{token}` | 短令牌 | 返回 `sh` 一键安装与注册脚本 |
| `GET` | `/api/v1/agent/install/{token}.ps1` | 短令牌 | 返回 PowerShell 安装与注册脚本 |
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
| `DELETE` | `/api/v1/admin/agents/{id}` | `admin` + `StepUp` + `Sensitive` | 移除节点并立即吊销凭据、断开连接 |
| `GET` | `/api/v1/admin/agent-tasks` | `admin` | 节点互测任务列表（源/目标节点、协议、周期、状态） |
| `POST` | `/api/v1/admin/agent-tasks` | `admin` + `StepUp` + `Sensitive` | 创建节点互测任务（支持 `Agent A ↔ Agent B` 双向测量） |
| `PATCH` | `/api/v1/admin/agent-tasks/{id}` | `admin` + `StepUp` + `Sensitive` | 修改或启停节点互测任务 |
| `DELETE` | `/api/v1/admin/agent-tasks/{id}` | `admin` + `StepUp` + `Sensitive` | 删除节点互测任务 |

## 4. WSS 长连接消息协议（`v: 1`）

所有帧采用版本化 JSON：

```json
{
  "v": 1,
  "type": "agent.heartbeat",
  "id": "msg_01...",
  "ts": "2026-12-24T08:30:00Z",
  "payload": {}
}
```

| 方向 | `type` | 用途 |
| --- | --- | --- |
| Agent → Backend | `agent.hello` | 连接握手，上报版本、Commit、OS/arch、运行方式、支持协议（`tcp`/`quic`） |
| Agent → Backend | `agent.heartbeat` | 15s 心跳，附带工作态、探测端口就绪状态、CPU/内存/运行时长摘要 |
| Backend → Agent | `config.sync` | 下发节点配置（心跳周期、探测端口、速率/并发上限、暂停开关、更新建议） |
| Backend → Agent | `update.advisory` | 推送目标版本建议（受全局「暂停 Agent 更新」开关控制） |
| Agent → Backend | `update.status` | 上报更新状态机进度（下载/校验/安装/回滚/失败） |
| Backend → Agent | `probe.prepare` | 通知接收端准备独立探测会话（含任务令牌、允许对端 IP、超时与流量上限） |
| Agent → Backend | `probe.ready` | 接收端确认就绪 |
| Backend → Agent | `probe.start` | 通知发送端开始 TCP/QUIC 探测 |
| Agent → Backend | `probe.report` | 上报分方向探测结果（按 `attempt_id` 幂等去重） |
| Backend → Agent | `probe.ack` | 确认结果已落库 |

连接规则：
- 每个节点仅保留一个有效 WSS 连接，新连接建立时踢掉旧连接。
- 断线后指数退避 + 随机抖动重连（`1s → 2s → 4s → ... → 30s`）。
- 禁用或删除节点时立即关闭活跃连接并拒绝后续握手。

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

## 7. 分期实施计划

1. **阶段 1（本轮）**：后端 `backend/internal/agent/` 节点注册、状态机、凭据哈希校验、一次性短令牌安装脚本与 `/api/v1/admin/agents` CRUD + 审计与单测。
2. **阶段 2**：WSS 长连接中心（`github.com/coder/websocket`）、心跳/重连/工作态上报、`config.sync` 配置下发与 `update.advisory` 推送 + 管理端 `/agents` 页面（含一键安装引导弹窗）。
3. **阶段 3**：TCP 与 QUIC 数据面探测引擎、任务编排（`probe.prepare/ready/start/report/ack`）、结果持久化与展示端链路视图。
