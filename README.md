# Moshiro

Go 编写的双向 TCP / TLS / QUIC 网络质量测量与节点运维项目。

## 主要能力

- **双向测量与即时诊断**：支持 `Agent A ↔ Agent B` 双栈（IPv4 / IPv6）探测与周期任务，覆盖 TCP、TLS 与 QUIC（建连/握手耗时、RTT 分位数、拥塞窗口、丢包率与重传），以及实时流式 `ping` / `trace` / `dns` / `dot` / `doh` / `http` / `pmtu` 诊断。
- **节点运维与遥测存储**：一次性认领令牌一键接入（Linux / Windows / macOS / OpenWrt）、WSS 长连接控制面（`permessage-deflate`）、主动/被动无残留卸载；90 天分钟级分块列式压缩遥测与 Top-K 进程历史，内置 `moshiro-backend migrate` 遗留数据一键迁移子命令。
- **IP / ASN 富化**：集成 GeoLite2、Merged-IP、DB-IP City Lite、RIPE IPmap、`bgp.tools` 与 RIPEstat 多源融合查询。
- **双端隔离与 MCP 运维**：独立访客端（`web/display/`）与管理端（`web/admin/`），Backend 支持 `-listen` / `-admin-listen` 双端口隔离监听；内置 `/api/v1/mcp` 读写运维工具与独立 API Key Scope 授权。
- **自更新与回滚**：原生发行包与容器镜像（Docker Compose / Podman Quadlet）均支持更新检查、镜像源切换、备份与启动保护自动回滚。

## 原生运行

Backend 前往 [Releases](https://github.com/PVPGOOD/moshiro/releases) 下载对应发行包：

- **Linux**：[amd64](https://github.com/PVPGOOD/moshiro/releases/latest/download/moshiro-linux-amd64.tar.gz) | [arm64](https://github.com/PVPGOOD/moshiro/releases/latest/download/moshiro-linux-arm64.tar.gz)
- **Windows**：[amd64](https://github.com/PVPGOOD/moshiro/releases/latest/download/moshiro-windows-amd64.zip) | [arm64](https://github.com/PVPGOOD/moshiro/releases/latest/download/moshiro-windows-arm64.zip)
- **macOS**：[Agent 单文件部署](docs/agent.md#单文件运行)，支持 Intel 和 Apple 芯片，Backend 需自行构建

首次设置前，展示端不公开节点、历史和任务。管理员在管理端输入后端本次启动日志中的 `claim_code`，创建首个管理员后展示端自动开放。重启后使用新码。Agent 安装脚本单独完成节点注册，无需输入管理员认领码。

解压后启动 Backend（首次启动会在运行日志打印认领码 `claim_code`，访问管理端 `/setup` 完成初始化）：

```sh
./moshiro-backend -listen 127.0.0.1:8080 -admin-listen 127.0.0.1:8081 -web-dir web/display -admin-web-dir web/admin
# Windows: .\moshiro-backend.exe -listen 127.0.0.1:8080 -admin-listen 127.0.0.1:8081 -web-dir web/display -admin-web-dir web/admin
```

Agent 在管理端「节点」页面预登记后生成一键安装命令接入。

## 容器运行

提供多架构镜像（Docker Compose / Podman Quadlet），镜像地址、双端口隔离与自动更新说明见 [容器与部署说明](docs/deploy.md)。

```sh
# Docker Compose
docker compose -f deploy/compose/compose.yaml up -d

# Podman Quadlet
cp deploy/quadlet/moshiro-*.container deploy/quadlet/moshiro-data.volume deploy/quadlet/moshiro.network ~/.config/containers/systemd/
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

相关文档：[项目框架设计](docs/architecture.md) · [Backend 设计](docs/backend.md) · [Agent 设计](docs/agent.md) · [容器与部署](docs/deploy.md) · [开发与 Git 约定](AGENTS.md) · [变更日志](CHANGELOG.md)

## 说明

部署至公网时请使用 HTTPS 并保留默认安全 Cookie 设置（`-secure-cookies=true`）。

## 贡献者

感谢每一位为本项目贡献代码、反馈问题的朋友。

<a href="https://github.com/PVPGOOD/moshiro/graphs/contributors">
  <img src="https://contrib.rocks/image?repo=PVPGOOD/moshiro" alt="贡献者" />
</a>

## 许可证

[Apache License 2.0](./LICENSE)
