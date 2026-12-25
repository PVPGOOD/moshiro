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

### Quadlet 静默自动更新（每 5 分钟）与后台秒级触发

单元文件已启用 `AutoUpdate=registry`。在宿主机一次性启用定时器、`.path` 秒级触发器与 linger 后：
- **静默自动更新**：每 5 分钟自动检查镜像更新、拉取并重启（失败由 Podman 自动回滚）。
- **后台秒级触发**：在管理端点击 **检查更新** 发现新版本时，Backend 会写入 `/data/.podman-update-trigger`（零特权、无需挂载 Podman socket）；宿主机 `moshiro-auto-update.path` 捕获变化后立即执行 `podman auto-update`。

```sh
cp deploy/quadlet/moshiro-auto-update.path deploy/quadlet/moshiro-auto-update.service ~/.config/containers/systemd/
mkdir -p ~/.config/systemd/user/podman-auto-update.timer.d
cat > ~/.config/systemd/user/podman-auto-update.timer.d/override.conf <<'EOF'
[Timer]
OnCalendar=
OnCalendar=*:0/5
RandomizedDelaySec=30
EOF
systemctl --user daemon-reload
systemctl --user enable --now podman-auto-update.timer moshiro-auto-update.path
loginctl enable-linger "$USER"
```

如需手动立即检查并更新，也可执行 `systemctl --user start podman-auto-update.service`（或 `podman auto-update`）。
