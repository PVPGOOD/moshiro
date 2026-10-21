using Fleet.Core;
using Fleet.Server;
using MoShiro.Protocol;

namespace MoShiro.Backend.Application;

public sealed record AgentRecord(
    NodeId Id,
    string Name,
    NodeStatus Status,
    byte[] PublicKey,
    byte[] TlsSpki,
    string PublicHost,
    int TcpPort,
    IReadOnlyList<int> QuicPorts,
    IReadOnlyList<string> Labels,
    bool PublicVisible,
    IReadOnlyList<string> Kinds,
    string? AgentVersion,
    string? LocalLimitsJson,
    long TaskVersion,
    long AppliedTaskVersion,
    string? RejectedJson,
    long CreatedAtMs,
    long? LastSeenAtMs,
    long RowVersion,
    string Ipv6Host = "",
    bool Ipv6Supported = false,
    string? Ipv6DiagnosticsJson = null,
    bool PublicHostManual = false,
    bool Ipv6HostManual = false,
    IReadOnlyList<string>? ReportedAddresses = null,
    byte[]? TlsPublicKey = null,
    string? AddedBy = null,
    bool Listens = false)
{
    /// <summary>可以作为拨号目标：激活、会监听、有公开地址和证书公钥（拨号方需要它固定证书、派生敲门密钥）。</summary>
    public bool Dialable => Status == NodeStatus.Active && Listens && PublicHost.Length > 0 && TlsPublicKey is { Length: > 0 };
}

/// <summary>管理员可以修改的字段（merge-patch 语义：为 null 的字段不改）。</summary>
public sealed class AgentPatch
{
    public string? Name { get; init; }

    public IReadOnlyList<string>? Labels { get; init; }

    public string? PublicHost { get; init; }

    public string? Ipv6Host { get; init; }

    /// <summary>为 true：撤销手填，回到自动识别（<see cref="PublicHost"/> 同时给出则忽略）。</summary>
    public bool? PublicHostAuto { get; init; }

    public bool? Ipv6HostAuto { get; init; }

    public bool? PublicVisible { get; init; }
}

/// <summary>来自 <c>fleet.hello</c> 的信息。不监听的节点没有 <see cref="Listen"/>。</summary>
public sealed record AgentHello(
    IReadOnlyList<string> Kinds,
    string? AgentVersion,
    string? LocalLimitsJson,
    ListenInfo? Listen,
    string? Ipv6DiagnosticsJson = null);

/// <summary>注册之后 MoShiro 的补充：公开地址和端口（不监听的节点没有端口）。</summary>
public sealed record AgentEnrollment(string PublicHost, int TcpPort, IReadOnlyList<int> QuicPorts, IReadOnlyList<string> Kinds);

public sealed record JoinTokenInfo(
    string Id,
    string? Note,
    IReadOnlyList<string> Labels,
    bool AutoApprove,
    int MaxUses,
    int Uses,
    long ExpiresAtMs,
    long? RevokedAtMs,
    long CreatedAtMs,
    string Kind = "",
    string? CreatedBy = null);
