# Agent 本地 REST API 规范（v1）

本文档定义 **Agent 自身暴露的轻量本地 HTTP 接口**，默认仅监听回环地址（如 `127.0.0.1:19401`），供系统托管器健康检查（`systemd` / `procd` / Windows SCM）、本地诊断及第三方 Agent 对齐使用。

> Backend 暴露给 Agent 的控制面与认领接口规范见 [backend-agent-api.md](backend-agent-api.md)。

- **默认绑定**：`127.0.0.1:19401`（默认禁止对公网暴露）
- **编码格式**：UTF-8 JSON
- **原则**：Agent 保持极简轻量，不承载 Web 前端、数据库或复杂状态；持久状态仅包含本地节点凭据与配置快照文件。

---

## 1. 存活与健康检查

### `GET /healthz`

供托管器或探活脚本调用。

**响应 `200 OK`**
```json
{
  "status": "ok",
  "version": "v0.7.13",
  "connected": true,
  "probe_ready": true,
  "work_state": "idle"
}
```

当控制面未连接或探测端口未就绪时，可返回 `503 Service Unavailable`：
```json
{
  "status": "degraded",
  "version": "v0.7.13",
  "connected": false,
  "probe_ready": false,
  "work_state": "idle"
}
```

---

## 2. 运行状态摘要

### `GET /status`

返回当前节点连接态、探测监听状态与资源摘要（**不包含明文凭据 `credential`**）。

**响应 `200 OK`**
```json
{
  "node_id": 1,
  "name": "hk-edge-1",
  "version": "v0.7.13",
  "commit": "a9b35ab",
  "os": "linux",
  "arch": "amd64",
  "connected": true,
  "work_state": "idle",
  "probe_port": 19400,
  "probe_ready": true,
  "tcp_ready": true,
  "quic_ready": true,
  "quic_alpn": "moshiro-quic",
  "public_ipv4": "203.0.113.10",
  "config_version": 3,
  "protocols": ["tcp", "quic"],
  "update_state": "idle",
  "uptime_sec": 3620,
  "last_heartbeat_at": "2026-12-26T08:30:00Z",
  "last_error": ""
}
```

---

## 3. 当前生效配置（只读）

### `GET /config`

展示从 Backend 同步并本地缓存的当前生效配置（**严禁返回 `credential` 或认领令牌**）。

**响应 `200 OK`**
```json
{
  "backend_url": "https://ops.example.com",
  "config_version": 3,
  "probe_port": 19400,
  "protocols": ["tcp", "quic"],
  "heartbeat_sec": 15,
  "telemetry_sample_sec": 5,
  "telemetry_report_sec": 60,
  "light_report_sec": 60,
  "max_bandwidth_mb": 100,
  "max_concurrency": 2,
  "auto_update": true,
  "update_check_interval_min": 60,
  "update_channel": "stable",
  "paused": false
}
```

---

## 4. 安全约束

- 本地 API 默认仅监听 `127.0.0.1`；若显式配置非回环地址，必须要求独立 `Authorization: Bearer <local_token>`。
- 任意响应均不得输出节点长效凭据 `msa_...`、认领令牌 `mst_...` 或探测任务令牌。
- 升级与配置修改统一由 Backend 控制面 WSS 下发驱动，本地 API 首期保持只读轻量。
