# Rootless 节点安全运维 Helper 配置说明

当 `moshiro-agent` 以非 `root` 用户或 rootless 容器（`distroless:nonroot`）运行时，无法直接执行 `apt`/`apk`/`dnf` 升级系统包或重启宿主机。按部署模式选择其一：

## 1. 原生 `root` systemd 服务（无需 helper）
安装脚本会自动识别 `SERVICE_MODE=system` 且 `uid=0`，直接使用 `direct` 模式。按需在节点本地 `config.json` 中显式开启：

```json
{
  "allow_ops_patch": true,
  "allow_shell_reboot": true,
  "allow_shell_exec": false,
  "ops_allowed_packages": ["openssh*", "openssl*", "ca-certificates", "curl"]
}
```

## 2. 原生非 root 用户（`sudo_helper`）
以 `root` 一次性安装白名单 helper 与单行 `sudoers`：

```bash
install -m 0755 -o root -g root deploy/ops/moshiro-ops-helper /usr/local/sbin/moshiro-ops-helper
sed 's/<agent-user>/你的非root用户名/' deploy/ops/moshiro-agent.sudoers > /etc/sudoers.d/moshiro-agent
chmod 0440 /etc/sudoers.d/moshiro-agent
visudo -c
```

## 3. Podman / Docker rootless 容器（`socket_helper`）
容器保持 `distroless:nonroot` 不变，在宿主机部署 socket 桥接服务并把 `/run/moshiro-ops` 挂载进容器：

```bash
install -m 0755 -o root -g root deploy/ops/moshiro-ops-helper /usr/local/sbin/moshiro-ops-helper
install -m 0755 -o root -g root deploy/ops/moshiro-ops-socket.py /usr/local/sbin/moshiro-ops-socket.py
install -m 0644 -o root -g root deploy/ops/moshiro-ops-helper.service /etc/systemd/system/moshiro-ops-helper.service
systemctl daemon-reload
systemctl enable --now moshiro-ops-helper.service
```

并在容器单元或 Compose 中挂载 `/run/moshiro-ops:/run/moshiro-ops`（需确保容器 UID 对 `ops.sock` 有读写权限）。
