# Agent

统一的 NativeAOT 采集节点，默认同时监听和拨号。只需拨出时，设置 `listen.enabled: false`。

## 注册与运行

优先使用管理端生成的安装命令。手动安装时，准备 `fleet-enroll` 和 `moshiro-agent`，在节点上注册：

```sh
fleet-enroll --server https://panel.example.com --join 'JOIN_TOKEN' --name hk-1 --identity-dir /etc/moshiro
```

在 `/etc/moshiro/agent.json` 中设置 `fleet.server` 与 `fleet.identity_dir`，再启动：

```sh
moshiro-agent --config /etc/moshiro/agent.json
```

本地 `limits` 限制测量预算与目标范围，`reporting.host_stats: false` 关闭资源上报。

[部署](../../docs/ops/deployment.md) · [架构](../../docs/design/architecture.md)
