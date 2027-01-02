# Moshiro 开发约定

## 项目框架

- 使用单仓库。`agent/` 和 `backend/` 使用 Go，分别使用 `agent/go.mod` 和根目录的 `go.mod`。`web/display/` 和 `web/admin/` 各自是独立的 React、TypeScript、Vite 项目，共用一个 Backend。
- Agent 运行在 VPS 上，通过长连接接受配置并上报遥测与双轨探测结果。Backend 管理成员、节点和任务，原生支持访客端与管理端双端口隔离监听及内置 MCP 运维工具。详见 [项目设计](docs/architecture.md) 和 [Backend 设计](docs/backend.md)。
- Go CI 仅在 Linux x64 上执行格式检查、静态检查、测试和构建。Release 在 Linux x64 上交叉构建 Linux 与 Windows 的 amd64、arm64 发行包，Agent 另发布 macOS 的 amd64、arm64 版本。
- 当前处于开发阶段，允许按目标调整协议、启动参数和安装方式，无需为旧版本保留兼容分支。涉及破坏性变更时说明升级或重新部署方式，保留用户数据和远程维护通道。

## 设计、实现与文案

- 架构采用倒金字塔。展示、管理和测量特性放在上层，安全与鲁棒性收束在底层。会话和权限、节点凭据、协议校验、限流、超时、重试与幂等由底层统一提供，上层按契约使用。
- 用户生命周期集中在成员服务，通过 Get、Find、List、SetRole 等方法访问。审计通过统一的 Record、List、Count 接口访问。角色变更与审计记录在同一事务内提交。
- **状态文案单一真源**：系统状态、更新状态、运行方式、环境、角色与审计动作的中文展示文案统一在后端维护并通过 `*_label` 字段下发；前端只保留英文 code（供逻辑判断和 CSS `data-state`）并直接渲染后端标签，不重复硬编码映射表。
- 审计和运行日志分开。审计存业务事件，运行日志用 `slog` 输出 API 请求和后端错误。两者通过请求 ID 关联，运行日志省略查询参数、请求体和凭据。
- **出站请求隐私**：所有对外网络请求（包括但不限于 `User-Agent`、`Referer`、`Origin`、自定义请求头、查询参数、MCP `clientInfo` 等）必须使用常规中性标识（如通用浏览器 `User-Agent`），**禁止包含项目名（`moshiro`）、仓库地址、GitHub 用户名/组织名、邮箱、实例域名或任何内部标识**（例如禁止 `moshiro-backend-asn`、`(+https://github.com/...)` 或 `?client=...`）。
- 围绕当前目标收束实现。替代路径通过验证后，可以清理本次改动涉及的弃用代码、配置和文档，并检查仍在使用的调用方。
- 页面、文档、Commit 和 Agent 回复使用中性、简约的中文。先说结果，再给必要的操作、验证或限制。

## Git 与发布

1. 从 `main` 开分支。小且独立的改动开一个 PR，存在依赖的改动拆成堆叠 PR，依次以 `main`、前一层分支为目标。按变更自然拆分。
2. Commit 使用 Conventional Commits，描述用简短中文，例如 `feat: 初始化项目`、`ci: 配置发布`、`docs: 更新项目文档`。PR 标题和正文保持简短纯文本，避免复杂语法或转义错误（PowerShell 下使用单引号 here-string 传递），堆叠 PR 在摘要注明依赖。
3. **提交前安全自查**：检查 diff 中不含密钥、令牌、口令、认领码、真实邮箱、内部地址或隐私描述；文档、注释与提示文案保持中性、简约。
4. **本地测试优先**：堆叠 PR 每一层在推送前必须先在本地通过对应全量检查（`gofmt` / `go vet` / `go test` / 双端前端 `typecheck` 与 `build` / 脚本语法检查），确认底层与各层均在本地通过后再推送分支并开 PR，避免底层失败导致上层并发空跑 CI。按依赖顺序合并：上一层合并后，先将下一层 PR 目标切换至 `main`，再将新增提交变基到 `main` 最新提交之上并推送触发重新检查。
5. GitHub Actions 通过且评审意见解决后，使用 Squash and Merge 合并到 `main`。**合并到 `main` 的 commit message 需参考该批堆叠 PR 的全部改动重新撰写，并在正文或末尾使用纯文本列出关联 PR**（GitHub commit message 不渲染 Markdown 链接，直接写 `#12` 会自动生成超链接，推荐格式：`PR: <标题> (#12)`，堆叠合并时逐行列出）。
6. 发布时，等 `main` 上的 CI 通过，再为通过检查的提交打标签（如 `v0.1.0`），标签工作流会自动构建并发布 GitHub Release（Linux/Windows 的 `amd64` 与 `arm64` 发行包）。

## Changelog 与更新说明约定（双轨维护）

- **面向开发者（`CHANGELOG.md` + `docs/changelog/`）**：
  - `CHANGELOG.md` 遵循 [Semantic Versioning](https://semver.org/)，顶部保留 `## [Unreleased]`，仅保留**当前次版本线**（如 `v0.7.x`）；更早次版本按文件归档到 `docs/changelog/vX.Y.md`（或合并早期区间如 `v0.1-v0.2.md`），并在 `CHANGELOG.md` 底部保留归档索引。
  - 每个版本下按需使用 `新增`、`优化`、`修复`、`安全`、`移除` 分类，记录模块、接口、工程细节并标注关联 PR（如 `PR #66`），不含密钥或隐私信息。
- **面向用户（`docs/release-notes.md`）**：
  - 专供 GitHub Release 顶部与管理端「更新说明」弹窗直接展示，只写用户能直观感知的变化，语言中性、简短、直白。
  - **禁止**在 `docs/release-notes.md` 中写入 PR 编号、代码路径、内部字段名或下载链接表格。
- **CI 强制校验**：打 `vX.Y.Z` 标签发布前，须同时在 `CHANGELOG.md` 与 `docs/release-notes.md` 归档对应 `## [vX.Y.Z] - YYYY-MM-DD` 小节；CI 会通过 `.github/scripts/check-changelog.sh` 自动校验两套日志格式与完整性。

## 前端

- 首版使用亮色模式。保持克制的留白、细边框与中性背景，并使用语义化主题变量（`src/theme.css`，两端各自维护以保持独立构建边界）和圆角几何；颜色仅用于表达真实状态。样式按职责拆分到 `styles/`（如 `base.css`、`auth.css`、`admin.css`），避免单一大 CSS 文件。
- 代码注释、界面文案、Commit 与 PR 描述保持中性独立，不引用外部设计系统或产品品牌名。
- 展示端只分发自己的构建产物，访问 `/api/v1/display/` 和 `/api/v1/auth/`。管理端单独发布，管理数据类型、契约和客户端放在管理端或 Backend 内部。
- 一个页面保留一个主标题，单一面板只保留一个主操作。优先使用语义化控件，保留可见键盘焦点，状态同时用文字表达。在窄屏检查布局和触控命中区域。
- 管理端使用 `motion/react` 统一处理导航和页面过渡，尊重系统减少动态效果的设置。
