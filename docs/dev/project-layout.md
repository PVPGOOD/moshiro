# 开发

| 目录 | 职责 |
| --- | --- |
| `backend/agent` | Agent 与节点测试 |
| `backend/fleet` | 通用节点框架与 `fleet-enroll` |
| `backend/shared` | 测量积木、协议与任务定义 |
| `backend/src` | Backend API、编排、网关、分析与存储 |
| `web` | 展示端、管理端与共享组件 |
| `packaging`、`ci` | 安装模板、构建与发布脚本 |

## 构建与检查

在仓库根目录运行：

```sh
dotnet build MoShiro.slnx -c Release
dotnet test --solution backend/MoShiro.slnx -c Release
npm ci --prefix web
npm run build --prefix web
npm run lint:css --prefix web
```

## 约定

- C# 格式与禁用 API 由 [`backend/.editorconfig`](../../backend/.editorconfig) 和 [`BannedSymbols.txt`](../../backend/BannedSymbols.txt) 检查。异步 I/O 传递取消令牌，时钟使用 `TimeProvider`，JSON 使用源码生成。
- Fleet 不依赖 `MoShiro.*`，API 不依赖存储实现。新增 RPC 先声明方向、类型和角色，节点参数经过 `ParamSpec` 与本地 `BudgetGuard`。
- 更新 REST 契约时重新生成 [OpenAPI](../../backend/openapi/v1.json) 与前端类型。兼容性规则见 [API](../api/api.md)。
- 前端颜色定义在 [`web/shared/theme/tokens.css`](../../web/shared/theme/tokens.css)。代码位置和 CI 约定见 [`AGENTS.md`](../../AGENTS.md)。
