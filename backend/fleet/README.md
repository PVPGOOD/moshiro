# Fleet

Fleet 提供与产品无关的节点注册、身份、连接、RPC、可靠上报和状态同步。

| 模块 | 职责 |
| --- | --- |
| `Fleet.Identity`、`Fleet.Enrollment.Client` | 节点身份与 `fleet-enroll` 注册流程 |
| `Fleet.Core`、`Fleet.Rpc`、`Fleet.Link` | 基础类型、方法路由、会话与发件箱 |
| `Fleet.Hosting` | 节点配置与进程宿主 |
| `Fleet.Server.*` | 服务端注册、连接、存储与状态接口 |

## RPC

| 方法 | 用途 |
| --- | --- |
| `fleet.challenge` / `fleet.auth` | 节点签名认证 |
| `fleet.hello` / `fleet.heartbeat` / `fleet.stopping` | 能力协商、心跳与停机通知 |
| `fleet.state.sync` | 同步期望状态 |
| `fleet.outbox.ack` | 确认已接收的消息 |
| `fleet.revoked` | 通知节点失效 |
| `fleet.peer.challenge` / `fleet.peer.auth` | 对等会话认证 |

产品通过声明表注册自己的 RPC 方法，借助状态提供者下发配置，通过收件箱接收二进制消息。发件箱提供至少一次投递，收件方按消息 ID 去重。产品负责测量、存储实现和发布。

[MoShiro 线协议](../../docs/design/protocol.md) · [安全边界](../../docs/security/security.md)
