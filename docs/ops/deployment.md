# 部署

## Backend

从 [GitHub Releases](https://github.com/PVPGOOD/moshiro/releases/latest) 下载 `moshiro-compose-backend.yaml`，保存为 `compose.yaml`，同目录创建 `.env`：

```dotenv
MoShiro__PublicUrl=https://panel.example.com
```

运行 `docker compose up -d` 或 `podman compose up -d`。默认绑定 `127.0.0.1:8080`，由同机 HTTPS 反向代理转发；持久数据位于 `moshiro-backend-data` 卷。首次打开 `/admin/`，用日志中的认领码创建管理员。

## Agent

在管理端创建加入令牌，复制对应平台的安装命令。Linux 容器模板见 [Compose](../../packaging/compose/agent/compose.yaml) 和 [Quadlet](../../packaging/quadlet/moshiro-agent.container)，原生安装见 [Agent](../../backend/agent/README.md#注册与运行)。

创建带属主的加入令牌时，请登录账号并选择自己已加入信任根的 Passkey。API token 没有关联账号，不能替账号选择属主。

需要接受直接测量的节点应开放 `7443/tcp`（控制）、`7443/udp`（QUIC）和 `7444/tcp`（TCP 测量）。地址与端口以管理端和 `agent.json` 的配置为准。OpenWrt 原生包面向 ARM64。

## 发布

PR 和 `main` 的推送只运行[验证](../../.github/workflows/verify.yml)。日常变更记入 [`CHANGELOG.md`](../../CHANGELOG.md) 的 `Unreleased`。发布前将这些记录归入对应版本，并在 [`RELEASE_NOTES.md`](../../RELEASE_NOTES.md) 写本次更新和升级提示（至少一条 `- ...`）。合入 `main` 后创建附注 tag：

```sh
git tag -a vX.Y.Z -F RELEASE_NOTES.md
git push origin tag vX.Y.Z
```

将 `vX.Y.Z` 换成本次版本。[发布流程](../../.github/workflows/release.yml)校验 tag，并用其说明生成 Release 正文和下载表。Windows 和 macOS 使用原生 runner；Linux 和 OpenWrt 使用 AotAnywhere。

发布流程并行运行测试和构建。Linux Backend 构建需要前端产物；签名与上传等所有验证和构建通过后才开始。

在 Actions 手动运行 `Release` 可验证完整构建矩阵，产物留在该次运行的 Artifacts。

- GitHub Releases 提供 Linux amd64/arm64、Windows x64/arm64 和 macOS Intel/Apple Silicon 的 Agent 安装包、OpenWrt ARM64 的安装脚本和签名包、Compose 模板、统一的 `SHA256SUMS` 及签名清单。
- GHCR 提供 amd64/arm64 的 `ghcr.io/pvpgood/moshiro/moshiro-backend` 和 `ghcr.io/pvpgood/moshiro/moshiro-agent`，例如 `:0.4.2` 和 `:latest`。容器宿主机更新器从 GHCR 读取签名清单；Backend 和 OpenWrt 从 GitHub Releases 读取签名清单。

在仓库的 Actions secrets 中配置 `RELEASE_SIGNING_KEY`，其公钥须与 [`release-key.pub.pem`](../../packaging/update/release-key.pub.pem) 一致。首次发布创建 GHCR 包后，将两个镜像及其 `-manifest` 包设为公开。
