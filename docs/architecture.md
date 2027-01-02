# Moshiro 项目设计

Moshiro 测量 VPS 节点之间的 TCP、TLS 与 QUIC 网络质量，同时采集节点遥测、进程快照并支持即时诊断。展示端、管理端与 Agent 各有入口，汇入单个 Go Backend；架构呈倒金字塔，特性放在上层，鉴权、限流、协议校验、存储与自更新收束在底层。

```mermaid
flowchart TB
    Display[展示端 web/display] -->|展示与登录 API| GuestPort[访客端口 -listen]
    Admin[管理端 web/admin] -->|管理 / 登录 API| AdminPort[管理端口 -admin-listen]
    MCP[MCP 客户端] -->|Bearer API Key| AdminPort
    Agents[VPS Agents] -->|WSS 长连接 / 认领| AdminPort
    GuestPort --> Backend[Go Backend · 成员 / 节点 / 测量 / 富化 / 存储]
    AdminPort --> Backend
    Backend --> Controls[基础层 · 会话与权限 / 限流 / 校验 / SQLite 三库 / 自更新]
```

| 目录 | 技术 | 职责 |
| --- | --- | --- |
| `agent/` | Go（独立模块） | WSS 控制客户端、TCP/TLS/QUIC 数据面探测、即时诊断、跨平台遥测与 Top-K 进程采集、本地环回 API、自更新与卸载 |
| `backend/` | Go（根模块） | 成员、节点与任务调度、WSS Hub、三库 SQLite 存储、IP/ASN 多源富化、流量统计、MCP 服务与自更新保护 |
| `internal/` | Go（共享） | 构建信息（`buildinfo`）与更新状态契约（`update`） |
| `web/display/` | React 19、TS、Vite 8、D3 | 独立展示应用，呈现节点状态、历史图表、测量任务与诊断详情 |
| `web/admin/` | React 19、TS、Vite 8 | 独立管理应用，管理成员、审计、节点、任务、诊断、存储、流量、API Key / MCP 与版本更新 |
| `web/shared/` | CSS / TS | 两端共享的基础主题变量与动效工具（独立构建边界） |

## 控制面与数据面

- **控制面**：Agent 主动建立到 Backend 的 WSS 长连接（`/api/v1/agent/connect`，支持逐条独立压缩的 `permessage-deflate`），处理握手、心跳、遥测/进程上报、配置下发与回执、更新指令、任务触发、结果回传和实时诊断事件。
- **数据面**：节点使用独立探测端口直连执行 TCP / TLS / QUIC 探测（支持 IPv4 / IPv6 / 双栈）。每次探测携带任务级短期令牌并受时长、速率和并发上限约束；结果按 `attempt_id + protocol + ip_family + direction` 幂等去重并落库。
- **即时诊断**：支持 `http`、`dns`、`dot`、`doh`、`pmtu`、`ping`、`trace`，经 WSS 实时上报逐跳/逐包事件，由管理端 SSE 流式展示；Backend 集中对 `trace` 跳点与目标 IP 进行多源 ASN/归属地富化。
- **状态文案单一真源**：系统状态、节点状态、更新状态、角色与审计动作的中文展示文案由后端统一下发（`*_label` / `tone`），前端仅消费展示并保留英文 code 用于逻辑与样式。

## 数据存储

Backend 按职责拆分三个 SQLite 数据库（均使用纯 Go `modernc.org/sqlite`）：

| 数据库 | 默认路径 | 内容 |
| --- | --- | --- |
| 主库 | `data/moshiro.db` | 系统状态、成员、会话、审计、节点、任务、认领/安装状态、API Key 与通知配置 |
| 流量库 | `data/traffic.db` | 请求访问日志、日统计与分钟级聚合 `traffic_rollup_minutely` |
| 指标库 | `data/metrics.db` | 90 天分钟级分块列式压缩遥测、Top-K 进程历史、探测与诊断结果、Moshiro 自身流量计量 |

并发上报的心跳、遥测、健康指标和探测结果按库合并提交。每个写入队列可容纳 128 个请求，最多收集 3 毫秒或 64 个请求，队列满时调用方等待。主库与指标库分别提交，启用指标库时两边都写入成功才返回探测回执。

自身流量按节点及分钟在内存中累加，每 5 秒提交一次，正常关闭时提交剩余数据。写入失败时保留计数并重试。异常退出可能丢失尚未提交的流量统计。

遗留数据库结构可通过 `moshiro-backend migrate` 子命令幂等升级（支持 `-dry-run`、`-backup`、`-vacuum` 与 `-prune-legacy`）。

相关文档：[Backend 设计](backend.md) · [Agent 设计](agent.md) · [Backend Agent 接口规范](backend-agent-api.md) · [Agent 本地 API](agent-local-api.md) · [容器与部署](deploy.md)
