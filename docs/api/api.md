# Backend API

端点、参数与响应以 [OpenAPI](../../backend/openapi/v1.json) 为准，运行时可访问 `/openapi/v1.json`。

| 路径 | 用途与认证 |
| --- | --- |
| `/api/public` | 展示与手动路由追踪。站点公开时允许匿名访问，私有时使用会话或只读令牌。 |
| `/api/admin` | 管理。使用 Cookie 会话与 CSRF 校验，或具备相应能力的 API 令牌。 |
| `/api/agent/v1` | 节点。加入令牌用于注册，节点用签名认证建立 RPC 连接。 |

公开响应省略 IP、城市和 ASN。路由追踪返回线路分类、逐跳时延和丢包；访客发起手动追踪受限流。

## 契约

- 路径使用小写，查询参数和 JSON 字段使用 `snake_case`。每个端点声明稳定的 `operationId`。
- 错误使用 `application/problem+json`，客户端按 `code` 判断。
- 可选字段可向后兼容；删除、改名或改变语义时注明破坏性变更。
- 修改接口后构建 Backend 更新 `backend/openapi/v1.json`，然后运行 `npm run gen:api --prefix web`。
