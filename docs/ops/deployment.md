# 部署

## Backend

使用 [`compose.yaml`](../../packaging/compose/backend/compose.yaml)，将其保存为 `compose.yaml`，同目录创建 `.env`：

```dotenv
MoShiro__PublicUrl=https://panel.example.com
```

运行 `docker compose up -d` 或 `podman compose up -d`。默认绑定 `127.0.0.1:8080`，由同机 HTTPS 反向代理转发；持久数据位于 `moshiro-backend-data` 卷。首次打开 `/admin/`，用日志中的认领码创建管理员。

## Agent

在管理端创建加入令牌，复制对应平台的安装命令。Linux 容器模板见 [Compose](../../packaging/compose/agent/compose.yaml) 和 [Quadlet](../../packaging/quadlet/moshiro-agent.container)，原生安装见 [Agent](../../backend/agent/README.md#注册与运行)。

需要接受直接测量的节点应开放 `7443/tcp`（控制）、`7443/udp`（QUIC）和 `7444/tcp`（TCP 测量）。地址与端口以管理端和 `agent.json` 的配置为准。OpenWrt 原生包面向 ARM64。

## 发布

CI 配置以 [`.woodpecker/`](../../.woodpecker/) 为准。正式版使用 `vMAJOR.MINOR.PATCH` tag，开发与正式镜像分别发布到 `moshiro-dev/` 和 `moshiro/`。

镜像签名清单由 [`ci/release-manifest.sh`](../../ci/release-manifest.sh) 生成。发布公钥位于 [`packaging/update/release-key.pub.pem`](../../packaging/update/release-key.pub.pem)，私钥留在 CI 或发布者本地。
