# 容器与部署说明

CI/CD 在推送 `v*` 标签后统一编译**原生二进制产物**，并同时提供：

1. **原生发行包**：[GitHub Releases](https://github.com/PVPGOOD/moshiro/releases)
2. **多架构容器镜像**（复用同一批原生二进制打包，支持 `linux/amd64`、`linux/arm64`）：
   - `ghcr.io/pvpgood/moshiro-backend:<version>`（及 `:latest`）
   - `ghcr.io/pvpgood/moshiro-agent:<version>`（及 `:latest`）

## Docker Compose

配置文件：[deploy/compose/compose.yaml](../deploy/compose/compose.yaml)

```sh
docker compose -f deploy/compose/compose.yaml up -d
# 可选：同时启动 Agent
docker compose -f deploy/compose/compose.yaml --profile agent up -d
```

可通过环境变量 `MOSHIRO_VERSION` 指定镜像版本，通过 `MOSHIRO_BACKEND_URL` 指定 Agent 连接的 Backend 地址。

Compose 默认创建启用 IPv4 和 IPv6 的 `moshiro` 网络；Agent 上报公网 IPv6 仍需要宿主机支持 IPv6 出站连接。

## Podman Quadlet

单元文件：[deploy/quadlet/](../deploy/quadlet/)

```sh
cp deploy/quadlet/moshiro-*.container deploy/quadlet/moshiro-data.volume deploy/quadlet/moshiro.network ~/.config/containers/systemd/
systemctl --user daemon-reload
systemctl --user start moshiro-backend.service
```

如需运行 Agent，先编辑 `moshiro-agent.container` 中的 `-backend` 地址，再启动 `moshiro-agent.service`。

Quadlet 使用启用 IPv4 和 IPv6 的 Podman 网络。Agent 上报公网 IPv6 仍需要宿主机有可用的 IPv6 出站连接。升级已有部署时，复制新版单元后执行 `systemctl --user daemon-reload`，再重启已运行的 Moshiro 服务以接入新网络。
