# Backend Agent 接口规范（v1）

本文档定义 **Moshiro Backend 暴露给 Agent 的 REST 与 WSS 协议规范**。任何独立实现的 Agent（Go / Rust / C / Python 等）只需遵循本规范，即可接入 Backend 并参与管理与双向测量。

> Agent 自身的本地调试与健康检查接口规范见 [agent-local-api.md](agent-local-api.md)。

- **协议版本**：`v1`（WSS 消息体 `"v": 1`）
- **编码格式**：UTF-8 JSON
- **时间格式**：RFC 3339 UTC（如 `2026-12-24T08:30:00Z`）

---

## 1. 一键安装与进度上报

| 方法 | 路径 | 响应类型 |
| --- | --- | --- |
| `GET` | `/{code}` | 同域 302 跳转，客户端需跟随重定向 |
| `GET` | `/api/v1/agent/install/{code}` | 由短码确定 Shell 或 PowerShell 脚本类型 |
| `GET` | `/api/v1/agent/install/{token}` | `text/x-shellscript`（POSIX `sh`） |
| `GET` | `/api/v1/agent/install/{token}.ps1` | `text/plain`（PowerShell） |
| `POST` | `/api/v1/agent/install/{token}/status` | JSON（上报安装阶段、进度与错误，仅管理端口暴露） |

短码由大小写字母和数字混合组成，共五位。两个平台链接共用一次认领机会，15 分钟有效。脚本接口对无效、已认领或过期的链接返回 `404`，短码请求超限返回 `429`。代理需将五位短码根路径转发给后端，避免缓存脚本或记录完整安装路径。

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

## 3. WSS 控制面长连接

### `GET /api/v1/agent/connect`

- **鉴权**：`Authorization: Bearer msa_<hex>`
- **传输压缩**：支持 RFC 7692 `permessage-deflate`（`CompressionNoContextTakeover`）对心跳、遥测、探测报告与 Trace 结果透明无损压缩。
- **连接规则**：
  - 每个节点同时仅保留一条活跃连接，新连接上线会关闭旧连接。
  - 断连后指数退避 + 随机抖动重连：`1s → 2s → 4s → ... → 30s`。
  - 心跳随遥测批次发送。新节点默认每秒采样，每 10 秒上报一次，轻量探测默认每 3 秒上报一次。离线阈值取 45 秒和两倍遥测上报周期中的较大值。
  - 节点上线及地址变更在 75 毫秒窗口内合并，配置同步覆盖当前节点及直接依赖它的发送端。同一连接跳过内容相同的配置，重连后重新下发。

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
| Agent → Backend | `agent.hello` | 上报 `version`、`commit`、`build_time`、`go_version`、`runtime_mode`、`os`、`arch`、`protocols`、`probe_port`、`tcp_ready`、`quic_ready`、`quic_alpn`、`public_ipv4`、`public_ipv6`、`config_applied_version` |
| Agent → Backend | `agent.heartbeat` | 上报 `work_state`（`idle`/`probing`/`updating`/`paused`）、`probe_ready`、`tcp_ready`、`quic_ready`、`quic_alpn`、`quic_error`、`config_applied_version`、`last_error` 与主机遥测。每次连接先在 `agent.hello` 发送完整快照。`same_host` 表示复用本连接上次快照中的系统、硬件容量、开机时间、进程 ID、地址和虚拟化信息，有变化时整组重发。`shared_bench` 表示批内调度 P99、内存与磁盘延迟均与快照相同。动态指标保留每个新采样，包括零值。 |
| Agent → Backend | `agent.uninstalled` | 远程卸载前确认回执 |
| Backend → Agent | `config.sync` | 下发节点身份与带版本号的配置（`node_id`、`name`、`config_version`、`probe_port`、`protocols`、`heartbeat_sec`、`max_bandwidth_mb`、`max_concurrency`、`auto_update`、`update_check_interval_min`、`update_channel`、`update_pinned_version`、`update_download_base`、`github_mirror`、`update_paused`、`paused` 及遥测/进程采样配置） |
| Agent → Backend | `config.ack` | 回执已生效的 `config_version`、热重载后的 `tcp_ready`/`quic_ready`/`quic_alpn` 及可能错误 |
| Backend → Agent | `update.trigger` | 触发单节点或批量更新检查（可选 `force` 与 `target_version`） |
| Agent → Backend | `update.status` | 上报更新状态机（`state`、`progress`、`target_version`、`message`） |
| Backend → Agent | `agent.uninstall` | 指示 Agent 执行无残留卸载并退出 |
| Backend → Agent | `probe.trigger` | 指示发送端发起双栈探测（`attempt_id`、`target_host`/`target_host_v4`/`target_host_v6`、`target_port`、`protocols`、`ip_family`、`max_bandwidth_mb`、`task_token`） |
| Agent → Backend | `probe.report` | 上报分方向分栈探测结果（含状态机、RTT 分位数、自适应早停与传输统计，按 `attempt_id + protocol + ip_family + direction` 幂等去重） |
| Backend → Agent | `probe.ack` | 确认结果已落库（`attempt_id`） |
| Agent → Backend | `probe.light_batch` | 批量上报轻量探测样本 |
| Backend → Agent | `proc.snapshot` | 请求立即采集 Top-K 进程快照 |
| Agent → Backend | `proc.report` / `proc.snapshot.result` | 按授权上报历史 Top-K 或临时实时进程列表 |
| Backend → Agent | `diag.run` | 触发单节点或对端诊断（`http`/`dns`/`dot`/`doh`/`pmtu`/`ping`/`trace`，支持 ICMP/UDP/TCP） |
| Agent → Backend | `diag.event` | 诊断执行期间逐跳/逐包实时流式事件 |
| Agent → Backend | `diag.result` | 回传结构化诊断结果（含逐跳 IP/rDNS/ASN/线路标签/ECMP/RTT） |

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
- **协议 `protocol`**：`tcp` / `tls` / `quic` / `tcp_quic` / `tcp_tls` / `tls_quic` / `all`
- **地址族 `ip_family`**：`auto` / `ipv4` / `ipv6` / `dual`


### GitHub 更新镜像

系统更新设置中的 `github_mirror` 用于 Backend，`agent_github_mirror` 是 Agent 默认值。创建和编辑节点时，`github_mirror` 为空字符串表示跟随 Agent 默认值，`off` 表示直连，HTTPS 前缀表示自定义镜像。编辑时省略该字段保留原值。安装器与 `config.sync` 使用解析后的前缀或直连设置。版本查询 API 由 `update_download_base` 独立控制。
