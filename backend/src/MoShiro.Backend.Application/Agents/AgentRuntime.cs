using System.Collections.Concurrent;
using Fleet.Core;
using MoShiro.Protocol;

namespace MoShiro.Backend.Application;

/// <summary>监听方眼中的一个已连接拨号方（监听方在事件和心跳里上报）。</summary>
public sealed record ConnectedDialerInfo(string Id, string? Version, string? Remote, long SinceMs, string IpVersion = IpVersions.V4);

/// <summary>节点的运行时状态（只在内存中）：连着它的拨号方、最近的心跳、进程内计数、端点变化次数。</summary>
public sealed class AgentRuntimeState
{
    private readonly object _gate = new();
    private int _endpointChanges;
    private IReadOnlyList<ConnectedDialerInfo> _dialers = [];
    private string? _lastDisconnectReason;

    /// <summary>当前连着这个节点的拨号方（每个拨号方每个 IP 族一项）。</summary>
    public IReadOnlyList<ConnectedDialerInfo> Dialers => Volatile.Read(ref _dialers);

    public bool DialerConnected => Dialers.Count > 0;

    public bool IsConnected(string dialerId, string ipVersion = IpVersions.V4) => Dialers.Any(p => p.Id == dialerId && p.IpVersion == ipVersion);

    /// <summary>事件 <c>dialer_connected</c>：事件里带着拨号方的版本和地址；心跳里的完整快照随后会再校正一次。</summary>
    public void AddDialer(ConnectedDialerInfo info)
    {
        lock (_gate)
        {
            Volatile.Write(ref _dialers, [.. _dialers.Where(p => p.Id != info.Id || p.IpVersion != info.IpVersion), info]);
        }
    }

    public void RemoveDialer(string id, string ipVersion = IpVersions.V4)
    {
        lock (_gate)
        {
            Volatile.Write(ref _dialers, [.. _dialers.Where(p => p.Id != id || p.IpVersion != ipVersion)]);
        }
    }

    /// <summary>心跳里的完整快照：覆盖事件推算出的结果。</summary>
    public void ReplaceDialers(IEnumerable<ConnectedDialerInfo> dialers)
    {
        lock (_gate)
        {
            Volatile.Write(ref _dialers, [.. dialers.OrderBy(p => p.SinceMs).ThenBy(p => p.Id, StringComparer.Ordinal)]);
        }
    }

    public void ClearDialers() => ReplaceDialers([]);

    /// <summary>最新的主机资源占用快照，以及收到它的时间。</summary>
    public HostSnapshot? Host { get; set; }

    public long HostReceivedAtMs { get; set; }

    public NodeHeartbeatExtra? LastHeartbeat { get; set; }

    public long LastHeartbeatAtMs { get; set; }

    public int EndpointChanges => Volatile.Read(ref _endpointChanges);

    public string? LastDisconnectReason => Volatile.Read(ref _lastDisconnectReason);

    public void MarkOnline()
    {
        Volatile.Write(ref _lastDisconnectReason, null);
        LastHeartbeat = null;
        LastHeartbeatAtMs = 0;
    }

    public void MarkOffline(string? reason) => Volatile.Write(ref _lastDisconnectReason, reason);

    public void CountEndpointChange() => Interlocked.Increment(ref _endpointChanges);
}

public sealed class AgentRuntime
{
    private readonly ConcurrentDictionary<NodeId, AgentRuntimeState> _states = new();

    public AgentRuntimeState Get(NodeId agent) => _states.GetOrAdd(agent, _ => new AgentRuntimeState());

    public bool TryGet(NodeId agent, out AgentRuntimeState state) => _states.TryGetValue(agent, out state!);

    public void Remove(NodeId agent) => _states.TryRemove(agent, out _);

    /// <summary>某个拨号方现在连着哪些监听节点。</summary>
    public IReadOnlyList<(NodeId Listener, ConnectedDialerInfo Dialer)> ConnectionsOf(string dialerId)
    {
        var result = new List<(NodeId, ConnectedDialerInfo)>();
        foreach ((NodeId listener, AgentRuntimeState state) in _states)
        {
            foreach (ConnectedDialerInfo dialer in state.Dialers)
            {
                if (dialer.Id == dialerId)
                {
                    result.Add((listener, dialer));
                }
            }
        }

        return result;
    }

    /// <summary>节点断开时，它对拨号方会话的认知也随之失效。</summary>
    public void MarkOffline(NodeId agent)
    {
        if (_states.TryGetValue(agent, out AgentRuntimeState? state))
        {
            state.ClearDialers();
        }
    }
}
