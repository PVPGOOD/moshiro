# Moshiro

Go 编写的双向 UDP/TCP 网络质量测量项目。

## 原生运行

Backend 前往 [Releases](https://github.com/PVPGOOD/moshiro/releases) 下载对应发行包（内含 `moshiro-backend`、`moshiro-agent` 及构建好的 `web/display/`、`web/admin/`）：

- **Linux**：[amd64](https://github.com/PVPGOOD/moshiro/releases/latest/download/moshiro-linux-amd64.tar.gz) | [arm64](https://github.com/PVPGOOD/moshiro/releases/latest/download/moshiro-linux-arm64.tar.gz)
- **Windows**：[amd64](https://github.com/PVPGOOD/moshiro/releases/latest/download/moshiro-windows-amd64.zip) | [arm64](https://github.com/PVPGOOD/moshiro/releases/latest/download/moshiro-windows-arm64.zip)
- **macOS**：暂未提供预构建发行包，可使用 Go 从源码运行

解压后启动 Backend（首次启动会在运行日志打印认领码 `claim_code`）：

```sh
./moshiro-backend -web-dir web/display
# Windows: .\moshiro-backend.exe -web-dir web/display
```

管理站单独托管 `web/admin/` 并代理 `/api/v1/admin/` 与 `/api/v1/auth/`，访问管理端进入 `/setup` 完成初始化。Agent 后续支持在 Backend 管理端生成一键部署链接接入。

## 容器运行

提供多架构镜像（Docker Compose / Podman Quadlet），镜像地址与部署步骤见 [容器与部署说明](docs/deploy.md)。

```sh
# Docker Compose
docker compose -f deploy/compose/compose.yaml up -d

# Podman Quadlet
cp deploy/quadlet/moshiro-*.container deploy/quadlet/moshiro-data.volume ~/.config/containers/systemd/
systemctl --user daemon-reload && systemctl --user start moshiro-backend.service
```

## 本地开发

需要 Go 1.26.12+ 与 Node.js 24。

```sh
go run ./backend/cmd/backend -secure-cookies=false
npm --prefix web/display ci && npm --prefix web/display run dev   # http://127.0.0.1:5173/
npm --prefix web/admin ci && npm --prefix web/admin run dev       # http://127.0.0.1:5174/
go run ./agent/cmd/agent -backend http://127.0.0.1:8080
```

相关文档：[项目框架设计](docs/architecture.md) · [Backend 设计](docs/backend.md) · [开发与 Git 约定](AGENTS.md)

## 说明

本项目处于早期开发阶段，Agent 长连接与实际 UDP/TCP 测量能力按文档逐步完善。部署至公网时请使用 HTTPS 并保留默认安全 Cookie 设置。

## 贡献者

感谢每一位为本项目贡献代码、反馈问题的朋友。

<a href="https://github.com/PVPGOOD/moshiro/graphs/contributors">
  <img src="https://contrib.rocks/image?repo=PVPGOOD/moshiro" alt="贡献者" />
</a>

## 许可证

[Apache License 2.0](./LICENSE)
