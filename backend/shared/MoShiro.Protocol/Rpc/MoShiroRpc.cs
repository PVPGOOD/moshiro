using System.Text.Json;
using System.Text.Json.Serialization;
using Fleet.Core;

namespace MoShiro.Protocol;

/// <summary>moshiro.* 方法名。新增方法 = 在这里定义名称和 params/result，再在组装处加一行 <c>.On(...)</c>。</summary>
public static class MoShiroMethods
{
    public const string TestRun = "moshiro.test.run";
    public const string TestCancel = "moshiro.test.cancel";
    public const string ProbeDisconnect = "moshiro.probe.disconnect";
    public const string ProbeLinkRetry = "moshiro.probe.link_retry";
    public const string TestStatus = "moshiro.test.status";
    public const string Event = "moshiro.event";
    public const string Host = "moshiro.host";
    public const string UpdateOffer = "moshiro.update.offer";
    public const string UpdateApply = "moshiro.update.apply";
    public const string Schedule = "moshiro.schedule";

    // Probe ↔ Agent（点对点会话）
    public const string Clock = "moshiro.clock";
    public const string TestPhase = "moshiro.test.phase";
    public const string TestPhaseEnd = "moshiro.test.phase_end";
    public const string TestAbort = "moshiro.test.abort";
}

public static class AgentEventKinds
{
    public const string ProbeConnected = "probe_connected";
    public const string ProbeDisconnected = "probe_disconnected";
    public const string EndpointChanged = "endpoint_changed";
    public const string SessionRejected = "session_rejected";
    public const string ClockStep = "clock_step";
    public const string Gap = "gap";
    public const string CpuSaturated = "cpu_saturated";

    public static readonly IReadOnlyList<string> All =
        [ProbeConnected, ProbeDisconnected, EndpointChanged, SessionRejected, ClockStep, Gap, CpuSaturated];
}

public static class TestStatuses
{
    public const string Queued = "queued";
    public const string Running = "running";
    public const string PhaseDone = "phase_done";
    public const string Succeeded = "succeeded";
    public const string Failed = "failed";
    public const string Aborted = "aborted";
}

public sealed class TestPhase
{
    [JsonPropertyName("kind")]
    public string Kind { get; set; } = "";

    [JsonPropertyName("params")]
    public Dictionary<string, JsonElement> Params { get; set; } = [];

    [JsonPropertyName("duration_s")]
    public int DurationSeconds { get; set; }
}

public sealed class TestRunParams
{
    [JsonPropertyName("ip_version")]
    public string IpVersion { get; set; } = IpVersions.V4;

    [JsonPropertyName("test_id")]
    public TestId TestId { get; set; }

    /// <summary>在哪个 Probe 上运行：必须是当前连着这个 Agent 的 Probe。</summary>
    [JsonPropertyName("probe_id")]
    public ProbeId ProbeId { get; set; }

    [JsonPropertyName("plan")]
    public string Plan { get; set; } = "";

    [JsonPropertyName("phases")]
    public List<TestPhase> Phases { get; set; } = [];
}

public sealed class TestRunResult
{
    [JsonPropertyName("accepted")]
    public bool Accepted { get; set; }
}

public sealed class TestCancelParams
{
    [JsonPropertyName("test_id")]
    public TestId TestId { get; set; }
}

/// <summary>Backend → Agent：断开某个 Probe 的会话（Probe 会按退避重连，除非它已经被吊销）。</summary>
public sealed class ProbeDisconnectParams
{
    [JsonPropertyName("probe_id")]
    public ProbeId ProbeId { get; set; }
}

/// <summary>Backend → Probe: immediately retry the selected Agent's current IP paths.</summary>
public sealed class ProbeLinkRetryParams
{
    [JsonPropertyName("agent_id")]
    public NodeId AgentId { get; set; }
}

public sealed class TestStatusParams
{
    [JsonPropertyName("test_id")]
    public TestId TestId { get; set; }

