# 容器与部署说明

发布 `v*` 标签且检查通过后，GitHub Actions 会同步构建并推送多架构容器镜像（`linux/amd64`、`linux/arm64`）至 GHCR：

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

## Podman Quadlet

单元文件：[deploy/quadlet/](../deploy/quadlet/)

```sh
cp deploy/quadlet/moshiro-*.container deploy/quadlet/moshiro-data.volume ~/.config/containers/systemd/
systemctl --user daemon-reload
systemctl --user start moshiro-backend.service
```

如需运行 Agent，先编辑 `moshiro-agent.container` 中的 `-backend` 地址，再启动 `moshiro-agent.service`。
