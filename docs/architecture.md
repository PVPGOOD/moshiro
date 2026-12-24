# Moshiro 项目设计

Moshiro 测量 VPS 节点之间，以及 VPS 节点与 Backend 之间的 UDP 和 TCP 质量。每条结果按协议、发送端和接收端记录，两个方向可以独立查看。

展示端、管理端和 VPS Agent 各有入口，汇到一个 Go Backend。架构呈倒金字塔，特性放在上层，安全与鲁棒性集中在底层。两套前端独立构建。

```mermaid
flowchart TB
    Display[展示端] -->|展示 API| Features[Go Backend · 成员、节点、测量]
    Admin[管理端] -->|管理 API| Features
    Agents[VPS Agents] -->|WSS 长连接| Features
    Features --> Controls[基础层 · 鉴权、协议、限额、超时、幂等、存储]
```

| 目录 | 技术 | 职责 |
| --- | --- | --- |
| `agent/` | Go | 通过到 Backend 的长连接接收任务，执行直连探测并上报 |
| `backend/` | Go | 管理成员、节点和测量任务，保存结果，并可作为测量端点 |
| `web/display/` | React、TypeScript、Vite | 独立展示应用，查看网络质量与节点状态 |
| `web/admin/` | React、TypeScript、Vite | 独立管理应用，管理成员、节点和测量任务 |

## 双向测量

- **控制面**由 Agent 主动建立到 Backend 的 WSS 长连接，处理心跳、任务下发和结果回传。Web 通过 HTTPS 配置和查询任务。
- **数据面**用独立 TCP/UDP 探测流量。测 Agent A ↔ Agent B 时，两台 VPS 直接通信。测 Agent ↔ Backend 时，Backend 在独立的探测端口参与收发。被选中的节点对可按周期采样。
- **UDP** 用任务 ID、方向和序号识别数据包。接收端在接收窗口内去重并记录乱序。确认发送数与唯一接收数后计算方向丢包率。有回包的探测可测 RTT，接收端另记到达间隔变化。两端时钟同步前，延迟展示使用 RTT。
- **TCP** 由两端分别发起建连，方向对应各自的建连耗时和成功情况。负载吞吐按发送端和接收端单独统计，并以接收侧有效字节数为准。
- 首版探测路径假设 VPS 的探测端口可由对端直接访问。单向不可达时记录方向和失败原因。两端的控制连接状态与路径测量状态分别展示。

登录方案、节点注册、长连接消息和任务状态详见 [Backend 设计](backend.md)。

## 首版边界

`v0.1.0` 提供 Agent 命令行、一个 Backend HTTP 服务、两个独立的 React 入口和发布流程。Agent 和展示端可检查连通性，管理端支持注册、登录、概览、审计和用户角色管理。Agent 调度、UDP/TCP 采集和结果存储按 [Backend 设计](backend.md) 逐步实现。