    [JsonPropertyName("status")]
    public string Status { get; set; } = "";

    [JsonPropertyName("phase")]
    public int? Phase { get; set; }

    [JsonPropertyName("error_code")]
    public string? ErrorCode { get; set; }
}

public sealed class AgentEventParams
{
    /// <summary><c>probe_connected</c> 时：这个 Probe 的 id、版本、地址和连接时间（Backend 不用等下一次心跳就能显示）。</summary>
    [JsonPropertyName("probe")]
    public ConnectedProbe? Probe { get; set; }

    [JsonPropertyName("kind")]
    public string Kind { get; set; } = "";

    [JsonPropertyName("at_utc_ms")]
    public long AtUtcMs { get; set; }

    [JsonPropertyName("detail")]
    public string? Detail { get; set; }
}

public sealed class AgentEndpoint
{
    [JsonPropertyName("ipv6_host")]
    public string? Ipv6Host { get; set; }

    [JsonPropertyName("agent_id")]
    public NodeId AgentId { get; set; }

    [JsonPropertyName("name")]
    public string Name { get; set; } = "";

    [JsonPropertyName("host")]
    public string Host { get; set; } = "";

    [JsonPropertyName("tcp_port")]
    public int TcpPort { get; set; }

    [JsonPropertyName("quic_ports")]
    public List<int> QuicPorts { get; set; } = [];

    [JsonPropertyName("udp_ports")]
    public List<int> LegacyUdpPorts { get; set; } = [];

    /// <summary>Agent 面向 Probe 的 TLS 证书公钥（SPKI，base64）：证书按它的 SHA-256 指纹固定，敲门密钥由它和 Probe 的身份密钥派生。</summary>
    [JsonPropertyName("public_key")]
    public string PublicKey { get; set; } = "";
}

/// <summary>期望状态文档（Fleet state type = <c>probe_agents</c>）：Backend 直接下发给每个 Probe 的 Agent 列表。</summary>
public sealed class ProbeAgentList
{
    public const string StateType = "probe_agents";

    [JsonPropertyName("version")]
    public long Version { get; set; }

    [JsonPropertyName("agents")]
    public List<AgentEndpoint> Agents { get; set; } = [];

    [JsonPropertyName("trust_chain")]
    public List<SignedStatementDto>? TrustChain { get; set; }
}

/// <summary>注册元数据（MoShiro 定义，经 Fleet 的 <c>meta</c> 字段带上来）。</summary>
public sealed class AgentEnrollMeta
{
    [JsonPropertyName("probe_tcp_port")]
    public int ProbeTcpPort { get; set; } = 7443;

    [JsonPropertyName("probe_quic_ports")]
    public List<int> ProbeQuicPorts { get; set; } = [];

    [JsonPropertyName("probe_udp_ports")]
    public List<int>? LegacyProbeUdpPorts { get; set; }

    [JsonPropertyName("public_host")]
    public string? PublicHost { get; set; }

    [JsonPropertyName("kinds")]
    public List<string> Kinds { get; set; } = [];
}

public sealed class LocalLimits
{
    [JsonPropertyName("max_total_mbps")]
    public double MaxTotalMbps { get; set; }

    [JsonPropertyName("max_total_pps")]
    public long MaxTotalPps { get; set; }

    [JsonPropertyName("allowed_target_cidrs")]
    public List<string> AllowedTargetCidrs { get; set; } = [];

    [JsonPropertyName("max_concurrent_tests")]
    public int MaxConcurrentTests { get; set; } = 1;
}

/// <summary>
/// 节点的系统和架构（粗粒度，只用于展示）：<c>os</c> 是 linux / windows / macos / other，<c>name</c> 是「Debian 12」「Windows 11」这样的名字，
/// <c>arch</c> 是 x64 / arm64 / arm / x86。<b>没有主机名、内核版本、具体型号</b>。另外带着这个程序自己的构建信息（版本、tag、构建时间）。
/// </summary>
public sealed class PlatformInfo
{
    [JsonPropertyName("os")]
    public string Os { get; set; } = "other";

