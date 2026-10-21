using Fleet.Core;
using Fleet.Server;
using MoShiro.Protocol;

namespace MoShiro.Backend.Application;

/// <summary>线路按（监听方，拨号方，地址族）隔离。IPv4 是 <c>listener~dialer</c> 和 <c>line:dialer</c>；IPv6 分别追加 <c>~ipv6</c>、<c>:ipv6</c>。</summary>
public readonly record struct LineKey(NodeId Listener, NodeId Dialer, string IpVersion = IpVersions.V4)
{
    public string Series => IpVersions.LineSeries(Dialer.Value, IpVersion);

    public string Id => Listener.Value + "~" + Dialer.Value + (IpVersion == IpVersions.V6 ? "~ipv6" : "");

    public static bool TryParse(string text, out LineKey key)
    {
        string[] parts = text.Split('~');
        if (parts.Length is < 2 or > 3 || parts[0].Length == 0 || parts[1].Length == 0 || (parts.Length == 3 && parts[2] != IpVersions.V6))
        {
            key = default;
            return false;
        }

        key = new LineKey(new NodeId(parts[0]), new NodeId(parts[1]), parts.Length == 3 ? IpVersions.V6 : IpVersions.V4);
        return true;
    }
}

/// <summary>一条线路的展示视图：监听方的状态、拨号方记录，以及这一对现在是否连着。</summary>
public sealed record LineView(AgentView Listener, AgentRecord Dialer, string IpVersion = IpVersions.V4, ReportedLink? Link = null)
{
    public LineKey Key => new(Listener.Agent.Id, Dialer.Id, IpVersion);

    public bool Connected => Listener.Dialers.Any(d => d.Id == Dialer.Id.Value && d.IpVersion == IpVersion);

    public ConnectedDialerInfo? Connection => Listener.Dialers.FirstOrDefault(d => d.Id == Dialer.Id.Value && d.IpVersion == IpVersion);
}

/// <summary>线路目录：把 id 解析成（监听方，拨号方），列出所有线路。</summary>
public sealed class LineService
{
    private readonly AgentService _agents;
    private readonly LinkService _links;
    private readonly LinkRuntime _linkRuntime;

    public LineService(AgentService agents, LinkService links, LinkRuntime linkRuntime)
    {
        _links = links;
        _agents = agents;
        _linkRuntime = linkRuntime;
    }

    /// <summary>所有线路：每个监听节点和每个激活的节点配成一对，只留下线路开着的（见 <see cref="LinkService"/>）；关掉的线路历史数据还在，按 id 仍然查得到。</summary>
    public async ValueTask<IReadOnlyList<LineView>> ListAsync(Func<AgentView, bool> include, CancellationToken ct)
    {
        IReadOnlyList<AgentView> nodes = await _agents.ListAsync(ct);
        LinkSnapshot links = await _links.SnapshotAsync(ct);
        var result = new List<LineView>();
        foreach (AgentView listener in nodes.Where(n => n.Agent.Listens && include(n)))
        {
            foreach (AgentRecord dialer in nodes.Select(n => n.Agent).Where(a => a.Status == NodeStatus.Active && links.IsLinked(a, listener.Agent)))
            {
                result.Add(new LineView(listener, dialer, IpVersions.V4, _linkRuntime.Get(dialer.Id.Value, listener.Agent.Id.Value, IpVersions.V4)));
                if (listener.Agent.Ipv6Host.Length > 0)
                {
                    result.Add(new LineView(listener, dialer, IpVersions.V6, _linkRuntime.Get(dialer.Id.Value, listener.Agent.Id.Value, IpVersions.V6)));
                }
            }
        }

        return result;
    }

    /// <summary>
    /// 线路 id 是 <c>listener~dialer</c>。只给监听方 id 时：当前恰好有一条开着的线路就用它，否则要求明确指定（<c>dialer_required</c>）。
    /// </summary>
    public async ValueTask<Result<LineView>> ResolveAsync(string id, CancellationToken ct)
    {
        string listenerPart = id;
        string? dialerPart = null;
        string ipVersion = IpVersions.V4;
        if (id.Contains('~', StringComparison.Ordinal))
        {
            if (!LineKey.TryParse(id, out LineKey key))
            {
                return Result<LineView>.Fail(MoShiroErrors.AgentNotFound, "line not found");
            }

            listenerPart = key.Listener.Value;
            dialerPart = key.Dialer.Value;
            ipVersion = key.IpVersion;
        }

        AgentView? listener = await _agents.GetAsync(new NodeId(listenerPart), ct);
        if (listener is null)
        {
            return Result<LineView>.Fail(MoShiroErrors.AgentNotFound, "line not found");
        }

        AgentRecord? dialer;
        if (dialerPart is not null)
        {
            dialer = (await _agents.ListAsync(ct)).Select(n => n.Agent).FirstOrDefault(a => a.Id.Value == dialerPart);
            if (dialer is null)
            {
                return Result<LineView>.Fail(MoShiroErrors.AgentNotFound, "dialer not found");
            }
        }
        else
        {
            LinkSnapshot links = await _links.SnapshotAsync(ct);
            AgentRecord[] linked = [.. (await _agents.ListAsync(ct)).Select(n => n.Agent).Where(a => a.Status == NodeStatus.Active && links.IsLinked(a, listener.Agent))];
            if (linked.Length != 1)
            {
                return Result<LineView>.Fail(MoShiroErrors.DialerRequired, linked.Length == 0 ? "there is no line to this node" : "several lines exist: use <listener_id>~<dialer_id> as the line id");
            }

            dialer = linked[0];
        }

        return Result<LineView>.Ok(new LineView(listener, dialer, ipVersion, _linkRuntime.Get(dialer.Id.Value, listener.Agent.Id.Value, ipVersion)));
    }
}
