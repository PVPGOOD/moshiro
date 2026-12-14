# 线协议

Agent 通过 WSS 连接 Backend，通过 TLS 建立对等控制会话。任务集和拨号目标由 `fleet.state.sync` 同步。[Fleet](../../backend/fleet/README.md) 定义认证、发件箱和 RPC 信封；`FleetMethodTable` 与 `MoShiroMethodTable` 声明方法方向、类型和角色。

| 方法 | 用途 |
| --- | --- |
| `moshiro.link.retry` | 重试线路连接 |
| `moshiro.dialer.disconnect` | 关闭指定接入会话 |
| `moshiro.test.run` / `moshiro.test.cancel` | 启动或取消测试 |
| `moshiro.logs.fetch` | 读取近期节点日志 |
| `moshiro.trace.run` | 从 Linux Agent 发起路由追踪 |
| `moshiro.test.status` | 上报测试状态 |
| `moshiro.event` / `moshiro.host` | 上报节点事件与主机资源 |
| `moshiro.schedule` | 下发重启计划 |
| `moshiro.update.offer` / `moshiro.update.apply` | 通知发布或请求更新 |
| `moshiro.clock` | 对齐对等会话的单调时钟 |
| `moshiro.test.phase` / `moshiro.test.phase_end` / `moshiro.test.abort` | 编排对等测试阶段 |

| 通道 | 数据 |
| --- | --- |
| `16` | Agent → Backend：自描述的 `RawChunk` |
| `17` | 拨号方 → 监听方：待合并的列块 |

测量使用 QUIC Datagram 或独立的 TCP 数据连接。IPv4 和 IPv6 复用节点身份，各自维护会话与发件箱。修改包布局时升级 `protocol_version`；修改 RawChunk 容器布局时升级 `container_version`。