    [JsonPropertyName("name")]
    public string? Name { get; set; }

    [JsonPropertyName("arch")]
    public string? Arch { get; set; }

    /// <summary>程序的版本、tag、提交（短）和构建时间（UTC，ISO 8601）：<see cref="BuildInfo"/> 构建时写进去的，没设置就是空。</summary>
    [JsonPropertyName("version")]
    public string? Version { get; set; }

    [JsonPropertyName("tag")]
    public string? Tag { get; set; }

    [JsonPropertyName("commit")]
    public string? Commit { get; set; }

    [JsonPropertyName("built_at")]
    public string? BuiltAt { get; set; }
}

/// <summary>
/// 面板给节点的更新清单（<c>moshiro.update.offer</c>）：<c>manifest</c> 是发布清单的原始文本，<c>signature</c> 是 base64 的签名。
/// 节点只是把它们原样放进数据目录；验签、拉取、重启都由宿主机上的更新器完成（节点进程不执行任何命令，也不信任清单的内容）。
/// </summary>
public sealed class UpdateOfferParams
{
    [JsonPropertyName("manifest")]
    public string Manifest { get; set; } = "";

    [JsonPropertyName("signature")]
    public string Signature { get; set; } = "";
}

/// <summary>
/// 面板给节点的定时重启设置（<c>moshiro.schedule</c> 通知）：<c>restart_at</c> 形如 <c>04:30+08:00</c>，为空表示不定时重启。
/// 节点连上时补发、设置变化时群发；节点本地写了 <c>restart_at</c> 或环境变量 <c>MOSHIRO_RESTART_AT</c> 时以本地为准。
/// 节点只是到点自己有序退出，由服务管理器拉起，不执行任何命令。
/// </summary>
public sealed class ScheduleParams
{
    [JsonPropertyName("restart_at")]
    public string? RestartAt { get; set; }
}

/// <summary>宿主机更新器已经验证过的可用更新。</summary>
public sealed class UpdateAvailable
{
    [JsonPropertyName("version")]
    public string? Version { get; set; }

    [JsonPropertyName("tag")]
    public string? Tag { get; set; }

    [JsonPropertyName("digest")]
    public string? Digest { get; set; }

    [JsonPropertyName("seq")]
    public long Seq { get; set; }
}

/// <summary>
/// 宿主机更新器的状态（它写在 <c>update-status/status.json</c>，节点读出来随心跳上报）：
/// <c>up_to_date</c>、<c>available</c>、<c>applying</c>、<c>failed</c>、<c>rolled_back</c>、<c>invalid</c>（清单验签或校验没过）。
/// 没有安装更新器的节点没有这个字段。
/// </summary>
public sealed class UpdateStatus
{
    [JsonPropertyName("state")]
    public string State { get; set; } = "";

    /// <summary>正在运行的镜像 digest（更新器记录的；还没更新过时为空）。</summary>
    [JsonPropertyName("current")]
    public string? Current { get; set; }

    [JsonPropertyName("available")]
    public UpdateAvailable? Available { get; set; }

    [JsonPropertyName("error")]
    public string? Error { get; set; }

    [JsonPropertyName("at")]
    public long At { get; set; }
}

/// <summary>Probe 的 <c>fleet.heartbeat</c> 附加字段：更新器的状态。</summary>
public sealed class ProbeHeartbeatExtra
{
    /// <summary>Node operating state; registration approval and transport presence are reported separately.</summary>
    [JsonPropertyName("runtime_status")]
    public NodeRuntimeStatus RuntimeStatus { get; set; } = NodeRuntimeStatus.Running;

    [JsonPropertyName("quic_links")]
    public List<ProbeQuicLinkHealth>? QuicLinks { get; set; }

