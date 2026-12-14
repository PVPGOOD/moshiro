namespace MoShiro.Backend.Api;

/// <summary>IPv6 诊断只含配置与网络状态，不包含任一种 IP 地址。</summary>
public sealed record AgentIpv6Dto(string AgentId, string Name, bool Online, Ipv6DiagnosticDto Ipv6);

/// <summary>汇总：整个时间段由累加器精确合并得出的值（不是各点的平均）。</summary>
public sealed record SummaryDto(IReadOnlyDictionary<string, double?> Metrics, IReadOnlyDictionary<string, long> Samples, double Coverage);

public sealed record EdgePartialDto(bool First, bool Last);

public sealed record GapDto(DateTimeOffset From, DateTimeOffset To, string Reason);

public sealed record AuditDto(long Id, DateTimeOffset At, string Actor, string Method, string Action, string? Target, string? Detail, string? Remote, bool Success);

public sealed record EventDto(long Id, string? AgentId, string Kind, DateTimeOffset At, string? Detail);

public sealed record TestSummaryDto(string Id, string Plan, string Status, DateTimeOffset RequestedAt, DateTimeOffset? FinishedAt);

public sealed record OverviewLineDto(
    string Id,
    string AgentId,
    string DialerId,
    string DialerName,
    string Name,
    IReadOnlyList<string> Labels,
    bool Online,
    bool DialerConnected,
    int EndpointChanges,
    SummaryDto Summary,
    TestSummaryDto? LastTest,
    string IpVersion = "ipv4",
    QuicLineHealthDto? QuicHealth = null);

/// <summary>Latest QUIC data-channel health reported by the dialing node, plus the control-layer state it runs on; cumulative counters reset when that node restarts.</summary>
public sealed record QuicLineHealthDto(
    bool Connected,
    long HandshakeAttempts,
    long HandshakeSuccesses,
    long HandshakeFailures,
    long HandshakeTimeouts,
    double? HandshakeSuccessRate,
    double? HandshakeFailureRate,
    double? HandshakeTimeoutRate,
    double? HandshakeP95Ms,
    long HandshakeSampleCount,
    double? TransportPacketLossRate,
    ulong? TransportPacketsSent,
    uint? TransportCongestionEvents,
    uint? TransportEcnCongestionEvents,
    ushort? PathMtu,
    DateTimeOffset At,
    string State = "connecting",
    int RetryAttempt = 0,
    long? RetryInMs = null,
    string ControlState = "dialing",
    DateTimeOffset? ControlDownSince = null);

public sealed record OverviewDto(string Range, DateTimeOffset From, DateTimeOffset To, string Step, string Source, bool Degraded, IReadOnlyList<OverviewLineDto> Lines);

/// <summary>列式响应：时间轴 <c>t</c>（Unix 毫秒）只出现一次，<c>values</c> 里每个数组的长度都与 <c>t</c> 相同；没有数据的桶是 null。</summary>
public sealed record SeriesDto(
    string LineId,
    string AgentId,
    string DialerId,
    DateTimeOffset From,
    DateTimeOffset To,
    string Step,
    string Source,
    bool Live,
    bool Degraded,
    IReadOnlyList<long> T,
    IReadOnlyDictionary<string, double?[]> Values,
    SummaryDto Summary,
    EdgePartialDto EdgePartial,
    IReadOnlyList<GapDto> Gaps,
    IReadOnlyList<EventDto> Events,
    IReadOnlyDictionary<string, string> Versions,
    string IpVersion = "ipv4");

public sealed record CompareDto(
    string Metric,
    DateTimeOffset From,
    DateTimeOffset To,
    string Step,
    string Source,
    bool Degraded,
    IReadOnlyList<long> T,
    IReadOnlyDictionary<string, double?[]> Values,
    IReadOnlyDictionary<string, double?> Summary);

public sealed record DistributionBucketDto(double Le, long Count);

public sealed record DistributionDto(string Metric, string Unit, IReadOnlyList<DistributionBucketDto> Buckets, double? P50, double? P95, double? P99, long Count);

public sealed record HeatmapDto(
    string Metric,
    string Step,
    string Source,
    bool Degraded,
    IReadOnlyList<long> T,
    IReadOnlyList<double> Edges,
    IReadOnlyList<IReadOnlyList<long>> Counts);

