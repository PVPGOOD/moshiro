# Backend Agent 接口规范（v1）

本文档定义 **Moshiro Backend 暴露给 Agent 的 REST 与 WSS 协议规范**。任何独立实现的 Agent（Go / Rust / C / Python 等）只需遵循本规范，即可接入 Backend 并参与管理与双向测量。

> Agent 自身的本地调试与健康检查接口规范见 [agent-local-api.md](agent-local-api.md)。

- **协议版本**：`v1`（WSS 消息体 `"v": 1`）
- **编码格式**：UTF-8 JSON
- **时间格式**：RFC 3339 UTC（如 `2026-12-24T08:30:00Z`）

---

## 1. 一键安装脚本

| 方法 | 路径 | 响应类型 |
| --- | --- | --- |
| `GET` | `/api/v1/agent/install/{token}` | `text/x-shellscript`（POSIX `sh`） |
| `GET` | `/api/v1/agent/install/{token}.ps1` | `text/plain`（PowerShell） |

令牌无效、已使用或过期时返回 `404`。

---

## 2. 节点认领（Enrollment）

### `POST /api/v1/agent/enroll`

使用管理端签发的短期一次性令牌（前缀 `mst_`，默认 15 分钟有效，兑换即失效）换取独立长效节点凭据（前缀 `msa_`）。

**请求头**
- `Content-Type: application/json`

**请求体**
```json
{
  "token": "mst_0123456789abcdef01234567",
  "os": "linux",
  "arch": "amd64",
  "version": "v0.3.0",
  "commit": "b4b3f3a"
}
```

**响应 `200 OK`**
```json
{
  "node_id": 1,
  "name": "hk-edge-1",
  "credential": "msa_...",
  "probe_port": 19400,
  "protocols": ["tcp", "quic"],
  "heartbeat_sec": 15,
  "max_bandwidth_mb": 100,
  "max_concurrency": 2,
  "paused": false
}
```

**错误码**
| HTTP 状态 | 含义 |
| --- | --- |
| `401` | 认领令牌无效、已使用或已过期 |
| `403` | 节点已被管理员禁用 |
| `429` | 触发限流，需退避重试 |

> 安全要求：`credential` 必须以 `0600`（或系统等价仅属主可读权限）持久化，禁止写入日志。

---

## 3. WSS 控制面长连接（下一阶段接线）

### `GET /api/v1/agent/connect`

- **鉴权**：`Authorization: Bearer msa_<hex>`
- **连接规则**：
  - 每个节点同时仅保留一条活跃连接，新连接上线会关闭旧连接。
  - 断连后指数退避 + 随机抖动重连：`1s → 2s → 4s → ... → 30s`。
  - 心跳超时阈值：`45s`（推荐按 `heartbeat_sec` 发送，默认 `15s`）。

### 通用消息信封

```json
{
  "v": 1,
  "type": "<message_type>",
  "id": "<unique_msg_id>",
  "ts": "2026-12-24T08:30:00Z",
  "payload": {}
}
```

### 消息类型表

| 方向 | `type` | 说明 |
| --- | --- | --- |
| Agent → Backend | `agent.hello` | 上报 `version`、`commit`、`build_time`、`go_version`、`runtime_mode`、`os`、`arch`、`protocols`、`probe_port` |
| Agent → Backend | `agent.heartbeat` | 上报 `work_state`（`idle`/`probing`/`updating`/`paused`）、`probe_ready`、`last_error` 与资源摘要 |
| Backend → Agent | `config.sync` | 下发最新节点配置（`probe_port`、`protocols`、`heartbeat_sec`、`max_bandwidth_mb`、`max_concurrency`、`paused`） |
| Backend → Agent | `update.advisory` | 推送目标版本建议（`target_version`、`checksum_url`、`notes`） |
| Agent → Backend | `update.status` | 上报更新状态机（`state`、`progress`、`error`） |
| Backend → Agent | `probe.prepare` | 指示接收端准备探测会话（`attempt_id`、`task_token`、`protocol`、`peer_ip`、`duration_sec`、`max_bytes_mb`） |
| Agent → Backend | `probe.ready` | 接收端确认探测会话就绪（`attempt_id`） |
| Backend → Agent | `probe.start` | 指示发送端发起探测（`attempt_id`、`target_host`、`target_port`、`protocol`、`task_token`） |
| Agent → Backend | `probe.report` | 上报分方向探测结果（按 `attempt_id + direction` 幂等去重） |
| Backend → Agent | `probe.ack` | 确认结果已落库（`attempt_id`） |

### `probe.report` 载荷规范（TCP / QUIC 窗口）

```json
{
  "attempt_id": "att_01...",
  "task_id": 12,
  "protocol": "quic",
  "direction": "a_to_b",
  "success": true,
  "error": "",
  "connect_ms": 18.4,
  "rtt_ms": 34.2,
  "min_rtt_ms": 31.0,
  "rtt_var_ms": 2.1,
  "throughput_mbps": 82.5,
  "bytes_sent": 10485760,
  "bytes_received": 10485760,
  "cwnd_bytes": 262144,
  "max_cwnd_bytes": 524288,
  "in_flight_bytes": 131072,
  "loss_rate": 0.002,
  "retransmits": 3
}
```

- **TCP** 必填：`connect_ms`、`throughput_mbps`、`bytes_sent`、`bytes_received`；平台支持时补充 `rtt_ms`、`min_rtt_ms`、`cwnd_bytes`、`retransmits`。
- **QUIC** 必填：`connect_ms`（握手耗时）、`rtt_ms`、`min_rtt_ms`、`rtt_var_ms`、`cwnd_bytes`、`max_cwnd_bytes`、`loss_rate`、`bytes_sent`、`bytes_received`。
- 吞吐统计以接收端有效字节数为准。

---

## 4. 枚举契约

- **状态 `state`**：`pending` / `online` / `degraded` / `offline` / `updating` / `disabled`
- **工作态 `work_state`**：`idle` / `probing` / `updating` / `paused`
- **协议 `protocol`**：`tcp` / `quic` / `both`