    [JsonPropertyName("ipv6")]
    public Ipv6Diagnostic? Ipv6 { get; set; }

    [JsonPropertyName("update")]
    public UpdateStatus? Update { get; set; }

    [JsonPropertyName("runtime_logs")]
    public List<NodeLogRecord>? RuntimeLogs { get; set; }

    [JsonPropertyName("dropped_runtime_logs")]
    public long? DroppedRuntimeLogs { get; set; }
}

/// <summary>Probe's rolling QUIC connection health snapshot for one Agent/IP path.</summary>
public sealed class ProbeQuicLinkHealth
{
    [JsonPropertyName("agent_id")]
    public string AgentId { get; set; } = "";

    [JsonPropertyName("ip_version")]
    public string IpVersion { get; set; } = IpVersions.V4;

    [JsonPropertyName("connected")]
    public bool Connected { get; set; }

    [JsonPropertyName("state")]
    public ProbeLinkAttemptState State { get; set; } = ProbeLinkAttemptState.Connecting;

    [JsonPropertyName("last_error")]
    public string? LastError { get; set; }

    [JsonPropertyName("retry_attempt")]
    public int RetryAttempt { get; set; }

    [JsonPropertyName("retry_in_ms")]
    public long? RetryInMs { get; set; }

    [JsonPropertyName("handshake_attempts")]
    public long HandshakeAttempts { get; set; }

    [JsonPropertyName("handshake_successes")]
    public long HandshakeSuccesses { get; set; }

    [JsonPropertyName("handshake_failures")]
    public long HandshakeFailures { get; set; }

    [JsonPropertyName("handshake_timeouts")]
    public long HandshakeTimeouts { get; set; }

    [JsonPropertyName("handshake_p95_ms")]
    public double? HandshakeP95Ms { get; set; }

    [JsonPropertyName("handshake_sample_count")]
    public long HandshakeSampleCount { get; set; }

    /// <summary>QUIC packet-loss estimate from MsQuic's non-spurious loss counters; not Datagram application loss or retransmission.</summary>
    [JsonPropertyName("transport_packet_loss_rate")]
    public double? TransportPacketLossRate { get; set; }

    [JsonPropertyName("transport_packets_sent")]
    public ulong? TransportPacketsSent { get; set; }

    [JsonPropertyName("transport_congestion_events")]
    public uint? TransportCongestionEvents { get; set; }

    [JsonPropertyName("transport_ecn_congestion_events")]
    public uint? TransportEcnCongestionEvents { get; set; }

    [JsonPropertyName("path_mtu")]
    public ushort? PathMtu { get; set; }
}

[JsonConverter(typeof(JsonStringEnumConverter<ProbeLinkAttemptState>))]
public enum ProbeLinkAttemptState
{
    [JsonStringEnumMemberName("connecting")]
    Connecting,
    [JsonStringEnumMemberName("retry_wait")]
    RetryWait,
    [JsonStringEnumMemberName("connected")]
    Connected,
}

/// <summary>Probe 的 <c>fleet.hello</c> 附加字段：系统、架构和构建信息（只用于展示和更新）。</summary>
public sealed class ProbeHelloMeta
{
    /// <summary>这个 Probe 的属主：安装时固定在节点本地的 passkey 凭证 id。面板据此知道它绑定在哪个账户的哪把 passkey 上。</summary>
    [JsonPropertyName("owners")]
    public List<string>? Owners { get; set; }

    [JsonPropertyName("ipv6")]
    public Ipv6Diagnostic? Ipv6 { get; set; }

    [JsonPropertyName("platform")]
    public PlatformInfo? Platform { get; set; }
}

/// <summary><c>fleet.hello</c> 的附加字段。</summary>
public sealed class AgentHelloMeta
{
    /// <summary>这个 Agent 的属主：安装时固定在节点本地的 passkey 凭证 id。面板据此知道它绑定在哪个账户的哪把 passkey 上。</summary>
    [JsonPropertyName("owners")]
    public List<string>? Owners { get; set; }

