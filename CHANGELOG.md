# Changelog

本项目遵循 [Semantic Versioning](https://semver.org/)，推送 `vX.Y.Z` 标签后自动构建发行包并发布至 [GitHub Releases](https://github.com/PVPGOOD/moshiro/releases)。面向用户的简洁更新说明见 [docs/release-notes.md](docs/release-notes.md)。

## [Unreleased]

## [v0.7.25] - 2027-01-03

### 修复

- 原生更新器严格区分纯前端与不完整发行包，缺少目标程序、所需 Web 包或校验清单时阻止安装。Agent 自动检查跳过纯前端版本。
- 完整升级先校验并解压两份 Web 资源，再替换程序。安装失败时不再用备份覆盖仍在写入的数据库，手动回滚清理启动保护标记。
- 管理端与 MCP 检查版本时不再批量触发节点升级。管理端直接展示后端自动更新配置。

## [v0.7.24] - 2027-01-03

### 新增

- 拆分 Backend 和 Agent 默认 GitHub 镜像。数据库升级至版本 17，支持节点覆盖，安装脚本和 WSS 共用镜像选择逻辑。

### 优化

- 移除发布后的临时产物清理任务及其写权限，保留一天自动过期设置。
- 完整发布在 Linux x64 上按六个目标并行交叉编译，与两端 Web 同时构建，再统一汇总校验文件和容器所需的二进制文件。

## [v0.7.23] - 2027-01-03

### 优化

- Agent 按平台裁剪解压代码，限制部分包的函数内联，原生发行包使用最高压缩级别。
- 原生发行包按组件、平台和架构拆分，每包只含一个二进制文件。展示端与管理端各发布一份跨平台静态资源。
- 安装脚本及自更新器按组件选择发行包。旧版原生 Backend 首次跨版本升级需手动替换，节点协议和数据库不变。

## [v0.7.22] - 2027-01-02

### 新增

- Agent 启动时从可执行文件同目录读取可选的 `moshiro-agent.json`。支持管理代理、更新镜像、仓库 API 和本地监听地址，提供 `-check-overrides` 校验和文件权限检查。

### 修复

- 安装脚本持久化 GitHub 镜像启动参数，后台修改或关闭镜像后通过 WSS 同步。Agent 优先走镜像，失败后尝试直连，按接收空闲时间判定超时并显示下载阶段与线路。
- 完整发布说明列出 macOS Agent 的 Apple 芯片与 Intel 下载链接。发布前校验文件摘要，并比对下载链接与实际附件清单。

## [v0.7.21] - 2027-01-02

### 新增

- 管理端按节点配置实时进程查看、脱敏启动参数和历史采集。通过 WSS 按需采样，短时合并并发请求，MCP 共用权限检查。
- 安装命令支持 HTTP 代理，覆盖脚本、安装包、认领和服务管理连接。探测与自更新不使用该代理。

### 优化

- 节点配置版本仅在本机下发设置变化时递增。重复保存或修改地区、展示字段不再下发配置，也不会清除同步错误。修改探测地址只刷新相关发送端的任务。

### 修复

- 重新认领节点时清除旧实例的更新、心跳和配置回执。稳定通道重连时根据实际版本核对更新目标，保留未达目标的失败信息，避免离线节点一直显示更新中。
- 防止旧配置回执覆盖当前状态，避免旧连接误报新安装已就绪。管理端可展开查看更新失败原因，错误消息中的下载地址隐藏路径和查询参数。

## [v0.7.20] - 2027-01-02

### 新增

- 安装命令改用根路径五位随机短码。Shell 与 PowerShell 各有独立链接，共享一次认领机会。后端增加全局和来源限流，隐藏运行日志和流量记录中的安装路径，防止并发重复认领。

### 修复

- Windows 覆盖安装等待计划任务、服务和目标路径的旧进程退出，同目录暂存并原子替换程序。macOS 等待 launchd 卸载旧任务。Linux 和 macOS 在认领失败时还原旧程序，成功后清理本次备份。

## [v0.7.19] - 2027-01-02

### 新增

- Agent 按能力上报磁盘 I/O、TCP 连接数、CPU 温度及平台内存压力，支持 macOS 原生 ICMP、进程 I/O 和 Windows 线程数。两端提供脱敏进程命令摘要、登录与系统事件统计、服务与监听端口变更审计。
- 支持当前用户的 Homebrew 和 WinGet 更新检查与指定包升级。保留本机授权和软件包允许列表。

### 优化

- 心跳复用未变化的能力列表。展示端按能力显示指标，管理端和后端按节点筛选路由追踪协议。

## [v0.7.18] - 2027-01-02

### 新增

- 托管后端每 15 分钟检查正式版，启动保护期结束且确认当前完整发行包后，通过 WSS 向稳定通道节点发送更新指令。支持断线补发、同连接去重和 Agent 独立定时检查。
- 展示端按会话角色显示登录或管理入口，原生托管后端可按需开启正式版自动更新。

- 展示端首页支持直接创建首个管理员。双端口部署下限制公网初始化频率，初始化成功后关闭展示端设置入口。

- Agent 改为命令行启动，节点身份、配置和探测计划由 Backend 下发。支持 systemd、OpenRC、launchd、procd 和 Windows SCM，新增 macOS 双架构 Agent 包。Linux 和 macOS 系统级安装直接使用可执行文件 `/opt/moshiro`，Windows 支持当前用户和全局两种安装范围。

### 移除

- 移除 Agent 本地 JSON 配置、配置写入、热重载和旧认领参数。升级需更换服务启动参数或重新认领节点。

### 优化

- IP 归属库按需打开，ip2asn、RIPE IPmap 和 bgp.tools ASN 目录使用磁盘索引，后台串行限速构建。低内存部署可关闭 IP 归属库。
- 定时诊断按到期时间查询任务 ID，最多同时执行 4 个定时任务。
- 按节点和日期分批归档遥测和进程快照，失败时回滚并继续处理其他批次。限制历史数据解压和 MMDB 解析开销，修复混合查询域名和 IP 时的并发写入问题。
- 新节点健康微基准默认间隔从 60 秒改为 300 秒，已有节点保持原配置。

- Go CI 仅运行 Linux x64 作业，跨平台构建移至发布阶段。

- WSS 改为逐条独立压缩，合并节点上线及地址变更，按任务依赖同步配置并跳过重复内容。
- 合并并发心跳、遥测与探测写入，自身流量按节点和分钟聚合后每 5 秒提交。新节点默认每 10 秒上报遥测，保留已有节点配置。

- WSS 连接建立时发送完整遥测，后续心跳复用未变化的主机信息和批内相同的延迟结果。升级时先更新 Backend。

### 修复

- 无关配置同步不再重置 Agent 的更新计时器。
- 更新目标变化后清除旧下载引用，网页校验信息获取失败时中止替换，按序报告并发下载进度。

- 首次创建管理员前关闭访客数据、实时推送、普通登录及注册，保留状态检查和已配对 Agent 连接。
- 补齐 macOS 处理器、内存、网络、运行时间、进程采集和系统路由追踪。Windows 新增处理器型号、系统版本和虚拟机识别。仅对识别出的虚拟机展示争抢评分。

- 修复单批超过 10 个遥测样本时历史记录被截断、长周期节点被提前判离线，以及指标库写入失败仍返回探测成功回执的问题。

## [v0.7.17] - 2026-12-29

> 本版本补齐互测任务按协议精细开关与诊断任务管理、Agent 本地运维 CLI 与无损热重载、展示端字体/加载态/图表交互优化，以及管理端流量多维筛选清理与 404/登录爆破/脚本扫描三合一自动封禁防护。

### 新增

- **互测任务协议精细控制与 MCP 补全（`backend/internal/agent`、`backend/internal/console/handlers_dev.go`）**：
  - 支持 `tcp_tls`、`tls_quic` 等全部 7 种非空协议子集组合及 `tcp_enabled`/`tls_enabled`/`quic_enabled`、`enable_protocols`/`disable_protocols` 精细变更。
  - 修复 `agents_task_create`、`agents_task_toggle`、`agents_task_delete` 遗漏 `SyncNodes` 的问题，并新增 `agents_diag_task_update` 与 `agents_diag_task_delete`。
- **Agent 本地运维 CLI 与热重载（`agent/cmd/agent`、`agent/internal/control`、`agent/internal/localapi`、`agent/internal/ops`）**：
  - 新增 `health`/`healthy`、`status`、`config`（凭据脱敏）、`reload`、`ssh`/`shell [on|off|status]`、`ops`、`version` 等运维子命令。
  - 支持通过本地 API `POST /reload` 与 Unix `SIGHUP` 无损热重载本地运维开关（不中断长连接），并在 systemd 单元模板中补充 `ExecReload`。
- **流量多维筛选、作用域清理与自动封禁防护（`backend/internal/traffic`、`backend/internal/console`、`web/admin/src/traffic`）**：
  - 统一 `Filter` 贯穿总览、路径、来源客户端、按天汇总与请求明细接口，新增 `method`、`ua`、`request_id`、精确状态码/IP/路径筛选及排序分页。
  - 新增 `POST /api/v1/admin/traffic/delete` 支持 `dry_run` 预览、按条件或按 ID 批量删除并写入审计，同时修复 `DeleteDay`/`PruneDays` 漏清 `traffic_rollup_minutely` 的问题。
  - 内置零依赖三合一自动封禁引擎（默认全部开启，白名单默认放行 `127.0.0.1/32` 与 `::1/128`）：404 洪水封禁、登录与敏感接口爆破封禁（登录成功自动清零计数）、34 条脚本/漏洞扫描特征封禁；管理端新增「IP 封禁」视图与快捷封禁入口。
- **展示端平滑曲线与框选缩放（`web/display/src/charts`）**：
  - 新增不失真双层「平滑曲线」开关（底层淡色保留原始尖峰，上层钳制高斯平滑 + 单调插值）与拖拽时间范围框选缩放、恢复范围操作。

### 优化

- **管理端流量统计布局优化（`web/admin/src/styles`、`web/admin/src/traffic`）**：
  - 放宽宽屏容器上限至 `92rem`，移除卡片内嵌套表格双边框并补齐分页底栏分隔间距。
  - 全局筛选栏移入右侧内容列顶部与子导航对齐；「请求明细」改用紧凑北京时间、单行路径省略与内联敏感审计徽章，消除横向溢出与折行。
- **展示端字体与健康图表可读性（`web/shared/theme.css`、`web/display/src`）**：
  - 统一全站无衬线与中文回退字体栈，清理误用等宽字体的界面元素，优化 2×2 健康/超售卡片对比度与小图坐标轴可读性。

### 修复

- **修复展示端历史接口慢加载误显示「无数据」与空数组崩溃（`web/display/src`、`backend/internal/agent`）**：
  - 后端历史查询空切片统一返回 `[]`，前端 `slice*History` 增加空值保护，修复 `sliceTaskHistory` 读取 `null.filter` 报错。
  - 缓存未命中时立即进入加载态，避免默认实时窗口在请求返回前渲染大面积斜线阴影。
- **修复展示端图表宽屏悬停十字线与浮层偏移**：移除图表固定高度限制导致的 SVG 留白拉伸，改用 `getScreenCTM()` 精确反算悬停坐标。

## [v0.7.16] - 2026-12-27

> 本版本新增跨发行版结构化包管理（`apt`/`apk`/`dnf`/`yum`/`zypper`/`pacman`/`opkg`）、受控 `shell_exec`/`shell_reboot`、rootless `moshiro-ops-helper` 模板与安装探测，以及 90 天分钟级再审计变更/安全/漂移/内核/包版本时间线（共新增 12 个 MCP 工具）。

### 新增

- **独立权限 Scope 与 Agent 本地 opt-in（`backend/internal/apikey`、`agent/internal/enroll`、`agent/internal/control`）**：
  - 新增 `ops:read`、`ops:patch`、`shell:reboot`、`shell:exec`（高危 `shell:*` 默认不纳入 `all` 预设）。
  - Agent 本地 `config.json` 新增 `allow_ops_patch`、`allow_shell_exec`、`allow_shell_reboot`、`ops_helper_path`、`ops_helper_socket`、`ops_allowed_packages` 与 `audit_collect_enabled`，不受服务端 `config.sync` 覆盖。
- **跨发行版包管理与受控执行（`agent/internal/ops`、`backend/internal/agent/ops.go`、`install.go`）**：
  - 内置 `apt` / `apk` / `dnf` / `yum` / `zypper` / `pacman` / `opkg` 适配（参数数组 `exec`、逻辑别名映射如 `openssh`、包名正则校验、`sshd -t` 防失联校验、默认 `dry_run=true`、`pacman` 禁止部分升级）。
  - `shell_exec` 带超时（默认 30s / 上限 300s）与输出脱敏截断保护；`shell_reboot` 强制 `confirm=true` 并延迟重启以先返回响应。
  - 安装脚本自动探测 `system`（root）/ `user`（non-root），提示是否需要 `moshiro-ops-helper`。
- **90 天分钟级再审计存储与统一时间线（`backend/internal/metrics/ops_audit.go`、`backend/internal/console/mcp_remote_ops.go`）**：
  - 新增 `node_ops_events`、`node_auth_minutely`、`node_drift_events`（端口/服务/配置文件 SHA-256 哈希仅存 diff）、`node_kernel_events` 与 `node_pkg_inventory` 五张表（保留 90 天并纳入 `Prune()`）。
  - 新增 12 个 MCP 工具：`ops_capabilities`、`ops_pkg_check`、`ops_pkg_upgrade`、`ops_reboot_status`、`shell_reboot`、`shell_exec`、`ops_history`、`auth_audit_series`、`drift_history`、`kernel_events_history`、`pkg_inventory_history`、`node_audit_timeline`。
- **Rootless Helper 模板（`deploy/ops/`）**：
  - 提供零依赖 POSIX `sh` 版 `moshiro-ops-helper`、`moshiro-agent.sudoers` 示例、rootless 容器 Unix Socket 桥接（`moshiro-ops-socket.py` + `moshiro-ops-helper.service`）及说明文档。

### 修复

- **修复 `metrics.Store.Open()` 立即异步执行 `pruneLoop` 导致的测试竞态**：改为启动后延迟 15s 执行首次后台清理（后续保持每小时一次），消除 `TestSummarizeNodeDayAndListDeleteDays` 等测试偶发失败。

## [v0.7.15] - 2026-12-27

> 本版本补齐健康/超售指标的 1s/3s 实时颗粒度（轻量 `/proc` 指标按秒采集、微基准沿用周期缓存），修复短窗口回退分钟粒度、强行覆盖步长导致误切「无数据」以及零值字段被 `omitempty` 丢弃的问题。

### 新增

- **轻量健康指标 1s/3s 采集与原始表存储（`agent/internal/telemetry`、`backend/internal/metrics`、`backend/internal/agent`）**：
  - 抽取 `sampleHealthProcLocked()` 零写盘读取 PSI、Swap、vmstat 与块设备 diskstats，在 `CollectTick()` / `LastTickBreakdown()` 中随 1s `Tick` 携带并沿用最近一次微基准结果（微基准继续遵守 `health_probe_sec` 默认 60s / 最低 30s）。
  - 新增 `node_health_raw` 表及 `idx_node_health_raw_ts` 索引（随 `RawRetentionSec` 默认 2h 自动清理），新增 `RecordHealthRawBatch()` 与 `QueryHealthHistoryAdaptive()`（`step_sec < 60` 查原始表，无数据时自动回退分钟表并返回实际 `step_sec`）。
  - `TelemetryTick` / `PublicTelemetryTick` 透传实时健康字段，`RecordHeartbeatPayload` 计算逐 tick `oversell_score` 并兼容旧版 Agent（自动沿用心跳 `Telemetry.Health` 数值）；`PublicNodeHistory` 新增 `health_step_sec`。

### 修复

- **修复 2h 预取边界触发分钟级回退（`backend/internal/metrics/telemetry.go`、`web/display/src/historyCache.ts`）**：
  - `QueryTelemetryAdaptive` 增加 `-60` 秒 `RawRetentionSec` 容差缓冲（与 `probe_light.go` 对齐）。
  - `computeFetchRange` 短窗口 `<= 15 分钟` 仅预取 `15 分钟` 保留 1s 原始精度，`<= 118 分钟` 预取 `7080s` 留出安全余量；`sliceNodeHistory` 按 `max(step_sec, health_step_sec, 10)` 保留边界 padding。
- **修复健康/超售「无数据」断点与 0% Steal 整图缺失（`backend/internal/metrics/health.go`、`web/display/src/components/NodeDetailView.tsx`）**：
  - 去掉 `HealthPoint` 连续 `/proc` 字段的 `omitempty`，避免合法的 `0` 值（如 `cpu_steal_avg=0`）从 JSON 中被省略。
  - `NodeDetailView` 信任后端返回的真实 `step_sec` 与 `health_step_sec`（不再在 `<= 5 分钟` 窗口强行覆盖为 `1`/`3`），同步拼接 SSE `recent_ticks` 实时健康样本，并对缺失的连续健康字段兜底按 `0` 显示。

## [v0.7.14] - 2026-12-26

> 本版本新增母鸡资源分配与超售评估、内存与磁盘读写/fsync 延迟指标、秒级 CPU 构成与尖峰/持续高负载/锯齿震荡异常抓拍（zlib 压缩 1s 回放切片保留 90 天），升级访客端「健康/超售」拆分排版与分层预取缓存，并补齐外部 AI 运维所需的 MCP 排查工具与文档收束。

### 新增

- **母鸡超售评估与内存/磁盘延迟采集（`agent/internal/telemetry`、`backend/internal/metrics`）**：
  - Linux 侧零写入采集虚拟化类型、CPU 型号/基础频率、`cpu_steal_pct`、`cpu_iowait_pct`、PSI（CPU/内存/IO）、Swap/缺页速率与根块设备真实读写吞吐/IOPS/`disk_await_ms`/`disk_util_pct`。
  - 跨平台轻量微基准探针（`health_probe_sec`，默认 60s，可设为 0 关闭）：CPU 调度唤醒抖动（中位数/P99）、8 MiB 指针链随机内存延迟、64 KiB 临时文件 4KB 读/写/`fsync` 延迟。
  - 新增 `node_health_samples`（90 天保留）与单一真源超售评分 `EvaluateOversell`（`充裕` / `正常` / `轻微争抢` / `明显超售` 及依据列表），`agent_nodes` 迁移至 `user_version = 15`。
- **秒级 CPU 构成、脱敏进程上下文与异常事件 90 天回放（`agent/internal/telemetry/anomaly.go`、`backend/internal/metrics/anomaly.go`、`telemetry_resolution.go`）**：
  - 1s `Tick` 与 `node_telemetry_raw` 扩展 `user` / `sys` / `softirq` / `iowait` / `steal` 构成；Linux `ProcEntry` 补充脱敏 `cmdline`、`state` 与 `threads`。
  - 内置 120s 环形缓冲区检测单次尖峰、`cpu_sustained_high`（`>=80%` 持续 `30s`）与 `cpu_oscillation`（30s 内 `0↔80` 锯齿起伏 `>=4` 次），触发时抓拍 Top-K 进程并将 1s `raw_ticks` 以 `zlib` 压缩写入 `node_anomaly_events.raw_ticks_blob`（保留 90 天）。
  - 新增 `QueryTelemetryResolution` 支持 `step_sec < 60` 直查原始秒级表（超出 raw 保留期自动降级到分钟级），以及 `SummarizeNodeDay` 按自然日（含 `tz_offset_min`）聚合资源、超售分布、最卡顿 Top-10 分钟与 Top-15 进程。
- **访客端分层预取缓存与「健康/超售」排版（`web/display/`、`web/admin/`）**：
  - 新增 `historyCache.ts` 统一按区间预取并客户端即时切片，消除公网拖动采样窗口与切换标签时的重复等待。
  - 节点卡片增加 CPU 实时迷你折线与对齐的 4 格快捷指标（`Steal` / `调度 P99` / `内存延迟` / `fsync`）；节点详情页「健康/超售」拆分为 `总览`（2×2 网格）/ `CPU 调度` / `内存延迟` / `磁盘 I/O`（含 `await` / `util` 趋势图与最近采样明细表）；管理端补充 `health` 访客展示开关。
- **MCP 排查与对比工具（`backend/internal/console/mcp_telemetry.go`、`mcp_helpers.go`）**：
  - 新增 `agents_host_snapshot`、`agents_health_probe`、`agents_health_history`（支持 `format=compact`）、`agents_days_list`、`agents_day_report`、`agents_anomalies_list`（支持 `include_ticks`）、`agents_root_cause`（自动对齐秒级 CPU 构成 / 90 天 `raw_ticks` 回放 / `self_activity` / 瞬时进程，默认 `compact` 列式返回）、`agents_compare_health` 与 `agents_node_baseline`。
  - `agents_telemetry_history` 放开 `step_sec >= 1` 并支持 `day` 与 `tz_offset_min`；`agents_collect_policy_get/set` 补充 `health_probe_sec`。

### 修复

- **修复 Agent 启动首帧 CPU 100% 假尖峰**：`telemetry.Collector` 增加 `prevCPUAt >= 200ms` 最小计算间隔保护，且 `RecordHello` 不再向 `node_telemetry_raw` 写入未预热首帧，保留完整 1s 颗粒度。
- **修复 `HandleConnect` 将内部 SQL 错误一律回 401**：仅 `ErrUnauthorized` 返回 `401`，其余错误返回 `500`，避免偶发异常误触发 Agent 自动卸载。
- **修复 MCP 紧凑格式漏列与空切片序列化为 `null`**：`compactTelemetryResponse` 补充 CPU `user/sys/softirq/iowait/steal` 列；`agents_anomalies_list` 与 `agents_root_cause` 空切片统一返回 `[]`。

### 文档

- 收束 `README.md`、`docs/architecture.md`、`docs/backend.md`、`docs/agent.md`、`docs/backend-agent-api.md` 与 `docs/agent-local-api.md` 中过时的早期说明，与当前实现对齐。

## [v0.7.13] - 2026-12-26

> 本版本新增分钟级分块列式遥测与进程历史压缩、遗留数据一键迁移 CLI、Moshiro 自身流量计量、Workspace 文件与 IP/ASN 缓存治理、流量分钟聚合与审计噪声折叠，并全面扩展管理端存储页与 MCP 读写运维能力。

### 新增

- **分钟级分块列式遥测与进程历史压缩（`backend/internal/metrics`，PR #88）**：
  - 实现 90 天分钟级分块列式压缩编解码（`codec.go` / `codec_telemetry.go` / `codec_proc.go`），采用 Delta/DoD + 定点数 + 字符串字典 + 稳态去重 + 标准库 `zlib`（预留 `CodecZstd`），配合内存预聚合、`auto_vacuum=INCREMENTAL` 与 `journal_size_limit=4MB` 控制磁盘膨胀。
  - 新增 `telemetry_chunks.go`、`processes.go` 与 `storage.go`，支持按分钟/区间查询并支持紧凑列式返回；新增 `sim_test.go`（`//go:build sim`）用于 30/60 天写入保真与内存基准验证。
- **跨平台 Agent CPU 频率与 Top-K 进程快照采集（`agent/internal/telemetry`，PR #88）**：
  - 支持 Linux / Windows 下采集 CPU 频率（`MHz`）与 Top-K 进程快照（`CPU%`、`RSS`、磁盘 IO，预留网络字段），由后端经 `config.sync` 统一下发采样间隔与开关。
- **遗留数据一键迁移库与 CLI（`backend/internal/migrate`，PR #88）**：
  - 提供幂等迁移引擎与 `moshiro-backend migrate` 子命令，支持 `-dry-run`（严格只读 `mode=ro`）、`-backup=true`（`VACUUM INTO`）、`-vacuum` 与 `-prune-legacy`，降低生产升级风险。
- **Moshiro 自身出入流量计量与配额（`backend/internal/metrics/accounting.go`，PR #88）**：
  - 按 `node_id=0` 统计 Backend HTTP、WSS 原始控制面帧与探测数据面出入流量并支持配额读写。
- **Workspace 文件与 IP/ASN 缓存治理（`backend/internal/asn/sources.go`、`backend/internal/console/storage_files.go`，PR #88）**：
  - 统一识别 7 项托管 IP/ASN 缓存源及数据库、WAL/SHM、备份、`web-overlay/`、`web-staging/`、`.update-*`、日志等工作区文件，标注 `managed` / `legacy` / `unmanaged`，支持主动刷新、安全删除与遗留清理。
- **流量分钟聚合与审计噪声折叠（`backend/internal/traffic/rollup.go`、`backend/internal/console/audit_query.go`，PR #88）**：
  - 新增 `traffic_rollup_minutely`（`WITHOUT ROWID`）折叠 2xx 静态资源与健康检查噪音；审计查询支持噪声折叠并移除 `audit_list` 50 行硬上限，新增分级清理 `audit_prune` 与关联排查能力。
- **MCP 读写运维工具扩展（`backend/internal/console/mcp_*.go`，PR #88）**：
  - 复用既有管理端口 `/api/v1/mcp`（不新增监听端口），新增 3 组 Scope（`telemetry:read/write`、`accounting:read/write`、`storage:read/write`），覆盖遥测/进程历史、`format: "compact"` 列式输出、自身流量计量、磁盘与 Workspace 文件/ASN 缓存治理、流量聚合与联动审计排查（`security_investigate`、`security_suspicious_history`、`traffic_rollup_series`）。
- **管理端「磁盘与存储」页面（`web/admin/src/agents/Storage*.tsx`，PR #88）**：
  - 在「节点」下新增 `#storage` 选项卡，拆分为数据库体积与压缩、IP/ASN 缓存源与 Workspace 文件治理卡片，支持查看真实磁盘占比并执行刷新与清理。

### 修复

- **修复 `DeleteTelemetryRange` 事务内先读后写并显式传播错误（PR #88）**：避免删除已封存分钟数据时读取已被修改的分块导致残留。
- **修复关闭 `Console` 时未等待 ASN 后台刷新退出（PR #88）**：为 `asn.DB` 增加 `sync.WaitGroup` 与 `Wait()`，并在 `Console.Close()` 中等待后台下载完成，避免 Windows 临时文件占用清理失败。

## [v0.7.12] - 2026-12-26

### 新增

- **多源 MMDB 融合（`backend/internal/asn`）**：
  - 抽取零依赖磁盘随机读 MMDB 模块（`mmdb.go`），支持 `zh-CN` 优先地名、`accuracy_radius_km`、`registered_country`、嵌套 ASN、`proxy` 标志与镜像优先下载（Windows 安全原子替换）。
  - 接入 `GeoLite2-City.mmdb` / `GeoLite2-ASN.mmdb` 与 `Merged-IP.mmdb`（`geolite.go`，日更缓存），与 `RIPE IPmap`、`DB-IP City Lite`、`ip2asn`、`RIPEstat` 按置信度（`accuracy_radius <= 100km`）、Anycast `is_cdn` 标志、ASN 注册国一致性与 IPv4/IPv6 覆盖优势分层融合。
  - `LookupResult` 与 Trace 跳点新增可选字段 `accuracy_radius_km`、`region_alt`（按英文城市名去噪，仅保留真实跨国/跨城差异）与 `network_flags`。

### 修复

- **RIPEstat 查询稳定性（`ripestat.go`）**：单次超时调整为 `6s`、批量超时调整为 `9s`，对网络异常 / `5xx` / `429` 增加 1 次重试且不写入负缓存，并将请求取消延后至响应体读取完成。

### 优化

- **整理 HTTP 客户端默认配置**：统一 `agent/` 与 `backend/` 的默认客户端配置并同步开发约定。

## [v0.7.11] - 2026-12-26

### 新增

- **全上游 IP / ASN 富化管线（`backend/internal/asn`）**：
  - 接入 **`RIPEstat IRR/WHOIS`**（`ripestat.go`，免费免 Key、带内存缓存 24h/6h、并发限速、IPv4/IPv6 `route`/`route6` 最长前缀匹配），自动补全未公网广播骨干网（如 `59.43.*`、`218.30.*`）的 ASN、`netname` 与 `org/descr`，且不再强塞 `country: "CN"`。
  - 接入 **`bgp.tools/asns.csv`**（`asndb.go`，日更离线缓存 `data/bgp-tools-asns.csv`，12.3 万全球 ASN），自动补齐官方运营商名（`carrier`）与网络级别（`asn_class`：`T1` / `Carrier` / `Content` / `Eyeball` 等）。
  - 接入 **`DB-IP City Lite`**（`dbip.go`，零依赖磁盘随机读 MMDB、零额外堆内存、月更缓存 `data/dbip-city-lite.mmdb`），在 RIPE IPmap 未命中时补全国内接入段与终端城市，遇到上游识别出的骨干网/海外 PoP 自动跳过。
- **新增 `ip_lookup` 与 `dns_lookup` MCP 工具**：
  - `ip_lookup`（`agents:read`）：支持单个/批量（最多 50 个）IP 或域名并发查询（域名先自动 DNS 解析），返回完整 ASN、`asn_class`、运营商、`netname`、`org` 与地区字段。
  - `dns_lookup`（`agents:read`）：支持单个/批量（最多 30 个）域名或 IP 并发轻量 DNS/rDNS 解析（IP 自动查 `PTR`），支持 `ALL` / `A` / `AAAA` / `CNAME` / `TXT` / `MX` / `NS` / `PTR`。
- **`agents_trace` 返回增强**：单向与双向追踪补充 `target_info`（目标 IP 的统一 ASN / `netname` / 地区结果）。

### 移除

- **移除手工 `curatedOverrides`、`dbipSkipPrefixes` 与 `carrierByASN`**：统一由上游权威数据库驱动。

### 优化

- **明确容器模式更新提示**：细化 `ErrContainerMode` 与 `update_download` MCP 描述，提示完整容器镜像升级需跳过 `update_download` 直接调用 `update_apply`。

## [v0.7.10] - 2026-12-26

### 新增

- **接入 RIPE IPmap 路由器归属地数据源（`backend/internal/asn/ipmap.go`）**：运行时每日自动下载并缓存 `ftp.ripe.net/ripe/ipmap/geolocations-latest`（bzip2 CSV，不入库、零外部依赖，使用 Go 标准库解析与地点字典驻留压缩内存，跳过私网 IP、同 IP 取最高分）；未命中时回退至 `ipmap-api.ripe.net/v1/locate/<IP>`（不带 `client` 参数、并发受限、短超时并带内存正/负缓存），保留 `region_source`（`ripe-ipmap` / `ripe-ipmap-api`）并优先使用 RIPE 的真实 `country`。

### 移除

- **完全移除 `ip2region`**：删除 `backend/internal/asn/ip2region.go`，并从 `go.mod` / `go.sum` 移除 `github.com/lionsoul2014/ip2region` 依赖。

## [v0.7.9] - 2026-12-26

### 新增

- **Backend 轻量离线 ASN 与归属地服务（`backend/internal/asn`）**：内置精选骨干 CIDR 规则（如 `59.43.0.0/16 → AS4809 中国电信 CN2`、`202.97.0.0/16 / 59.38.0.0/15 → AS4134 中国电信 163`、`AS9929`、`AS4837`、`AS58453`、`AS9808`），并支持运行时自动下载缓存 **`iptoasn.com` `ip2asn-combined.tsv.gz`** 与 **`lionsoul2014/ip2region`**（`ip2region_v4.xdb` / `ip2region_v6.xdb`，`gh.qwq.lu` 镜像优先、VectorIndex 低内存加载、不入库）至 `data/` 目录，后台定期热更新。
- **`trace` 统一集中富化**：在 `Hub.RunDiagStream` 自动为每跳（含 ECMP `peers`）补齐 `asn`、`carrier`、`org`、`country`、`asn_source`（`override` / `ip2asn`）以及 `province`、`city`、`isp`、`region_label`。

## [v0.7.8] - 2026-12-26

### 修复

- **移除 `agents_trace` MCP 预生成摘要**：单向与双向追踪返回前删除 `summary` 与 `as_path`，保留完整原始逐跳数据（含缺 ASN 的 `59.43.x.x` CN2 跳点），避免漏报线路归属。
- **统一双向 `trace` 默认协议**：`RunBidirectionalDiag` 在 `kind == "trace"` 且协议未指定或为 `auto` 时统一使用 `udp`，避免两端分别采用 `icmp` / `udp` 造成对比失真。
- **补齐 `agents_update` 改名参数**：新增可选 `name` 参数并复用 `UpdateNode` 校验与更新逻辑。

### 优化

- **`agents_list` 默认返回精简摘要**：默认仅返回节点关键状态、IP、版本与同步字段，减小 MCP 返回体积；需要完整对象时传 `full=true` 或 `include_ticks=true`。

## [v0.7.7] - 2026-12-26

> 本版本全面打磨 MCP 工具（默认紧凑 JSONL 与完整 CRUD）、补齐 Agent 安装进度与无残留卸载状态机，并为即时诊断引入实时 SSE 流式回传与长超时保护。

### 新增

- **即时诊断实时 SSE 流**：Agent 在 Trace / Ping 执行期间经 WSS 实时上报 `diag.event`（逐跳 / 逐包），Backend 新增管理员鉴权的 `POST /api/v1/admin/agent-diag/stream`，管理端「单测与诊断」实时展示探测过程与「停止」按钮。
- **Agent 安装进度上报状态机**：`agent_nodes`（migration `v13`）新增 `install_step`、`install_progress`、`install_message`、`install_error`、`install_deadline_at` 与独立的 `install_report_hash`；新增 `POST /api/v1/agent/install/{token}/status`（仅管理端口暴露，与一次性认领令牌隔离），支持 `preflight` / `downloading` / `installing` / `enrolling` / `starting` / `healthy` / `env_error` / `rolled_back` / `failed` / `timeout`（15 分钟超时兜底）并在 MCP 中直接可见。
- **Agent 主动与被动无残留卸载**：新增 `agent/internal/uninstall` 统一清理包与 `moshiro-agent uninstall` 子命令；Backend 新增 `POST /api/v1/admin/agents/{id}/uninstall` 与 MCP `agents_uninstall`（进入 `uninstalling`、立即吊销凭据返回 `HTTP 410`、下发远程卸载并在 2 分钟超时后自动清理）；Agent 收到 `410` 或连续 2 次 `401` 时自动执行无残留自清理退出，避免僵尸节点与二次部署残留冲突。
- **MCP 工具补齐与 JSONL 输出**：MCP 工具默认返回紧凑 JSONL（列表逐行 JSON、单对象单行，支持 `format: "json"` 美化）；剥离前端专用字典与 `recent_ticks` 冗余；新增 `agents_delete`、`agents_uninstall`、`agents_task_update`、`agents_task_delete`；`agents_task_create` 透传 `ip_family` / `light_enabled` / `bulk_enabled`；`agents_results_list` 支持 `attempt_id` 过滤，`agents_list` / `agents_overview` 支持 `name` 过滤，`update_logs` 支持 `level` 过滤。

### 优化

- **Quadlet 更新日志实时刷盘**：`moshiro-auto-update.py` 在 `WARN` / `ERROR` 时立刻刷盘、`INFO` 每 2 秒节流刷盘至 `.podman-update.log`，排查拉取重试与镜像切换无需再单独查 `journalctl`。

### 修复

- **修复管理端即时诊断 8 秒超时误报「连接失败」**：`web/admin/src/api.ts` 支持按接口配置 `timeoutMs`（即时诊断与单测运行提升至 `65s`，`checkUpdate` 提升至 `35s`），并区分 `TimeoutError` / `AbortError` 明确提示「请求超时，请稍后重试。」。

## [v0.7.6] - 2026-12-26

> 本版本将容器拉取默认策略调整为加速镜像优先（`docker.qwq.lu`），并修复更新检查取消误报失败、更新说明空白、前端版本硬编码与镜像配置表单样式问题。

### 优化

- **容器拉取默认切换为镜像优先（PR #77）**：Backend 与 Quadlet 更新脚本默认拉取策略由 `auto` 调整为 `mirror`（`docker.qwq.lu` 优先 + 直连兜底），规避 `ghcr.io` 频繁 `EOF` 导致的无效等待；管理端「更新源与镜像加速」表单补齐统一间距、边框与焦点样式。

### 修复

- **修复更新检查取消误报失败与更新说明空白（PR #77）**：`updater.Service.Check` 脱离请求取消信号（`context.WithoutCancel` + 30s 超时）并忽略 `context.Canceled` 避免误置 `failed`；新增 `.update-release-notes.json` 持久化重启后即时回填，前端弹窗在空/占位文案时自动补拉真实更新说明。
- **修复「版本与环境」前端版本固定显示 `v0.1.0`（PR #77）**：`VersionSection` 改为从后端单一真源动态读取 `update.web_version || build.version`。

## [v0.7.5] - 2026-12-26

> 本版本将 Linux 一键安装脚本收束为幂等四阶段状态机并支持失败自动回滚，同时修复容器 Agent 运行模式识别与更新状态归位问题。

### 优化

- **Agent 一键安装脚本幂等状态机（PR #75）**：收束为「探测与环境检查 → 下载与原子替换（含 `.bak` 备份）→ 认领配置 → `systemd` 服务与启动自检（失败自动回滚）」四阶段流水线，支持检测已有旧版本自动升级及残留进程提示；`moshiro-agent` 新增 `-version` 参数。

### 修复

- **容器 Agent 运行模式识别与更新状态归位（PR #75）**：Agent 补齐 `/run/.containerenv` 与 `container` 环境变量检测，容器模式跳过原生二进制自更新并回传 `up_to_date`；Backend `TriggerUpdateAll` 跳过容器节点，并在 `RecordHello` 收到匹配版本或容器节点回报时自动清理陈旧 `failed` / 进行中状态。

## [v0.7.4] - 2026-12-26

> 本版本将 Agent 安装、认领与 WSS 配置下发收束至管理端口以收窄访客入口暴露面，并全面升级 Linux / Windows 一键安装脚本与 systemd 自更新兼容性。

### 安全

- **Agent 接入与配置下发收束至管理端口（PR #73）**：双端口模式下 `/api/v1/agent/*` 由访客端口移至管理端口（`-admin-listen`），访客端口同步屏蔽该前缀（返回 404）；管理端与 MCP 签发的安装指令统一使用管理后端域名，并支持通过 `MOSHIRO_AGENT_ORIGIN` 环境变量显式覆盖。

### 优化

- **一键安装脚本体验升级（PR #73）**：自动区分 root 与非 root 安装目录（`/usr/local/bin` + `/etc/moshiro` 或 `~/.local/bin` + `~/.config/moshiro`）；复用后端配置的 GitHub 镜像（默认 `gh.qwq.lu`）做下载兜底；解压前检索压缩包条目消除 `tar` 假报错；自动注册并启动 `systemd` 服务（用户模式尝试开启 linger），并检测 `firewalld` / `ufw` 提示放行探测端口。

### 修复

- **Agent 自更新兼容 systemd 托管模式（PR #73）**：处于 `systemd`（`INVOCATION_ID`）或 `MOSHIRO_SUPERVISED=1` 环境下完成自更新后直接退出交由守护进程拉起，避免产生双进程竞争。

## [v0.7.3] - 2026-12-25

> 本版本新增容器镜像 `docker.qwq.lu` 与 GitHub 镜像 `gh.qwq.lu` 可配置加速兜底（同时覆盖 Backend 与 Agent），并优化管理端缓存旧前端自动刷新、宽屏「更新说明」弹窗与烟花动效。

### 新增

- **容器与 GitHub 更新镜像加速配置（PR #70、PR #71）**：新增 `POST /api/v1/admin/update/container-policy`、MCP `update_container_policy` 与管理端「更新源与镜像加速」配置表单；支持 `auto`（直连优先 + 镜像兜底）、`mirror`（镜像优先 + 直连兜底）与 `direct`（仅直连）三种容器拉取策略，同时覆盖 `moshiro-backend` 与 `moshiro-agent`，Quadlet 脚本拉取镜像源后自动 tag 回官方镜像名，Compose 模板支持 `MOSHIRO_IMAGE_PREFIX`。
- **浏览器缓存旧前端自动检测与刷新弹出更新说明（PR #70、PR #71）**：`index.html` 响应强化为 `Cache-Control: no-store, no-cache, must-revalidate`，`/api/v1/admin/healthz` 透传 `web_version`；管理端在页面聚焦、切回与定时检查时对比服务端版本，发现已升级时自动拉取更新说明、刷新加载新版资源并弹出提示。

### 优化

- **宽屏「更新说明」弹窗与打开即放烟花（PR #71）**：升级 `UpdateNoticeModal` 为宽屏单栏舒适排版并优化摘要卡片与分类列表层级，打开弹窗（自动弹出或手动点击）即触发多层烟花庆祝动画。

## [v0.7.2] - 2026-12-25

> 本版本实现访客端与管理端原生双端口隔离、双端前端静态资源统一热更新与回滚、CI 路径分流与统一标签按需发版，并建立面向用户与面向开发者的双轨日志体系。

### 新增

- **原生双端口访客/管理隔离与统一容器交付（PR #66）**：`moshiro-backend` 新增 `-admin-listen` 独立管理端口，访客端口自动拦截 `/api/v1/admin/*` 与 `/api/v1/mcp`（返回 404），管理端口原生支持 SPA 回落并可直接对接 Cloudflare Tunnel 分域名；`Dockerfile.backend`、Quadlet 与 Compose 模板同步内置双端静态产物并暴露 `8080` / `8081`。
- **双端前端静态资源统一热更新（PR #67）**：新增 `data/web/{display,admin}` 热覆盖目录与 `.version.json` 版本清单；纯前端 Release 自动识别为 `UpdateScope=web`，原生与容器模式均支持后端下载校验 `SHA256SUMS`、原子替换双端目录、免重启生效与一键回滚，后端升级时自动清理旧覆盖目录。
- **双轨日志体系与 CI 自动校验（PR #68）**：拆分为面向用户的 `docs/release-notes.md` 与面向开发者的 `CHANGELOG.md`（历史次版本按文件归档至 `docs/changelog/`）；新增 `.github/scripts/check-changelog.sh` 在 CI 与发版阶段自动校验双轨日志。

### 优化

- **管理端更新说明弹窗与庆祝动效修复（PR #67）**：单栏聚焦展示后端提纯后的用户向更新说明（剥离下载链接与 PR 编号），精简顶部版本胶囊；通过本地版本感知与高层级 `confetti`（`zIndex: 9999`）修复更新刷新后庆祝动效不触发问题，同时修复容器 Watchdog 定时器时钟竞态。
- **CI 路径分流与统一 `vX.Y.Z` 智能发版（PR #68）**：移除 `pull_request` 的 `edited` 触发并启用非 tag `concurrency` 并发取消；按改动路径精准触发 Go / Web 检查，纯前端标签发布仅打包上传双端前端压缩包与 `SHA256SUMS`，跳过冗余 Go 编译与镜像构建。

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

## 历史版本归档

更早次版本的开发者详细变更已按次版本归档至 `docs/changelog/`：

- [v0.6.x 归档（v0.6.0 – v0.6.4）](docs/changelog/v0.6.md)
- [v0.5.x 归档（v0.5.0）](docs/changelog/v0.5.md)
- [v0.4.x 归档（v0.4.0）](docs/changelog/v0.4.md)
- [v0.3.x 归档（v0.3.0）](docs/changelog/v0.3.md)
- [v0.1.x – v0.2.x 归档（v0.1.0 – v0.2.0）](docs/changelog/v0.1-v0.2.md)
