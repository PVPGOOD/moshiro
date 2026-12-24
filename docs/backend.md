# Backend 设计

展示端与管理端是独立的 React 项目，共用一个 Go Backend。两端分别构建和部署，展示站只分发自身产物并访问展示和登录 API。用户自助注册后默认为只读成员，管理员可在管理后台调整角色。

## 倒金字塔基础层

上层负责展示、成员管理和测量编排。以下机制归基础层，上层通过统一的入口和结果契约使用。

| 基础能力 | 统一职责 |
| --- | --- |
| 身份与权限 | OIDC 会话、CSRF、成员角色、节点凭据和撤销。HTTP 路由组统一校验身份与权限。 |
| 协议与资源限制 | 校验消息、任务授权、对端地址、期限和流量上限。Agent 和 Backend 的探测端按同一规则执行。 |
| 连接与任务可靠性 | 统一心跳、重连退避、任务截止时间和重试规则。使用尝试 ID 去重，确认落库后再回执。 |
| 持久化 | 记录成员角色变更、任务状态和分方向结果。统一区分超时、路径失败和缺测。 |

管理路由组统一检查会话和角色。

## API 和发布边界

| API | 调用方 | 契约 |
| --- | --- | --- |
| `/api/v1/display/` | `web/display/` | `GET /healthz` 返回通用健康状态。后续通过 `GET /links`、`GET /runs` 和 `GET /runs/{id}` 展示网络质量。健康检查公开，测量结果默认登录后可读。 |
| `/api/v1/admin/` | `web/admin/` | `GET /overview`、`GET /audit`、`GET /members` 和 `PATCH /members/{id}` 提供概览、审计和角色管理。所有操作统一校验 `admin` 角色。 |
| `/api/v1/auth/` | 两套前端 | `POST /register`、`POST /login`、`POST /logout`、`GET /me` 提供账号和会话。 |
| `/api/v1/agent/` | VPS Agent | `POST /enroll` 注册节点。`GET /connect` 升级为 WSS，校验节点专用凭据。 |

- 展示应用只维护展示和登录所需的请求类型，产物中不分发管理客户端、管理数据模型或管理 API 文档。展示站的代理只转发 `/api/v1/display/` 和 `/api/v1/auth/`。管理站单独部署，代理 `/api/v1/admin/` 和 `/api/v1/auth/`，两站转发到同一 Go 服务。Go 的 `-web-dir` 只用于展示端。
- 管理 API 由 Backend 在每次请求时校验会话和角色。无会话返回 `401`，已登录但无权返回 `403`。展示结果使用专用响应字段，只包含展示所需的节点标识和测量汇总。
- 当前已接通展示健康检查，以及登录、概览、审计和用户管理。兼容现有 Agent 的 `GET /api/healthz`。测量与 Agent 长连接接口仍是后续契约。

## 登录和成员管理