    [JsonPropertyName("ipv6")]
    public Ipv6Diagnostic? Ipv6 { get; set; }

    /// <summary>本机是否启用了 IPv6 监听。旧 Agent 缺省为 false，面板不会给它安排 IPv6 会话。</summary>
    [JsonPropertyName("ipv6_supported")]
    public bool Ipv6Supported { get; set; }

    [JsonPropertyName("platform")]
    public PlatformInfo? Platform { get; set; }

    /// <summary>Agent 面向 Probe 的 TLS 证书公钥（SPKI，base64）；面板据此得到证书指纹，并下发给 Probe 用来固定证书和派生敲门密钥。</summary>
    [JsonPropertyName("tls_pubkey")]
    public string? TlsPublicKey { get; set; }

    /// <summary>本机的公网地址（IPv4 公网地址、IPv6 全球单播地址）：面板据此自动填 <c>public_host</c> 和 <c>ipv6_host</c>，管理员手填的优先。</summary>
    [JsonPropertyName("addresses")]
    public List<string>? Addresses { get; set; }

    [JsonPropertyName("probe_tcp_port")]
    public int? ProbeTcpPort { get; set; }

    [JsonPropertyName("probe_quic_ports")]
    public List<int>? ProbeQuicPorts { get; set; }

    [JsonPropertyName("probe_udp_ports")]
    public List<int>? LegacyProbeUdpPorts { get; set; }

    [JsonPropertyName("local_limits")]
    public LocalLimits? LocalLimits { get; set; }
}

/// <summary>
/// 主机资源占用的只读快照（Agent → Backend，每隔几秒一次）。只有汇总的数字：<b>没有 CPU 型号、主机名、网卡名，也没有任何 IP 地址</b>。
/// 读不到的项是 null。
/// </summary>
public sealed class HostSnapshot
{
    [JsonPropertyName("cpu_percent")]
    public double? CpuPercent { get; set; }

    [JsonPropertyName("mem_used")]
    public long? MemUsed { get; set; }

    [JsonPropertyName("mem_total")]
    public long? MemTotal { get; set; }

    [JsonPropertyName("disk_used")]
    public long? DiskUsed { get; set; }

    [JsonPropertyName("disk_total")]
    public long? DiskTotal { get; set; }

    /// <summary>所有物理网卡的累计收发字节（自开机以来）。</summary>
    [JsonPropertyName("net_rx_total")]
    public long? NetRxTotal { get; set; }

    [JsonPropertyName("net_tx_total")]
    public long? NetTxTotal { get; set; }

    [JsonPropertyName("net_rx_bps")]
    public long? NetRxBps { get; set; }

    [JsonPropertyName("net_tx_bps")]
    public long? NetTxBps { get; set; }

    /// <summary>已统计接口的内核报告链路速率之和（Mbit/s）；驱动不支持或无法读取时为空，不代表互联网带宽。</summary>
    [JsonPropertyName("net_link_mbps")]
    public long? NetLinkMbps { get; set; }

    [JsonPropertyName("uptime_s")]
    public long? UptimeSeconds { get; set; }

    [JsonPropertyName("at_utc_ms")]
    public long AtUtcMs { get; set; }
}

/// <summary>Agent 眼中的一个已连接 Probe。</summary>
public sealed class ConnectedProbe
{
    [JsonPropertyName("ip_version")]
    public string IpVersion { get; set; } = IpVersions.V4;

    [JsonPropertyName("id")]
    public ProbeId Id { get; set; }

    [JsonPropertyName("version")]
    public string? Version { get; set; }

    /// <summary>Probe 的远端地址（经过 NAT 之后的公网 IP:端口）。</summary>
    [JsonPropertyName("remote")]
    public string? Remote { get; set; }

    [JsonPropertyName("since_utc_ms")]
    public long SinceUtcMs { get; set; }
}

