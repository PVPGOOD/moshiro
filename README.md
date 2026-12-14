# MoShiro

自托管的网络线路质量监控。

## 功能

- 按方向和 IPv4 / IPv6 分别记录线路。
- 查看实时与历史指标、比较线路、追踪路由变化。
- 在管理端注册节点、编排测量任务和发起按需测试。

## 容器快速开始

1. 下载 [Backend Compose](https://github.com/PVPGOOD/moshiro/releases/latest/download/moshiro-compose-backend.yaml)，保存为 `compose.yaml`。
2. 按[部署文档](docs/ops/deployment.md#backend)配置面板域名和 HTTPS，运行 `docker compose up -d`（Podman 使用 `podman compose up -d`）。
3. 从 Backend 容器日志获取认领码，在 `/admin/` 创建管理员，再生成加入令牌[注册 Agent](backend/agent/README.md#注册与运行)。

### 原生 Agent 下载

- [Linux](https://github.com/PVPGOOD/moshiro/releases/latest)：x64 / ARM64
- [Windows](https://github.com/PVPGOOD/moshiro/releases/latest)：x64 / ARM64
- [macOS](https://github.com/PVPGOOD/moshiro/releases/latest)：Intel / Apple Silicon
- [OpenWrt 安装脚本](https://github.com/PVPGOOD/moshiro/releases/latest/download/moshiro-openwrt.sh)：ARM64

历次更新见[变更记录](CHANGELOG.md)。

## 本地开发

本地开发需要 .NET SDK 10（版本见 [`global.json`](global.json)）、Node.js 和 npm。在仓库根目录的两个终端分别运行：

```sh
cd backend && dotnet run --project src/MoShiro.Backend -- --urls http://localhost:5000
npm ci --prefix web && npm run dev --prefix web
```

打开[展示端](http://localhost:5173/)或[管理端](http://localhost:5173/admin/)。首次进入管理端时，从 Backend 日志获取认领码。

## 文档

[架构](docs/design/architecture.md) · [部署](docs/ops/deployment.md) · [安全](docs/security/security.md) · [API](docs/api/api.md) · [开发](docs/dev/project-layout.md)

## 贡献者

<a href="https://github.com/PVPGOOD/moshiro/graphs/contributors">
  <img src="https://contrib.rocks/image?repo=PVPGOOD/moshiro" alt="贡献者" />
</a>

## 许可证

[Apache License 2.0](LICENSE)
