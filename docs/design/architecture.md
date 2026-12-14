# 架构

```text
Agent A <---- TCP / QUIC ----> Agent B
   |                             |
   +------------ WSS ------------+
                  |
           Backend.Gateway
                  |
           Backend.Application
             |    |    |
             |    |    +--> 任务编排 --> Agent
             |    +-------> Analysis --> 指标与评分
             +------------> Storage.Sqlite --> SQLite + 原始段文件
                  |
             Backend.Api
                  |
              REST / SSE
                  |
           Web display / admin
```

Agent 直连测量并上报原始块。线路按拨号方向和地址族分开，IPv4 ID 为 `<listener>~<dialer>`，IPv6 加 `~ipv6`。NAT 后的节点可以拨出，仅拨出时可设置 `listen.enabled: false`。

Backend 将原始块追加到段文件，在 SQLite 提交索引后确认上报，按 `chunk_id` 去重。分析层从原始块计算可合并的指标窗口，查询时按服务模型评分；近期数据由内存热层提供。

## 扩展位置

```text
测量
  Catalog/Kinds --> BlockCatalog --> RawChunk
分析
  Operators --> MetricRegistry --> Models
交互
  MethodTable --> Agent / Gateway
  Backend.Api --> OpenAPI --> web/shared/api
```

在 `MoShiro.Protocol` 声明测量与 RPC，在 `MoShiro.Measurement` 实现测量积木。`Fleet` 提供身份、连接、RPC 和状态同步。注册、测量和宿主机更新由不同进程负责。

[线协议](protocol.md) · [项目结构](../dev/project-layout.md) · [安全边界](../security/security.md)