/// <summary><c>fleet.heartbeat</c> 的附加字段：只有进程内的计数，没有主机信息。</summary>
public sealed class AgentHeartbeatExtra
{
    /// <summary>Node operating state; registration approval and transport presence are reported separately.</summary>
    [JsonPropertyName("runtime_status")]
    public NodeRuntimeStatus RuntimeStatus { get; set; } = NodeRuntimeStatus.Running;

    [JsonPropertyName("ipv6")]
    public Ipv6Diagnostic? Ipv6 { get; set; }

    /// <summary>当前连着的 Probe 会话数（等于 <see cref="Probes"/> 的个数）。</summary>
    [JsonPropertyName("sessions")]
    public int Sessions { get; set; }

    /// <summary>当前连着的 Probe：每次心跳都是完整的快照，Backend 靠它纠正错过的 probe_connected / probe_disconnected 事件。</summary>
    [JsonPropertyName("probes")]
    public List<ConnectedProbe> Probes { get; set; } = [];

    [JsonPropertyName("pps_in")]
    public long PpsIn { get; set; }

    [JsonPropertyName("pps_out")]
    public long PpsOut { get; set; }

    [JsonPropertyName("dropped_invalid")]
    public long DroppedInvalid { get; set; }

    [JsonPropertyName("dropped_rate_limited")]
    public long DroppedRateLimited { get; set; }

    [JsonPropertyName("queue_bytes")]
    public long QueueBytes { get; set; }

    [JsonPropertyName("update")]
    public UpdateStatus? Update { get; set; }

    [JsonPropertyName("runtime_logs")]
    public List<NodeLogRecord>? RuntimeLogs { get; set; }

    [JsonPropertyName("dropped_runtime_logs")]
    public long? DroppedRuntimeLogs { get; set; }
}

/// <summary>Agent 下发给 Probe 的一条线路任务（期望状态类型 <c>line_task_set</c> 里的一项）。</summary>
public sealed class LineTask
{
    [JsonPropertyName("id")]
    public TaskId Id { get; set; }

    [JsonPropertyName("kind")]
    public string Kind { get; set; } = "";

    [JsonPropertyName("params")]
    public Dictionary<string, JsonElement> Params { get; set; } = [];

    /// <summary>数据面用它区分任务；Agent 在本进程生命周期内分配。</summary>
    [JsonPropertyName("stream_id")]
    public uint StreamId { get; set; }

    [JsonPropertyName("port")]
    public int Port { get; set; }
}

/// <summary>这条线路的期望状态（Agent → Probe）：Probe 按它调和自己一侧的角色。</summary>
public sealed class LineTaskSet
{
    public const string StateType = "line_task_set";

    [JsonPropertyName("version")]
    public long Version { get; set; }

    [JsonPropertyName("tasks")]
    public List<LineTask> Tasks { get; set; } = [];

    /// <summary>Agent 的数据面端口（Probe 把包发到这里）。</summary>
    [JsonPropertyName("quic_ports")]
    public List<int> QuicPorts { get; set; } = [];

    [JsonPropertyName("udp_ports")]
    public List<int> LegacyUdpPorts { get; set; } = [];

    [JsonPropertyName("tcp_ports")]
    public List<int> TcpPorts { get; set; } = [];
}

/// <summary><c>moshiro.clock</c>：Probe 用它估计与 Agent 单调时钟的偏移（对称往返假设）。</summary>
public sealed class ClockParams
{
    [JsonPropertyName("probe_mono_us")]
    public long ProbeMonoUs { get; set; }
}

public sealed class ClockResult
{
    [JsonPropertyName("agent_mono_us")]
    public long AgentMonoUs { get; set; }
}

/// <summary>按需测试的一个阶段（Agent → Probe）：Agent 编排时间，Probe 准备好自己一侧的角色之后应答。</summary>
public sealed class TestPhaseStartParams
{
    [JsonPropertyName("test_id")]
    public TestId TestId { get; set; }