/// <summary>一条线路 = 一对（监听方，拨号方）；<c>agent_id</c> 是监听方，<c>id</c> 是 <c>&lt;agent_id&gt;~&lt;dialer_id&gt;</c>。</summary>
public sealed record LineDto(
    string Id,
    string AgentId,
    string DialerId,
    string DialerName,
    string Name,
    IReadOnlyList<string> Labels,
    bool Online,
    bool DialerConnected,
    DateTimeOffset? DataSince,
    IReadOnlyList<string> Kinds,
    TestSummaryDto? LastTest,
    string IpVersion = "ipv4",
    bool Ipv6Available = false,
    QuicLineHealthDto? QuicHealth = null);

public sealed record DimensionDto(string Id, string Label, double Weight, double? Value, double? Score);

public sealed record ScoreDto(double? Score, int Version, bool Estimated, IReadOnlyList<DimensionDto> Dimensions, IReadOnlyList<string> Caveats);

public sealed record TestStepDto(int Index, double TargetMbps, double LossPct, double? JitterP95Ms, double DeliveredMbps);

public sealed record TestResultDto(
    IReadOnlyDictionary<string, double> Metrics,
    IReadOnlyDictionary<string, ScoreDto> Scores,
    IReadOnlyDictionary<string, double?[]> Series,
    IReadOnlyList<TestStepDto> Steps,
    IReadOnlyList<string> Caveats);

public sealed record TestDto(
    string Id,
    string AgentId,
    string DialerId,
    string Plan,
    IReadOnlyList<string> Phases,
    string Status,
    int? Phase,
    string? ErrorCode,
    string Trigger,
    DateTimeOffset RequestedAt,
    DateTimeOffset? StartedAt,
    DateTimeOffset? FinishedAt,
    TestResultDto? Result,
    string IpVersion = "ipv4");

// ── 目录（由代码注册表生成） ──────────────────────────────────────────

public sealed record ParamDto(string Name, string Type, System.Text.Json.JsonElement Default, double? Min, double? Max, string? Unit, IReadOnlyList<string>? Values, string Description);

public sealed record BlocksDto(string Transport, string Pacer, string Payload, string Behavior, IReadOnlyList<string> Samplers);

public sealed record ColumnDto(string Name, string Type, string Encoding, bool Nullable, string? Role);

public sealed record StreamDto(string Name, IReadOnlyList<ColumnDto> Columns);

public sealed record KindDto(string Id, string Title, string Description, IReadOnlyList<string> Scopes, BlocksDto Blocks, IReadOnlyList<ParamDto> Params, IReadOnlyList<StreamDto> Streams);

public sealed record PhaseDto(string Kind, int DurationS, System.Text.Json.JsonElement Params);

public sealed record PlanDto(string Id, string Title, string Description, IReadOnlyList<PhaseDto> Phases);

public sealed record MetricDto(
    string Id,
    string DefinitionId,
    string Accumulator,
    string Stat,
    string Label,
    string Description,
    string Unit,
    string Better,
    double? Good,
    double? Poor,
    string Version,
    IReadOnlyList<string> From);

public sealed record PresetDto(string Id, string Label, IReadOnlyList<string> Metrics);

public sealed record ModelDto(string Id, string Title, int Version, IReadOnlyList<string> Needs);

public sealed record LiveNodeDto(string Kind, string Id, bool Online, DateTimeOffset At);

public sealed record LiveTestDto(string TestId, string Status, int? Phase, int Phases);

/// <summary>
/// 主机资源占用（展示页能拿到的全部内容）：只有汇总的数字，<b>没有 CPU 型号、主机名、网卡名，也没有任何 IP 地址</b>。
/// 这些字段 Agent 根本不采集，所以即使这里写漏了也泄漏不出去。
/// </summary>
public sealed record HostDto(
    double? CpuPercent,
    long? MemUsed,
    long? MemTotal,
    long? DiskUsed,
    long? DiskTotal,
    long? NetRxTotal,
    long? NetTxTotal,
    long? NetRxBps,
    long? NetTxBps,
    long? NetLinkMbps,
    long? UptimeSeconds,
    DateTimeOffset At);

/// <summary>一个节点的最新主机状态；<c>stale</c> 表示超过 15 秒没有更新（离线，或者节点关闭了上报）。</summary>
/// <summary>节点的展示信息：只有系统、架构、国家代码、运营商，没有任何地址；站点打开「显示构建信息」之后还有版本和 tag。</summary>
public sealed record NodeInfoDto(string Id, string? Os, string? OsName, string? Arch, string? Country, string? IspKey, string? IspName, string? Version = null, string? Tag = null, bool IspManual = false);

