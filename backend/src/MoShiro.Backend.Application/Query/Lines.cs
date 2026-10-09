using Fleet.Core;
using MoShiro.Protocol;

namespace MoShiro.Backend.Application;

/// <summary>线路按（Agent，Probe，地址族）隔离。IPv4 保留 <c>agent~probe</c> 和 <c>line:probe</c>；IPv6 分别追加 <c>~ipv6</c>、<c>:ipv6</c>。</summary>
public readonly record struct LineKey(NodeId Agent, ProbeId Probe, string IpVersion = IpVersions.V4)
{
    public string Series => IpVersions.LineSeries(Probe.Value, IpVersion);

    public string Id => Agent.Value + "~" + Probe.Value + (IpVersion == IpVersions.V6 ? "~ipv6" : "");

    public static bool TryParse(string text, out LineKey key)
    {
        string[] parts = text.Split('~');
        if (parts.Length is < 2 or > 3 || parts[0].Length == 0 || parts[1].Length == 0 || (parts.Length == 3 && parts[2] != IpVersions.V6))
        {
            key = default;
            return false;
        }

        key = new LineKey(new NodeId(parts[0]), new ProbeId(parts[1]), parts.Length == 3 ? IpVersions.V6 : IpVersions.V4);
        return true;
    }
}

/// <summary>一条线路的展示视图：Agent 的状态、Probe 记录，以及这一对现在是否连着。</summary>
public sealed record LineView(AgentView Agent, ProbeRecord Probe, string IpVersion = IpVersions.V4, ProbeQuicLinkSnapshot? QuicHealth = null)
{
    public LineKey Key => new(Agent.Agent.Id, new ProbeId(Probe.Id), IpVersion);

    public bool Connected => Agent.Probes.Any(p => p.Id == Probe.Id && p.IpVersion == IpVersion);

    public ConnectedProbeInfo? Connection => Agent.Probes.FirstOrDefault(p => p.Id == Probe.Id && p.IpVersion == IpVersion);
}

/// <summary>线路目录：把 id 解析成（Agent，Probe），列出所有线路。</summary>
public sealed class LineService
{
    private readonly AgentService _agents;
    private readonly IProbeStore _probes;
    private readonly LinkService _links;
    private readonly ProbeQuicRuntime _quicRuntime;

    public LineService(AgentService agents, IProbeStore probes, LinkService links, ProbeQuicRuntime quicRuntime)
    {
        _links = links;
        _agents = agents;
        _probes = probes;
        _quicRuntime = quicRuntime;
    }

    /// <summary>所有线路：每个 Agent 和每个<b>未吊销</b>的 Probe 配成一对，只留下线路开着的（见 <see cref="LinkService"/>）；关掉的线路历史数据还在，按 id 仍然查得到。</summary>
    public async ValueTask<IReadOnlyList<LineView>> ListAsync(Func<AgentView, bool> include, CancellationToken ct)
    {
        IReadOnlyList<AgentView> agents = await _agents.ListAsync(ct);
        IReadOnlyList<ProbeRecord> probes = [.. (await _probes.ListAsync(ct)).Where(p => p.RevokedAtMs is null)];
        LinkSnapshot links = await _links.SnapshotAsync(ct);
        var result = new List<LineView>();
        foreach (AgentView agent in agents.Where(include))
        {
            foreach (ProbeRecord probe in probes.Where(p => links.IsLinked(p.Id, agent.Agent.Id.Value)))
            {
                result.Add(new LineView(agent, probe, IpVersions.V4, _quicRuntime.Get(probe.Id, agent.Agent.Id.Value, IpVersions.V4)));
                if (agent.Agent.Ipv6Host.Length > 0)
                {
                    result.Add(new LineView(agent, probe, IpVersions.V6, _quicRuntime.Get(probe.Id, agent.Agent.Id.Value, IpVersions.V6)));
                }
            }
        }

        return result;
    }

    /// <summary>
    /// 线路 id 是 <c>agent~probe</c>。只给 Agent id 时：恰好有一个未吊销的 Probe 就用它，否则要求明确指定（<c>probe_required</c>）。
    /// </summary>
    public async ValueTask<Result<LineView>> ResolveAsync(string id, CancellationToken ct)
    {
        string agentPart = id;
        string? probePart = null;
        string ipVersion = IpVersions.V4;
        if (id.Contains('~', StringComparison.Ordinal))
        {
            if (!LineKey.TryParse(id, out LineKey key))
            {
                return Result<LineView>.Fail(MoShiroErrors.AgentNotFound, "line not found");
            }

            agentPart = key.Agent.Value;
            probePart = key.Probe.Value;
            ipVersion = key.IpVersion;
        }

        AgentView? agent = await _agents.GetAsync(new NodeId(agentPart), ct);
        if (agent is null)
        {
            return Result<LineView>.Fail(MoShiroErrors.AgentNotFound, "line not found");
        }

        IReadOnlyList<ProbeRecord> probes = await _probes.ListAsync(ct);
        ProbeRecord? probe;
        if (probePart is not null)
        {
            probe = probes.FirstOrDefault(p => p.Id == probePart);
            if (probe is null)
            {
                return Result<LineView>.Fail(MoShiroErrors.ProbeNotFound, "probe not found");
            }
        }
        else
        {
            ProbeRecord[] active = [.. probes.Where(p => p.RevokedAtMs is null)];
            if (active.Length != 1)
            {
                return Result<LineView>.Fail(MoShiroErrors.ProbeRequired, active.Length == 0 ? "there is no active probe" : "several probes exist: use <agent_id>~<probe_id> as the line id");
            }

            probe = active[0];
        }

        return Result<LineView>.Ok(new LineView(agent, probe, ipVersion, _quicRuntime.Get(probe.Id, agent.Agent.Id.Value, ipVersion)));
    }
}