    [JsonPropertyName("phase")]
    public int Phase { get; set; }

    [JsonPropertyName("kind")]
    public string Kind { get; set; } = "";

    [JsonPropertyName("params")]
    public Dictionary<string, JsonElement> Params { get; set; } = [];

    [JsonPropertyName("stream_id")]
    public uint StreamId { get; set; }

    [JsonPropertyName("duration_s")]
    public int DurationSeconds { get; set; }

    [JsonPropertyName("port")]
    public int Port { get; set; }
}

public sealed class TestPhaseStartResult
{
    [JsonPropertyName("accepted")]
    public bool Accepted { get; set; }
}

/// <summary>阶段结束（Agent → Probe）：Probe 收尾并把自己一侧的列块交给 Agent。<c>sent_count</c> 是 Agent 一侧发出的包数（单向数据流用）。</summary>
public sealed class TestPhaseEndParams
{
    [JsonPropertyName("test_id")]
    public TestId TestId { get; set; }

    [JsonPropertyName("phase")]
    public int Phase { get; set; }

    [JsonPropertyName("stream_id")]
    public uint StreamId { get; set; }

    [JsonPropertyName("sent_count")]
    public long SentCount { get; set; }
}

/// <summary>Probe 收尾之后回复：它交给 Agent 的列块个数（Agent 据此等待全部列块到齐再进入下一阶段）。</summary>
public sealed class TestPhaseEndResult
{
    [JsonPropertyName("fragments")]
    public int Fragments { get; set; }
}

public sealed class TestAbortParams
{
    [JsonPropertyName("test_id")]
    public TestId TestId { get; set; }
}

/// <summary>Probe 一侧的列块放在 RawChunk 头部 params 里的保留键：本块覆盖的序号范围 [from, to)（单向数据流由 Agent 一侧按它取行）。</summary>
public static class FragmentKeys
{
    public const string SeqFrom = "_seq_from";
    public const string SeqTo = "_seq_to";
}

[JsonSourceGenerationOptions(DefaultIgnoreCondition = JsonIgnoreCondition.WhenWritingNull)]
[JsonSerializable(typeof(LineTaskSet))]
[JsonSerializable(typeof(ClockParams))]
[JsonSerializable(typeof(ClockResult))]
[JsonSerializable(typeof(TestPhaseStartParams))]
[JsonSerializable(typeof(TestPhaseStartResult))]
[JsonSerializable(typeof(TestPhaseEndParams))]
[JsonSerializable(typeof(TestPhaseEndResult))]
[JsonSerializable(typeof(TestAbortParams))]
[JsonSerializable(typeof(TaskSet))]
[JsonSerializable(typeof(TestRunParams))]
[JsonSerializable(typeof(TestRunResult))]
[JsonSerializable(typeof(TestCancelParams))]
[JsonSerializable(typeof(ProbeDisconnectParams))]
[JsonSerializable(typeof(ProbeLinkRetryParams))]
[JsonSerializable(typeof(HostSnapshot))]
[JsonSerializable(typeof(TestStatusParams))]
[JsonSerializable(typeof(AgentEventParams))]
[JsonSerializable(typeof(ProbeAgentList))]
[JsonSerializable(typeof(UpdateOfferParams))]
[JsonSerializable(typeof(ScheduleParams))]
[JsonSerializable(typeof(UpdateStatus))]
[JsonSerializable(typeof(ProbeHeartbeatExtra))]
[JsonSerializable(typeof(ProbeHelloMeta))]
[JsonSerializable(typeof(AgentEnrollMeta))]
[JsonSerializable(typeof(PlatformInfo))]
[JsonSerializable(typeof(AgentHelloMeta))]
[JsonSerializable(typeof(Ipv6Diagnostic))]
[JsonSerializable(typeof(AgentHeartbeatExtra))]
[JsonSerializable(typeof(RawChunkHeader))]
public sealed partial class MoShiroJsonContext : JsonSerializerContext;
