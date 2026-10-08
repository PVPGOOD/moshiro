using Fleet.Core;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Http;
using Microsoft.AspNetCore.Routing;
using MoShiro.Backend.Application;
using MoShiro.Protocol;

namespace MoShiro.Backend.Api;

/// <summary>
/// Agent 和 Probe 的主机资源占用：最新值（实时的部分走 SSE 的 <c>hosts</c> 主题）和历史曲线。只有汇总的数字，没有型号和 IP。
/// 和别的公开接口一样：Agent 看得见才给（隐藏的只有登录后才看得见），Probe 没被吊销就给。
/// </summary>
public static class HostEndpoints
{
    private const string Tag = "public";
    private const string AgentKind = "agent";
    private const string ProbeKind = "probe";

    public static void Map(RouteGroupBuilder group)
    {
        group.MapGet("/hosts", ListAsync)
            .Api("hosts_list", "Latest host resource usage of every visible agent and probe (no hardware model, no addresses)", Tag)
            .Returns<PageDto<HostItemDto>>().ProducesProblems(403);
        group.MapGet("/hosts/{node_id}", HistoryAsync)
            .Api("hosts_history", "Host resource usage history of one agent or probe (columnar, averaged per step)", Tag)
            .Returns<HostSeriesDto>().ProducesProblems(403, 404, 422);
    }

    private static async Task<IResult> ListAsync(HttpContext http, AgentService agents, ProbeService probes, HostStatusService hosts, CancellationToken ct)
    {
        var items = new List<HostItemDto>();
        foreach (AgentView view in await agents.ListAsync(ct))
        {
            if (view.Agent.Status != Fleet.Server.NodeStatus.Active || !(view.Agent.PublicVisible || PublicGuard.CanSeeHidden(http)))
            {
                continue;
            }

            (HostSnapshot? host, bool stale) = hosts.Latest(view.Agent.Id);
            items.Add(new HostItemDto(view.Agent.Id.Value, AgentKind, view.Agent.Name, view.Online, stale, Mappers.Time(view.Agent.LastSeenAtMs), host is null ? null : Mappers.ToDto(host)));
        }

        foreach (ProbeView view in await probes.ListAsync(ct))
        {
            if (view.Revoked)
            {
                continue;
            }

            (HostSnapshot? host, bool stale) = hosts.Latest(new NodeId(view.Probe.Id));
            items.Add(new HostItemDto(view.Probe.Id, ProbeKind, view.Probe.Name, view.Online, stale, host is null ? null : Mappers.Time(host.AtUtcMs), host is null ? null : Mappers.ToDto(host)));
        }

        return TypedResults.Json(new PageDto<HostItemDto>(items, null), ApiJsonContext.Default.PageDtoHostItemDto);
    }

    private static async Task<IResult> HistoryAsync(HttpContext http, AgentService agents, ProbeService probes, HostStatusService hosts, TimeProvider time, string node_id, string? range, CancellationToken ct)
    {
        bool visible;
        if (node_id.StartsWith(AgentIds.Prefix, StringComparison.Ordinal))
        {
            AgentView? view = await agents.GetAsync(new NodeId(node_id), ct);
            visible = view is { Agent.Status: Fleet.Server.NodeStatus.Active } && (view.Agent.PublicVisible || PublicGuard.CanSeeHidden(http));
        }
        else
        {
            visible = node_id.StartsWith(ProbeId.Prefix, StringComparison.Ordinal) && await probes.GetAsync(node_id, ct) is { Revoked: false };
        }

        if (!visible)
        {
            return Problems.Create(http, MoShiroErrors.AgentNotFound, "node not found");
        }

        if (!RangeResolver.TryParseSpan(range ?? "1h", out long span) || span < Steps.Hour || span > 30 * Steps.Day)
        {
            return Problems.From(http, new FleetError(MoShiroErrors.InvalidRange, "range must look like 1h, 6h, 24h or 7d (between 1 hour and 30 days)"));
        }

        long now = time.GetUtcNow().ToUnixTimeMilliseconds();
        long from = now - span;
        IReadOnlyList<HostSample> samples = await hosts.HistoryAsync(new NodeId(node_id), from, now + 60_000, ct);

        // 最多约 300 个点：按分钟的整数倍取步长，每个步长内取平均
        long stepMs = Math.Max(60_000, (long)Math.Ceiling(span / 300.0 / 60_000) * 60_000);
        long first = from - (from % stepMs);
        int points = (int)(((now - first) / stepMs) + 1);
        var t = new long[points];
        for (int i = 0; i < points; i++)
        {
            t[i] = first + (i * stepMs);
        }

        double?[] Average(Func<HostSample, double?> pick)
        {
            var sum = new double[points];
            var count = new int[points];
            foreach (HostSample s in samples)
            {
                int index = (int)((s.AtMs - first) / stepMs);
                if (index >= 0 && index < points && pick(s) is { } v)
                {
                    sum[index] += v;
                    count[index]++;
                }
            }

            return [.. Enumerable.Range(0, points).Select(i => count[i] == 0 ? (double?)null : Math.Round(sum[i] / count[i], 2))];
        }

        static double? Percent(long? used, long? total) => used is { } u && total is { } tot && tot > 0 ? 100.0 * u / tot : null;
        var values = new Dictionary<string, double?[]>(StringComparer.Ordinal)
        {
            ["cpu"] = Average(s => s.Cpu),
            ["mem"] = Average(s => Percent(s.MemUsed, s.MemTotal)),
            ["disk"] = Average(s => Percent(s.DiskUsed, s.DiskTotal)),
            ["rx_bps"] = Average(s => s.NetRxBps),
            ["tx_bps"] = Average(s => s.NetTxBps),
        };
        return TypedResults.Json(new HostSeriesDto(node_id, Mappers.Time(first), Mappers.Time(now), Steps.Format(stepMs), t, values), ApiJsonContext.Default.HostSeriesDto);
    }
}
