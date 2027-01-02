# Backend 设计

展示端与管理端是两个独立的 React 项目，共用一个 Go Backend（`backend/`）。Backend 沿用标准库 `net/http`，底层收束身份鉴权、权限校验、请求限流、跨源保护、日志审计、SQLite 持久化与自更新保护。

## 双端口隔离与 API 边界

`moshiro-backend` 支持单端口统一模式与双端口隔离模式（启用 `-admin-listen` 后自动隔离）：

- **访客端口（`-listen`，默认 `127.0.0.1:8080`）**：托管 `web/display/`，仅放行 `/api/healthz`、`/api/v1/display/*`、`/api/v1/auth/*`；其余路径（`/api/v1/admin/*`、`/api/v1/agent/*`、`/api/v1/mcp`）直接返回 `404`。
- **管理端口（`-admin-listen`，容器默认 `8081`）**：托管 `web/admin/` SPA，放行 `/api/healthz`、`/api/v1/admin/*`、`/api/v1/auth/*`、`/api/v1/agent/*` 与 `/api/v1/mcp`。

| 路由前缀 | 调用方 | 职责 |
| --- | --- | --- |
| `/api/healthz`、`/api/v1/display/healthz` | 探活 / 展示端 | 返回服务健康状态、系统状态与 `state_label` |
| `/api/v1/display/` | `web/display/` | 节点列表与历史、测量任务与详情历史、诊断任务与历史 |
| `/api/v1/auth/` | 两套前端 | 系统初始化（`claim_code`）、状态查询、注册、登录、登出、个人资料与密码修改 |
| `/api/v1/admin/` | `web/admin/` | 概览、审计、成员角色、节点/任务/诊断与实时 SSE 流、流量分析、存储治理、API Key / MCP 配置、通知渠道与版本更新 |
| `/api/v1/agent/` | VPS Agent | 一键安装脚本、安装进度上报、一次性令牌认领与 WSS 长连接接入 |
| `/api/v1/mcp` | MCP 客户端 | 内置运维 MCP 端点，使用 API Key（`Bearer`）及细粒度 Scope 鉴权 |

## 身份、会话与权限

- **初始化**：首次启动在日志打印一次性认领码 `claim_code`，在展示端首页或管理端 `/setup` 创建首个管理员。双端口模式下，展示端的 `POST /api/v1/auth/initialize` 仅在首次设置期间可用，不签发管理会话，不设置跨域来源。完成后展示端自动进入监控页。
- **密码与会话**：使用 Argon2id 哈希密码；使用 SCS 管理会话并持久化到 SQLite（`moshiro_session` Cookie，`HttpOnly`、`SameSite=Lax`，默认 `Secure=true`、14 天有效期、`Persist=false`）。本地开发可通过 `-secure-cookies=false` 关闭 HTTPS 要求。
- **角色模型**：`admin`（全部管理操作）与 `viewer`（只读查看）。新注册成员默认为 `viewer`，角色变更与审计记录在同一事务内提交，且至少保留一名管理员。
- **API Key 与 MCP Scope**：`backend/internal/apikey/` 签发独立密钥（仅存哈希），覆盖 `overview:read`、`traffic:read`、`audit:read`、`update:read/write`、`notify:read/write`、`agents:read/write`、`telemetry:read/write`、`accounting:read/write` 与 `storage:read/write`。

## 审计与运行日志

- **审计日志**：持久化到主库，记录初始化、注册、登录、角色变更、节点/任务操作、配置与存储治理等业务事件，支持噪声折叠与分级清理。
- **运行日志**：由 Go `slog` 输出 JSON，记录请求开始时间、耗时、方法、路径与状态码，省略查询参数、请求体和凭据。
- 响应返回 `X-Request-ID`，业务审计与运行日志通过该 ID 关联。

## 核心子系统

| 包路径 | 职责 |
| --- | --- |
| `backend/internal/console/` | 路由挂载、认证/成员/审计、管理接口、存储文件治理、DNS 查询与 MCP 工具实现（`mcp_*.go`） |
| `backend/internal/agent/` | 节点与任务存储、安装进度/卸载状态机、WSS 长连接 Hub、结果落库与展示端视图组装 |
| `backend/internal/metrics/` | 90 天分钟级分块列式压缩（Delta/DoD + 定点数 + 字典 + `zlib`）、进程历史、探测/诊断存储与自身流量计量 |
| `backend/internal/traffic/` | 请求访问中间件、可信代理 IP 解析（`-trusted-proxies`）、日统计与分钟级聚合 |
| `backend/internal/asn/` | 多源 IP/ASN 富化（GeoLite2、Merged-IP、DB-IP City Lite、RIPE IPmap、`bgp.tools`、RIPEstat IRR/WHOIS）与缓存刷新 |
| `backend/internal/migrate/` | 幂等遗留库迁移引擎（配合 `moshiro-backend migrate` CLI） |
| `backend/internal/updater/` | 原生与容器（Docker Compose / Podman Quadlet）更新下载、镜像源切换、SQLite `VACUUM INTO` 备份与启动保护回滚 |
| `backend/internal/apikey/`、`notify/` | API Key / Scope 管理与 Webhook 通知发送 |
| `backend/internal/httpx/`、`logging/`、`system/` | 统一路由策略/错误处理、JSON 请求日志、认领码/运行环境与系统状态管理 |

## 部署与出站隐私约定

- 出站网络请求统一使用中性常规请求头，禁止携带项目名、仓库地址、邮箱或实例域名等内部标识。
- 容器与双端口隔离部署详见 [容器与部署说明](deploy.md)。