首版先用 Go Backend 提供用户名、密码和自助注册，账号存入 SQLite。使用 Argon2id 保存密码，SCS 管理服务端会话，Go 的跨源保护统一校验写请求。Pocket ID + OIDC 保留为可选身份来源。 [Argon2id](https://pkg.go.dev/github.com/alexedwards/argon2id) · [SCS](https://github.com/alexedwards/scs)

| 方案 | 能复用什么 | 对 Moshiro 的取舍 |
| --- | --- | --- |
| Pocket ID | Go 编写的 OIDC 身份服务，内置自助注册、成员和 Passkey 登录 | 提供标准 OIDC 登录。Moshiro 管理应用内权限。[项目](https://github.com/pocket-id/pocket-id) · [用户管理](https://pocket-id.org/docs/setup/user-management) |
| Authboss | 可嵌入 Go 的模块化认证库，提供登录、注册、账号确认与找回 | 单进程部署，应用还需接好存储、界面和邮件。[Authboss](https://github.com/aarondl/authboss) |
| go-dev-auth | 参考 Better Auth 设计的 Go 库，覆盖会话、邮箱密码与社交登录等 | 与 Better Auth 的嵌入方式接近，目前仍在 `0.x`，适合另做集成验证。[项目](https://github.com/go-dev-auth/go-dev-auth) · [版本](https://github.com/go-dev-auth/go-dev-auth/releases) |
| SuperTokens | Go SDK、React 登录界面和用户管理控制台 | 适合明确需要邮箱密码或应用内登录界面时，需要运行独立 Core 或使用托管服务。[架构](https://supertokens.com/docs/index.html) · [Go SDK](https://github.com/supertokens/supertokens-golang) |

- 两站各走同源 API，按主机保存会话 Cookie。生产 Cookie 使用 `HttpOnly`、`Secure`、`SameSite=Lax`。会话保存在内存中，重启后重新登录。[OWASP 会话管理](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html)
- 新成员默认为 `viewer`。部署时使用 `-bootstrap-admin` 启用首个管理员。之后由管理员在用户页调整角色，至少保留一名管理员。每次管理请求读取成员当前角色。
- 成员服务统一处理注册、认证、查询、计数和角色变更。审计统一记录注册、成功登录和角色变更。注册和角色变更与对应的审计记录一起提交。

## 审计与运行日志

- **审计**持久化到 SQLite，管理端按时间查阅注册、成功登录和角色变更。事件保留操作人、目标和结果。
- **运行日志**由 Go `slog` 输出 JSON。API 中间件记录开始时间、耗时、方法、路径和状态码。后端错误进入同一个请求日志。部署时用进程或容器的日志收集方式保存。
- 请求返回 `X-Request-ID`。通过 API 产生的业务审计也带同一个 ID。运行日志省略查询参数、请求体和凭据。

| 角色 | 可执行操作 |
| --- | --- |
| `admin` | 查看结果，增减节点，调整成员角色和访问权限，创建或取消测量，配置周期 |
| `viewer` | 查看节点在线状态、测量状态和历史结果 |

## Agent 注册和长连接

1. 管理员预先登记节点及探测地址，签发短期一次性注册令牌。Agent 通过 HTTPS 兑换可撤销的独立节点凭据，之后用 `Authorization` 请求头连接 `/api/v1/agent/connect`。禁用节点时，Backend 关闭现有连接并拒绝重新接入。
2. Agent 主动连接 Backend。首版采用 WebSocket + 版本化 JSON 消息，可复用 `github.com/coder/websocket`。连接内上报 Agent 版本和探测能力，支持心跳、任务确认和结果回传。每个节点保留一个有效连接，断开后带随机抖动退避重连。 [Go WebSocket 库](https://github.com/coder/websocket)
3. Backend 用最近心跳显示节点在线状态。每次尝试有独立标识和截止时间。Agent 重连后用原尝试 ID 重传已产生的结果，Backend 持久化后确认，并按尝试 ID、报告节点与方向去重。超过截止时间且未收到的结果标记缺测。

## 测量任务

- 支持 `Agent A ↔ Agent B` 和 `Agent ↔ Backend`。任务指定节点对、协议、时间、最大速率和流量上限。管理员选择需要定期测量的节点对，也可立即发起一次。WSS 长连接用于调度和回传，两端用独立 TCP/UDP 流量实测。
- Backend 先让接收方准备并确认，再下发发送命令。每个方向有自己的状态和结果。端点只为当前有效任务接收已登记对端的测量流量，并限制并发和总量。Backend 自身参与测量时也按同一规则执行。
- 节点离线时跳过该次计划并记录原因。进行中的任务若断线或超时，保留已经确认的方向结果，另一方向显示缺测。两端在线但无法直连时，记录路径失败。双向都有结果才显示整次测量完成。
- 结果按 `run_id`、尝试 ID、协议、源端、目标端和时间点查询。每个方向保留必要的包数、耗时和有效字节数，前端可据此解释丢包、RTT、建连和吞吐。指标口径见 [项目设计](architecture.md)。

## 存储和验收

沿用 Go `net/http`。单实例先用 SQLite 保存成员、节点、计划、测量尝试和结果。在线连接保存在内存，结果落库。每次测量只保存方向汇总，用最近一段时间的结果生成趋势。数据写入量增大后再评估保留周期和存储。

本轮验收登录后进入概览、审计可查、用户角色可更新，以及展示产物与管理产物的隔离。后续接入 Agent 注册与长连接，再实现双节点测量和 Backend 端点。