/// <summary>一个程序的构建信息：版本、tag、提交（短）和构建时间（UTC，ISO 8601）。没设置的是 <c>null</c>。</summary>
public sealed record BuildDto(string Version, string? Tag, string? Commit, string? BuiltAt);

/// <summary>公开的「关于」：站点没有打开「显示构建信息」时只有 <c>show_build: false</c>。</summary>
public sealed record AboutDto(bool ShowBuild, BuildDto? Backend);

public sealed record HostItemDto(string Id, string Name, bool Online, bool Stale, DateTimeOffset? LastSeenAt, HostDto? Host);

public sealed record LiveHostDto(string Id, bool Online, HostDto Host);

/// <summary>主机资源占用的历史（列式，按步长取平均）。</summary>
public sealed record HostSeriesDto(string Id, DateTimeOffset From, DateTimeOffset To, string Step, IReadOnlyList<long> T, IReadOnlyDictionary<string, double?[]> Values);

/// <summary>
/// 一个 Agent 上的一个单个 Agent 任务：它测的目标、现在的状态和最近一段时间的时序。
/// <c>status</c>：<c>running</c> 有最近的数据；<c>waiting</c> 任务已下发、还没有数据；<c>stale</c> 有过数据但最近没有；
/// <c>rejected</c> Agent 本机拒绝执行（<c>reason</c> 是原因）；<c>offline</c> Agent 不在线。
/// </summary>
public sealed record TargetDto(
    string TaskId,
    string AgentId,
    string AgentName,
    string Kind,
    string Target,
    string Status,
    string? Reason,
    DateTimeOffset? LastSample,
    DateTimeOffset From,
    DateTimeOffset To,
    string Step,
    IReadOnlyList<long> T,
    IReadOnlyDictionary<string, double?[]> Values,
    SummaryDto Summary);

/// <summary>一个时间桶里一种采集方法的自适应探测频率：各状态的秒数、时间加权的平均频率（Hz，不知道时为 null）、状态变化次数、变化时的最大丢包率（%）。</summary>
public sealed record AdaptiveBucketDto(DateTimeOffset Start, double QuietSeconds, double WatchSeconds, double ActiveSeconds, double DeadSeconds, double? AverageHz, int Changes, double MaxLossPct);

public sealed record AdaptiveKindDto(string Kind, IReadOnlyList<AdaptiveBucketDto> Buckets);

/// <summary>自适应探测频率的一次状态变化：从哪个状态到哪个状态、之后的频率、原因，以及当时的丢包率和包数。</summary>
public sealed record AdaptiveChangeDto(DateTimeOffset At, string Kind, string From, string To, double Hz, string Reason, double LossPct, int Sent, int Lost);

public sealed record AdaptiveDto(string LineId, DateTimeOffset From, DateTimeOffset To, string Step, IReadOnlyList<AdaptiveKindDto> Kinds, IReadOnlyList<AdaptiveChangeDto> Changes);

/// <summary>trace 的一跳：跳数、时延、丢包和线路分类。</summary>
public sealed record RouteHopDto(
    int Ttl, IReadOnlyList<double> RttMs, int Lost, string? Line);

/// <summary>一次 trace：<c>line</c> 是代表性的线路分类，<c>final_rtt_ms</c> 是最后一个有应答的跳的时延。</summary>
public sealed record RouteDto(
    bool Reached, string? Line, string? LineName, double? FinalRttMs, long ElapsedMs, IReadOnlyList<RouteHopDto> Hops);

/// <summary>线路自动 trace 记录的摘要（列表）。<c>direction</c>：<c>fwd</c> 拨号方到监听方，<c>rev</c> 回程；<c>source</c>：<c>peak</c>、<c>baseline</c>、<c>quality</c>。</summary>
public sealed record TraceSummaryDto(
    long Id, DateTimeOffset At, string IpVersion, string Direction, string Source, bool Reached, string? RouteKey, string? Line, string? LineName, double? FinalRttMs);

public sealed record TraceDto(TraceSummaryDto Summary, IReadOnlyList<RouteHopDto> Hops);

/// <summary>手动 trace 的任务：<c>state</c> 是 queued、running、done、failed；done 时 <c>route</c> 有结果，failed 时 <c>error</c> 是原因。</summary>
public sealed record TraceJobDto(string Id, string State, string AgentId, RouteDto? Route, string? Error);

public sealed record TraceRequest(string? AgentId, string? Target);
