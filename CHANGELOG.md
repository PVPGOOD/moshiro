# Changelog

本项目遵循 [Semantic Versioning](https://semver.org/)，推送 `vX.Y.Z` 标签后自动构建多平台发行包与容器镜像并发布至 [GitHub Releases](https://github.com/PVPGOOD/moshiro/releases)。

## [Unreleased]

## [v0.7.1] - 2026-12-25

> 本版本收束原生与容器更新状态机，修复 Rootless Podman Quadlet 自动更新权限与卡住问题，补齐 10 分钟超时兜底回退、实时拉取进度、更新日志排查与 MCP 管控能力。

### 新增

- **更新 10 分钟失败兜底与重启自愈（PR #62）**：容器更新重启至新版本后自动结算完成；超过 10 分钟未完成自动取消触发，原生模式安装失败或超时自动回退上一版本。
- **更新日志持久化与 MCP 管控（PR #62）**：合并持久化 Backend 与宿主机容器更新日志（`GET /api/v1/admin/update/logs`）；MCP 补齐 `update_status`、`update_logs`、`update_apply`、`update_cancel` 与 `update_rollback`。
- **Quadlet 实时拉取进度与自动回滚（PR #63）**：宿主机更新入口优先探测 `python3` 通过 PTY 解析镜像层下载字节进度，无 `python3` 自动回落纯 POSIX `sh`；更新前自动备份上一版本镜像标签，异常或超时强制回退。

### 修复

- **修复 Quadlet 写回状态权限拒绝与转义异常（PR #63）**：Rootless Podman 下统一通过 `podman unshare` 原子写回状态与日志，消除 subuid 权限报错与 systemd 单行转义导致的状态文件失效。

### 优化

- **收束更新状态机与管理端交互（PR #62、PR #64）**：统一前后端更新控制器；容器模式支持点击「立即更新」立刻触发、遮罩层展示实时进度与 10 分钟倒计时、随时「取消触发」及展开排查更新日志。

## [v0.7.0] - 2026-12-25

> 本版本重构节点互测为「高频小包 + 周期大包」双轨自驱动框架，精简互测协议为纯传输层 TCP / QUIC / TLS，升级多分辨率存储与脱敏 SSE 实时流，并重构访客端统一时序图表、长尾剖面与管理端双轨配置。

### 新增

- **多分辨率指标存储、SSE 实时流与按天清理（PR #58）**：新增主机遥测与高频小包探测三层多分辨率表（2 小时原始 / 48 小时分钟 / 90 天小时）；新增访客端脱敏 SSE 通道 `/api/v1/display/stream`，实时推送节点遥测与高频小包采样；新增管理端按天指标汇总与清空接口（`metrics_day_deleted` 审计）。
- **Agent 配置驱动双轨探测引擎（PR #59）**：通过 `config.sync` 下发对端凭证与任务清单，Agent 本地自主运行高频小包（TCP / TLS 持久长连接 + `TCP_INFO` 重传增量，QUIC Datagram 回显直测真实丢包与 RTT）与周期大包吞吐测速，支持断网缓冲与频率热调。
- **访客端长尾剖面、左侧视图导航与大包明细分页（PR #60）**：互测链路详情新增左侧「视图分类」导航（趋势总览 / 长尾与传输剖面 / 大包测速明细）、分位分布棒图与传输层参数面板，以及支持 10/20/50 条每页的大包测速明细分页；管理端新增节点采样/批报频率设置、双轨任务编辑与按天指标清理页。

### 优化

- **后端核心存储拆分（PR #58）**：将 `metrics/store.go` 与 `agent/store.go` 拆分为按职责组织的子文件；修正 `docs/deploy.md` 中 Quadlet 用户级 systemd 单元拷贝路径。
- **访客端统一时序图表与分层时间控制（PR #60）**：统一基于 `d3-scale` / `d3-shape` / `d3-array` 数学层重构 `TimeSeriesChart`，支持无数据区灰纹标识、峰值标线、峰值保真抽稀与双行时间刻度；时间控件收束为秒级 / 分钟 / 小时分层滑块与历史日期选择器，接入 SSE 实时流式滚动与卡片数字平滑过渡。

### 移除

- **清理互测 HTTP/1.1、HTTP/2、HTTP/3 冗余代码（PR #58、PR #59、PR #60）**：节点互测收束为纯传输层 `TCP` / `QUIC` / `TLS`（外部站点诊断仍保留 HTTP/1.1/2/3 与 DNS/DoT/DoH），并清理已弃用的旧时间轴与手写图表组件。

## [v0.6.4] - 2026-12-25

> 本版本增强更新源镜像自动兜底与检查更新广播，补齐 Podman Quadlet 定时静默自动更新、秒级触发与状态回传。

### 新增

- **更新源镜像自动兜底（PR #55）**：Backend 与 Agent 更新器支持直连优先，遇到 `EOF` / 连接重置 / 超时 / `429` / `5xx` 时自动切换 `https://gh.qwq.lu/`（覆盖 Release API、`SHA256SUMS` 与安装包下载，可通过 `MOSHIRO_GITHUB_MIRROR` 覆盖或关闭）。
- **Quadlet 自动更新与秒级状态回传（PR #55）**：Podman Quadlet 启用 `AutoUpdate=registry`（文档附每 5 分钟定时器配置），新增 `moshiro-auto-update.path` / `moshiro-auto-update.service` 零特权触发与 `.podman-update-status.json` 状态回传。

### 优化

- **检查更新广播与文案精简（PR #55）**：Backend 点击检查更新发现目标版本时自动广播在线 Agent 执行静默更新（遵循暂停开关）；精简管理端容器更新与 Agent 策略提示文案。

## [v0.6.3] - 2026-12-25

> 本版本修复容器镜像二进制执行权限与双栈 IPv6 网络配置，增强 Tunnel 来源 IP 解析，并补齐流量统计按天分类、分页与清空能力。

### 新增

- **流量统计按天管理与分页（PR #53）**：新增按天汇总（UTC）、按天筛选与分页查询接口及管理端视图，支持按天清空流量统计与请求明细并记录审计日志（`traffic_day_deleted`）。

### 优化

- **敏感接口异常展示（PR #53）**：总览页敏感接口异常卡片改为仅在存在告警时展示，并支持关闭当前批次告警。

### 修复

- **容器启动权限与双栈 IPv6 网络（PR #51）**：为 Backend 与 Agent 容器镜像二进制设置 `0755` 执行权限；为 Podman Quadlet 与 Docker Compose 默认启用 IPv4/IPv6 双栈网络。
- **Tunnel 来源 IP 解析（PR #53）**：默认受信任代理补充容器与内网桥接网段，增加请求头 IP 校验与 IPv4-mapped IPv6 归一化，修复经由代理/Tunnel 转发时来源 IP 识别异常的问题。

## [v0.6.2] - 2026-12-25

> 本版本补齐 Agent 配置下发回执与细粒度更新策略、公网双栈与 QUIC 状态管理概览、自适应高峰快速熔断探测与 WSS 无损压缩，增强多协议路由追踪与 MCP 主动探测，并重构管理端节点分栏配置弹窗与访客页互测时序交互。

### 新增

- **后端节点配置同步闭环、更新策略与运行概览（PR #46）**：新增节点配置版本号与 `config.ack` 回执、双栈独立探测地址（`probe_host_v4` / `probe_host_v6`）、更新检查周期/通道/锁定版本/自定义更新源配置与批量触发更新接口；控制面 WSS 启用 `permessage-deflate` 无损压缩；管理端概览接口新增节点运行概览（公网 IPv4/IPv6、运行 Tag、QUIC 状态与 24h 摘要、配置同步版本），并补充 MCP `agents_overview` 及增强 `agents_trace` / `agents_ping` 双向主动探测。
- **Agent 公网双栈上报、自适应高峰熔断与多协议 Trace（PR #47）**：新增 `4.qwq.lu` / `6.qwq.lu` 缓存探测与网卡回退上报公网双栈地址；互测探测改为零分配不可压缩载荷与自适应滑动窗口（稳定提前收敛省流量，早晚高峰劣化或停滞快速熔断，落实 `max_bandwidth_mb` 限速与 `max_concurrency` 并发上限）；Linux 无 root Trace 支持 ICMP/UDP/TCP 多协议与 ECMP 多路径，补充常见骨干线路 ASN 标签与路由摘要；Windows 自更新重启增加 Job Object 脱离与回退。

### 优化

- **管理端节点运行概览、分栏配置弹窗与双向 Trace 界面（PR #48）**：概览页新增节点运行总览表格与批量检查更新；节点配置与接入弹窗重构为左侧分栏小导航加右侧聚焦表单；节点列表改为零横向滚动条紧凑排版；诊断页支持 Trace 协议选择、骨干线路标签/ECMP 分支展示与对端节点去程+回程双向对比。
- **访客页互测链路左侧协议分类、48h 时间轴与趋势图体验（PR #45）**：`TaskDetailView` 改为左侧协议分类与筛选栏联动布局，默认展示最近 1 小时纯平滑曲线并优化交互摘要；`TimeWindowScrubber` 改为围绕所选日期的 48 小时轨道，标记晚高峰阴影带与无数据时段斜虚线。

### 修复

- **日历弹窗层级遮挡与 IPv6 空数据崩溃（PR #45）**：修复 `backdrop-filter` 层叠上下文导致日历弹窗被下方卡片遮挡的问题，并修复切换无采样数据的 IPv6 协议栈时 `series` / `scatter` 为 `null` 触发的运行时错误。

## [v0.6.1] - 2026-12-24

> 本版本补齐 Agent 安装脚本按平台自动下载与校验流程，并修复 MCP 节点创建与令牌重签接口的源地址透传问题。

### 修复

- **安装脚本按平台自动下载与 SHA-256 校验（PR #43）**：Shell 与 PowerShell 安装脚本在本地未安装 `moshiro-agent` 时，按平台自动下载对应发行包（Linux `.tar.gz`、Windows `.zip`），校验 `SHA256SUMS` 后提取二进制并执行 `-enroll-token` 认领；支持 `MOSHIRO_AGENT_DIR`、`MOSHIRO_CONFIG_DIR` 与 `MOSHIRO_DOWNLOAD_BASE` 环境变量覆盖。
- **MCP 节点安装指令源地址透传（PR #43）**：在 `/api/v1/mcp` 入口将请求 `Origin` 写入上下文，供 `agents_create` 与 `agents_rotate_token` 使用，修复未配置 `admin_origin` 时安装指令回退到默认 `127.0.0.1:8080` 的问题。

## [v0.6.0] - 2026-12-24

> 本版本补齐 Raw TCP / Raw QUIC 双向测量状态机、IPv4/IPv6 严格分栈统计与单节点外网诊断工具集，重构访客页平铺卡片、壁纸下雪外观面板与节点详情双栏布局，并优化 CI 跨平台构建缓存。

### 新增

- **后端双栈指标、Raw TCP/QUIC 与单节点诊断任务（PR #36）**：互测指标库与对比汇总按 IPv4 / IPv6 分栈存储与聚合；新增单节点与跨节点诊断任务及 90 天历史库（HTTP / DNS / DoT / DoH / PMTU / Ping / 路由追踪），补充访客页只读接口与内置 MCP 诊断及路由追踪工具集。
- **Agent 裸 TCP/QUIC 状态机与外网诊断工具（PR #40）**：新增 Raw TCP 与 Raw QUIC（`h3` ALPN + SNI 分发）显式连接状态机及双栈双向探测；实现跨平台 HTTP、DNS、DoT、DoH、PMTU（含 QUIC 1200B 黑洞检测）、Ping（ICMP 及 TCP 回退）与逐跳路由追踪（附 ASN 归属查询）。
- **管理端双栈互测与单节点诊断配置（PR #38）**：互测任务配置与对比视图支持 Raw TCP / Raw QUIC 协议与 IPv4 / IPv6 分栈筛选；新增单节点外网诊断任务管理与结果明细面板。
- **访客页壁纸与下雪控制面板（PR #39）**：迁移 9 组 WebP 压缩壁纸（模糊 / 清晰 / 原图三档）、背景视差晃动与遮罩调节，以及右下角下雪粒子浮动控制面板。

### 优化

- **访客页平铺首页、详情重构与模块拆分（PR #39）**：首页精简为响应式节点卡片平铺并还原清爽低噪卡片质感；重构节点、互测与单测详情页为卡片化页头与双栏工作区；将前端主入口、图表与样式按职责拆分为独立模块。
- **CI 跨平台构建缓存与临时产物清理（PR #35）**：缓存跨平台构建中间件并在发布上传完成后自动清理临时工作流产物。

## [v0.5.0] - 2026-12-24

> 本版本补齐节点主机遥测采集与 90 天指标存储、H1/H2/H3 双向对比测量、Agent 静默/手动自更新，并重构共享白系主题与访客页详情视图。

### 新增

- **后端节点遥测、H1/H2/H3 互测对比与 90 天指标库（PR #30）**：新增独立 SQLite 指标库 `data/metrics.db`（WAL 模式、按小时聚合与 90 天保留），支持主机 CPU / 内存 / 磁盘 / 实时网络速率 / 累计流量 / 进程数 / 运行时间历史与互测时序查询；扩展节点配置下发（监听地址与端口、自动静默更新、展示粒度控制）、手动触发单节点更新指令、`active_days` 有数据日期统计及 MCP 节点工具增强。
- **Agent 主机遥测、H1/H2/H3 双向探测与静默自更新（PR #31）**：新增跨平台主机指标采集（Linux `/proc` 与 Windows 原生 API，含系统版本、启动时间、CPU/RAM/磁盘、实时与累计流量、进程数及 Agent 自身内存）；探测引擎拆分为服务端/客户端并支持 HTTP/1.1、HTTP/2、HTTP/3（QUIC）对比测量与 Linux `TCP_INFO` RTT/重传采集；新增 `agent/internal/selfupdate` 支持定时检查或远程触发 GitHub Release 校验替换与脱离重启。
- **管理端节点配置与互测对比（PR #32）**：管理端节点页新增监听端口、静默更新开关、展示可见性配置与手动更新触发/状态展示，互测任务支持协议模式配置与 H1/H2/H3 结果对比，同时优化登录/注册表单与弹窗细节。
- **访客页节点详情、时序图与高峰聚焦（PR #33）**：新增左侧节点状态栏（OS/发行版矢量图标、资源进度条、总流量、实时速率、运行与开机时间）、按分类切换的单图预览、24 小时至 90 天（1 小时颗粒度）拖动时间轴、有数据日期高亮的日历选择器、早/晚高峰（08:00–12:00 / 18:00–次日 02:00）区间聚焦与折线/点状视图切换。

### 优化

- **共享主题与动效收束（PR #32、PR #33）**：抽离 `web/shared/`（三套白系主题色阶与 `motion/react` 过渡配置）供管理端与访客端按独立构建边界复用，保持访客页静态产物与管理端接口完全隔离。

## [v0.4.0] - 2026-12-24

> 本版本完成 Agent 独立模块拆分、节点管理与互测任务底座、WSS 控制面、TCP/QUIC 探测引擎以及极简访客状态页。

### 新增

- **节点管理与 WSS 控制面（PR #26）**：新增 `backend/internal/agent`（节点预登记、15 分钟一次性短令牌、安装脚本生成、WSS 控制面中心、探测结果幂等落库与 `user_version = 7/8` 迁移）；新增 `/api/v1/agent/*`、`/api/v1/admin/agents*`、`/api/v1/admin/agent-tasks*`、`/api/v1/admin/agent-results` 与脱敏公开 `/api/v1/display/agents`。
- **MCP 节点运维工具（PR #26）**：新增 `agents:read` / `agents:write` 权限及 8 个细粒度工具（`agents_list`、`agents_create`、`agents_update`、`agents_rotate_token`、`agents_tasks_list`、`agents_task_create`、`agents_task_toggle`、`agents_results_list`）。
- **独立 Agent 模块与双规范（PR #27）**：抽离 `agent/` 为独立 Go 模块（`agent/go.mod`），实现认领客户端（`0600` 落盘）、本地只读 REST API（`/healthz`、`/status`、`/config`）、WSS 长连接客户端（上报版本/commit/构建时间/运行环境、心跳与配置同步）以及 TCP + QUIC（`golang.org/x/net/quic`）双向探测引擎；拆分 `docs/backend-agent-api.md` 与 `docs/agent-local-api.md`。
- **管理端 `/agents` 页面（PR #28）**：新增节点管理与互测任务视图，支持预登记生成 `curl` / PowerShell 一键安装指令、单节点配置编辑、重签令牌、删除及节点互测任务 CRUD。
- **访客端节点状态页（PR #29）**：新增极简脱敏节点状态页（紧凑单行汇总条、状态筛选、节点卡片、5 秒自动刷新与白系色阶切换），不暴露任何 IP、端口、凭据或内部信息。

### 优化

- **CI 与发布打包（PR #27）**：GitHub Actions 与发布脚本分别构建与测试 `root/backend` 与独立 `agent/` 两个模块。

## [v0.3.0] - 2026-12-24

> 本版本新增 API Key 与内置 MCP 自动化运维能力，并统一管理端白系主题色阶与共享组件体系。

### 新增

- **API Key 管理（PR #23、PR #25）**：新增 `backend/internal/apikey`（SHA-256 哈希存储、一次性明文展示、过期与吊销、编辑名称与权限）与管理端 `/dev` 密钥管理及左右双栏细粒度权限配置页。
- **内置 MCP 服务（PR #23、PR #25）**：新增 `/api/v1/mcp` Streamable HTTP JSON-RPC 2.0 端点，按 API Key 权限动态过滤暴露 19 个分组工具（安全与风险面、审计分析、更新与回滚、通知联动），支持持久化启停开关 `PATCH /api/v1/admin/mcp/config`。
- **多套亮色白系主题与外观设置（PR #24）**：同步双端 `theme.css`，新增纯净中性白、微冷白、微暖纸白三套色阶，并在 `设置 → 外观` 提供即时切换与本地持久化。
- **管理端共享组件与分页（PR #24）**：抽离 `Badge`、`Card`、`EmptyState`、`Icon`、`MetricSummaryCard`、`PaginationBar`、`SegmentedControl`、`SubNavLayout`；审计页改为 5 列精简表、点击详情弹窗与上一页/下一页游标分页；流量总览 Top 10 API 路径支持 `全部 / 敏感接口 / 异常最多` 分类。

### 优化

- **通知写入收束（PR #23）**：抽出 `applyNotifyUpdate` 统一承载配置校验保存与审计记录，HTTP 与 MCP 通知写工具复用同一入口。
- **布局与交互收束（PR #24）**：桌面端锁定 `100svh` 视口高度并仅右侧内容区滚动；侧边栏改为分组布局与极简图标退出按钮；消除设置页三重嵌套导航；修复窄屏与缩放断点及全局表格样式污染；调淡语义状态色并优化登录/注册页排版。

## [v0.2.0] - 2026-12-23

> 本版本汇总了自 `v0.1.x` 以来的全部基础运维服务、安全风控、流量统计与管理端体验收束。

### 新增

- **OS 原生托管服务（PR #20）**：接入 `kardianos/service`，支持 `moshiro-backend service install / uninstall / start / stop / restart / status`，覆盖 Windows SCM、Linux `systemd` 与 macOS `launchd`（OpenWrt 继续使用 `procd` 模板）。
- **更新前 SQLite 快照备份与回滚（PR #20）**：替换前通过 `VACUUM INTO` 自动生成 `data/moshiro.db.prev`，并在手动回滚与启动防砖守卫触发时同步恢复 `web/admin` 与数据库。
- **流量统计与敏感接口风控（PR #21、PR #22）**：新增独立 `data/traffic.db`（WAL 异步批量写入、30 天自动清理），默认信任回环代理兼容 Cloudflare Tunnel（`CF-Connecting-IP` / `CF-IPCountry`）；管理端新增 `/traffic` 页面（总览、Top 10 API、敏感异常来源详情弹窗、接口与路径、来源与客户端、请求明细）。
- **Webhook 通知与防刷合并（PR #21、PR #22）**：新增 `backend/internal/notify` 与 `/settings#notify-config` / `#notify-events`，兼容通用 HMAC-SHA256 Webhook 与 `ShiroBot.Plugin.Webhook`；推送附带北京时间与生产端审计直链，内置 15 秒合并与 5 分钟累计窗口、一键清空队列，并按后端分组展示订阅事件。
- **管理端导航与设置收束（PR #22）**：主侧边栏精简为 `概览 / 流量 / 审计 / 设置` 4 项，新增内联 Material 图标与展开/收起状态记忆；版本号移至左下角并点击直达 `/settings#version`；`/settings` 统一收束个人资料、用户管理、通知与系统更新。

### 安全

- **单一真源敏感路由与双层鉴权（PR #21）**：`httpx.Policy.Sensitive` 统一驱动流量标记、高频告警与自动审计（`sensitive_request_blocked`）；`StepUp` 强制要求强登录态；更新与回滚等写操作在执行层通过 `requireAdminActor` 二次复核管理员身份。
- **审计增强与日志降噪（PR #21）**：审计表迁移至 `user_version = 4`（补齐 `IP` 与 `UA`），细分 `登录成功` / `登录失败` / `注册成功` / `注册失败` 并下发 `action_tone`；普通请求日志降为 `DEBUG`，运行终端仅输出启动信息与异常。

### 优化

- **限流策略与审计排版（PR #21、PR #22）**：管理端已登录只读 `GET` 接口放宽限流，敏感操作继续严格限流；`/audit` 新增左侧分类、时间范围筛选、`IP`/`UA`/详情列，修复左侧裁切与中文徽章等宽字体问题。
- **自 `v0.1.0` 以来的累计能力**：已包含多架构 Release 与容器镜像发布、跨平台异步下载/断点续传/自动更新（Backend + `web/display` + `web/admin`）、Markdown 双栏更新说明对比以及 Release 自动生成下载直链与变更日志（PR #2–#19）。

## [v0.1.7] - 2026-12-23

### 新增

- **更新说明 Markdown 与双栏对比（PR #18、PR #19）**：后端新增 `previous_release_notes` 与 `changelog_categories`（`code` / `label` / `tone` 单一真源下发）；管理端引入 `react-markdown` 与 `remark-gfm`，宽屏弹窗左右双栏对比上一版本与当前/目标版本日志，分类标签使用后端语义高亮。
- **Release 自动生成下载链接与更新日志（PR #17）**：新增 `.github/scripts/release-notes.sh`，发布标签时自动将平台下载直链、前端与校验文件链接及对应版本 `CHANGELOG.md` 写入 Release 正文。

### 优化

- **文档与硬编码收束（PR #16、PR #19）**：精简 `README.md` 冗余括号并换行 `claim_code` 提示；管理端更新遮罩文案与分类配色选择器全部改为消费后端字段。

## [v0.1.6] - 2026-12-23

### 新增

- **异步下载与安装分离（PR #13、PR #14）**：新增 `POST /api/v1/admin/update/download`；`apply` 与 `resume` 改为后台执行并立即返回状态，管理端拆分为「下载更新」与「立即安装」+「取消」，下载中/暂停/待安装均展示实时进度条。
- **管理端静态产物自动更新（PR #13）**：`package-release.sh` 同步打包 `moshiro-web-admin.tar.gz` 并纳入 `SHA256SUMS`；后端更新器统一替换 `web/display` 与 `web/admin`（支持 `-admin-web-dir` 或自动识别同级 `admin/`）。
- **自动检查更新与完成刷新（PR #14）**：进入、切回或刷新「更新与回滚」（`/about#update`）时自动检查更新；异步更新进入 `succeeded` 后自动保存更新摘要并等待重启刷新到概览页。

### 优化

- **前后端版本区分（PR #14）**：「版本与构建」区分展示后端版本与前端版本。
- **PR 引用规范（PR #15）**：`AGENTS.md` 合并提交 PR 引用改为 GitHub 原生纯文本格式 `PR: <标题> (#编号)`。

## [v0.1.5] - 2026-12-23

### 新增

- **更新覆盖层与更新说明弹窗（PR #12）**：管理端更新进行时弹出置灰遮罩与顶部进度条，完成后自动刷新回到概览；新增更新说明弹窗（版本对比、更新内容、今日不弹出、关闭按钮与轻量烟花），并支持在更新页手动重新打开。
- **静默更新选项（PR #12）**：更新页面支持勾选静默更新，精简展示当前版本与目标版本，移除「查看 Releases」链接。
- **Release 说明透传（PR #11）**：更新状态新增 `release_notes` 字段，从 GitHub Release 正文透传至管理端。

### 修复

- **跨平台脱离重启与日志（PR #11）**：拆分 `restart.go` 为 `restart_windows.go` 与 `restart_other.go`，Windows 使用 `CREATE_NEW_PROCESS_GROUP | DETACHED_PROCESS` 脱离父进程重启，Unix 使用 `Setsid`，并将重启输出记录到程序同目录 `restart.log`。

## [v0.1.4] - 2026-12-23

### 优化

- **状态文案与错误消息单一真源**：系统状态、更新状态、运行方式、环境、角色、审计动作和错误消息全部收束到后端维护并下发（`*_label` 与 `message`），移除 `web/admin` 与 `web/display` 中全部重复硬编码映射表。
- **运行环境说明优化**：将「Go 运行时」更名为「编译版本」并标注 `native`，避免与托管运行时混淆。
- **规范补充**：`AGENTS.md` 新增「状态文案单一真源」约定。

## [v0.1.3] - 2026-12-23

### 新增

- **更新状态机与多线程断点续传下载器**：新增共享 `internal/update` 状态契约（`idle` / `available` / `pending` / `downloading` / `applying` / `running` / `succeeded` / `failed` / `healthy` / `paused` / `cancelled` / `rolling_back`）与 `Advisory` 通知契约；`backend/internal/updater` 支持 4 线程 HTTP Range 分片下载、`.meta.json` 断点续传、分片故障重试、暂停/继续/取消以及 `SHA256SUMS` 校验。
- **跨平台自动重启与防砖回滚守卫**：原生替换后支持 Windows / Linux / macOS 优雅退出与自动拉起，并同步下载替换独立展示端前端资源（`moshiro-web-display.tar.gz`）；新增 `.update-pending.json` Boot-Loop 守卫，连续 3 次启动失败自动回滚 `.prev` 与 `web-display.prev`。
- **多 OS 托管器与环境识别**：扩展 `runtime.go` 支持 `systemd`、`launchd`、`procd`（OpenWrt）、`docker`、`podman` 及 `development` / `production` 环境识别；新增 OpenWrt `deploy/openwrt/moshiro-agent.init` 模板。
- **管理端「关于」页重构与实时进度条**：按左侧子导航拆分为 `VersionSection` 与 `UpdateSection`，支持实时下载进度条、暂停/继续/取消/回滚及 Agent 更新建议暂停/恢复开关。

### 优化

- **Release 产物补齐**：`package-release.sh` 与 CI 同步生成并上传 `SHA256SUMS` 和独立 `moshiro-web-display.tar.gz`。

## [v0.1.2] - 2026-12-23

### 新增

- **构建版本信息与运行环境检测**：新增共享 `internal/buildinfo`（保持 RFC 3339 UTC），在 Backend / Agent 启动日志输出版本标签、短 Commit Hash 与构建时间；新增 `backend/internal/system/runtime.go` 自动识别直接运行、托管运行与容器运行（Docker / Podman）。
- **管理端「关于」页面与版本戳**：新增 `/about` 页面展示版本与构建、运行方式、平台架构、Go 运行时及更新指引；右下角展示精简版本戳（北京时间 + 相对时间）。所有构建与环境信息均仅在管理员登录后由 `/api/v1/admin/healthz` 返回，前端静态包零注入。
- **变更日志与规范**：新增 `CHANGELOG.md`，并在 `AGENTS.md` 补充 Changelog 约定。

### 优化

- **统一原生构建并复用打包容器**：`package` 任务一次性交叉编译原生二进制产物，并同时供 GitHub Release 发行包与多架构 GHCR 容器镜像（`Dockerfile.backend` / `Dockerfile.agent` 直接拷贝现成二进制，无需 QEMU 重编）复用。

## [v0.1.1] - 2026-12-23

### 新增

- **多架构容器发布与部署模板（PR #5）**：新增 Backend / Agent 非 root 多阶段 Dockerfile、Docker Compose 与 Podman Quadlet 模板；推送 `v*` 标签时自动构建并推送 `linux/amd64` 与 `linux/arm64` 镜像至 GHCR；发行包命名收束为固定格式以支持 `releases/latest/download/` 直链。
- **CI 缓存与清理（PR #6）**：为 `go` 与 `package` 任务开启 `setup-go` 缓存（关联 `go.sum`），并将中间构建产物保留期缩短至 1 天。
- **文档与协议（PR #5）**：精简 `README.md`（部署细节拆至 `docs/deploy.md`），新增 Apache License 2.0 `LICENSE`，并补充 `AGENTS.md` 提交前安全自查与合并说明约定。

### 优化

- **前端 CI 收敛（PR #5）**：前端构建仅在 `ubuntu-latest` 执行，Backend Go 保留 Ubuntu 与 Windows 双平台测试。

## [v0.1.0] - 2026-12-23

### 新增

- **系统运维框架与底层 `httpx` 层（PR #2）**：抽离 `backend/internal/system/`（状态机 `initializing` / `healthy`、一次性内存认领码、`OriginGuard` 热更新与本地开发放行）与 `backend/internal/httpx/`（声明式路由策略、按路由/IP 限流、统一 `AppError` 与可插拔 `StepUp` / `Captcha` 钩子），拆解原单文件 `http.go`。
- **会话与成员管理（PR #2）**：基于 SCS 新增 SQLite 持久化会话（支持 14 天记住登录状态）；密码规则调整为至少 8 位且包含字母与数字；支持管理员新增/删除用户、个人资料（用户名/邮箱）修改与修改密码，所有写操作均在单事务内重验权限并记录审计。
- **管理端与展示端体验（PR #4）**：抽出 Material Design 3 语义化主题变量并按职责拆分 CSS（保留 Arc UI 细边框克制风格）；新增两步 `/setup` 初始化向导、`/overview` 系统状态条、登录记住状态、可复用 `Modal` 二级弹窗用户管理及 `/profile` 个人页（左侧子导航）；展示端统一健康状态文案。
