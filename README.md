# Moshiro

Go 编写的双向 UDP/TCP 质量测量项目。首版 `v0.1.0` 先打通 Agent、一个 Backend、两个独立 React 前端和发布流程。

- [开发与 Git 约定](AGENTS.md)
- [项目框架与双向测量设计](docs/architecture.md)
- [Backend 设计与登录选型](docs/backend.md)

## 本地运行

需要 Go 1.26.12 或更新版本和 Node.js 24。

在仓库根目录启动 Backend。

```sh
go run ./backend/cmd/backend -secure-cookies=false
```

在第二个终端检查 Agent 到 Backend 的连通性。

```sh
go run ./agent/cmd/agent -backend http://127.0.0.1:8080
```

分别在两个终端启动展示和管理前端。从仓库根目录执行。

```sh
cd web/display
npm ci
npm run dev
```

```sh
cd web/admin
npm ci
npm run dev
```

展示端使用 <http://127.0.0.1:5173/>，管理端使用 <http://127.0.0.1:5174/>。两端将各自的 API 代理到 `127.0.0.1:8080`。

首次启动且系统状态为 `initializing` 时，Backend 会在运行日志中打印一次性认领码（`claim_code`）。打开管理端会自动进入 `/setup` 初始化页面，输入认领码、管理员用户名、绑定邮箱和密码即可完成初始化（公网域名 `admin_origin` 与 `display_origin` 可选，本地开发默认允许 `127.0.0.1` 和 `localhost`）。完成后系统状态切换为 `healthy`，认领码立即失效。

账号、系统状态和审计存到 `data/moshiro.db`。正式部署走 HTTPS，并使用默认的安全 Cookie。

## 检查与发布

在 Windows x64 和 Linux x64 上运行下列检查。Windows PowerShell 如限制了 `npm.ps1`，使用 `npm.cmd`。

```sh
gofmt -l agent backend
go vet ./...
go test ./...
go build ./...

npm --prefix web/display ci
npm --prefix web/display run typecheck
npm --prefix web/display run build
npm --prefix web/admin ci
npm --prefix web/admin run typecheck
npm --prefix web/admin run build
```

PR 和 `main` 更新会触发 GitHub Actions。向 GitHub 推送 `main` 上的 `v0.1.0` 标签后，工作流通过检查才会发布 GitHub Release。发布包覆盖 Windows 和 Linux 的 x64 与 ARM64，内含两个 Go 程序和分别构建的 `web/display/`、`web/admin/`。

解压后在包目录运行 `./moshiro-backend -web-dir web/display`，然后访问 <http://127.0.0.1:8080/>。Windows 上使用 `.\moshiro-backend.exe -web-dir web/display`。管理站在独立入口托管 `web/admin/` 并代理管理和登录 API，展示站只部署 `web/display/`。站点边界见 [Backend 设计](docs/backend.md)。
