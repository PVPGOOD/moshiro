using System.Security.Cryptography;
using System.Text;
using System.Text.Json;
using Fleet.Core;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Http;
using Microsoft.AspNetCore.Routing;
using MoShiro.Backend.Application;
using MoShiro.Protocol;

namespace MoShiro.Backend.Api;

/// <summary>
/// 路由追踪：线路的自动 trace 记录（高峰时段、质量变差时、平时对照），以及访客在前端输入目标、让某个 Agent 从它那里 trace 的手动入口。
/// 手动入口公开，但是：每个来源地址每分钟有限额、目标 IP 必须是公网地址、域名由 Agent 解析后逐个地址过 Agent 本机的限制、同时最多两个在跑。
/// </summary>
public static class TraceEndpoints
{
    private const string Tag = "public";
    private static readonly byte[] RouteKeySecret = RandomNumberGenerator.GetBytes(32);

    public static void Map(RouteGroupBuilder group)
    {
        group.MapGet("/lines/{line_id}/traces", ListAsync)
            .Api("traces_list", "Automatic traces of a line (both directions), newest first", Tag)
            .Returns<PageDto<TraceSummaryDto>>().ProducesProblems(403, 404, 422);
        group.MapGet("/traces/{id:long}", GetAsync)
            .Api("traces_get", "One stored trace with its hops", Tag)
            .Returns<TraceDto>().ProducesProblems(403, 404);
        group.MapPost("/trace", SubmitAsync)
            .Api("trace_submit", "Start a trace from an agent to a target (rate limited)", Tag)
            .Returns<TraceJobDto>(StatusCodes.Status202Accepted).ProducesProblems(400, 403, 404, 422, 429);
        group.MapGet("/trace/{job_id}", JobAsync)
            .Api("trace_job", "State and result of a manual trace", Tag)
            .Returns<TraceJobDto>().ProducesProblems(403, 404);
    }

    private static Task<IResult> ListAsync(HttpContext http, LineService lines, ITraceStore store, TimeProvider time, string line_id, string? range, int? limit, string? direction) =>
        QueryHelpers.GuardedAsync(http, async ct =>
        {
            Result<LineView> found = await QueryHelpers.FindVisibleLineAsync(http, lines, line_id, ct);
            if (!found.TryGet(out LineView? line, out FleetError? error))
            {
                return Problems.From(http, error);
            }

            if (!RangeResolver.TryParseSpan(range ?? "48h", out long span) || span > 30 * Steps.Day)
            {
                return Problems.From(http, ValidationError.Single("range", "must look like 48h or 7d (at most 30d)"));
            }

            long now = time.GetUtcNow().ToUnixTimeMilliseconds();
            IReadOnlyList<TraceRow> rows = await store.ListAsync(line.Key.Listener, line.Key.Dialer, line.IpVersion, now - span, now + 60_000, Math.Clamp(limit ?? 200, 1, 500), ct);
            IEnumerable<TraceRow> picked = direction is TraceDirections.Forward or TraceDirections.Reverse ? rows.Where(r => r.Direction == direction) : rows;
            return TypedResults.Json(new PageDto<TraceSummaryDto>([.. picked.Select(ToDto)], null), ApiJsonContext.Default.PageDtoTraceSummaryDto);
        });

    private static async Task<IResult> GetAsync(HttpContext http, LineService lines, ITraceStore store, long id, CancellationToken ct)
    {
        TraceRow? row = await store.GetAsync(id, ct);
        if (row is null)
        {
            return Problems.Create(http, MoShiroErrors.AgentNotFound, "trace not found");
        }

        // 能看到这条线路才能看它的 trace（被隐藏的线路只对已认证的访问者可见）
        string lineId = row.Listener.Value + "~" + row.Dialer.Value + (row.IpVersion == IpVersions.V6 ? "~ipv6" : "");
        Result<LineView> visible = await QueryHelpers.FindVisibleLineAsync(http, lines, lineId, ct);
        if (!visible.IsSuccess)
        {
            return Problems.Create(http, MoShiroErrors.AgentNotFound, "trace not found");
        }

        IReadOnlyList<TraceHop> hops = JsonSerializer.Deserialize(row.HopsJson, TraceJsonContext.Default.IReadOnlyListTraceHop) ?? [];
        return TypedResults.Json(new TraceDto(ToDto(row), [.. hops.Select(ToDto)]), ApiJsonContext.Default.TraceDto);
    }

    private static async Task<IResult> SubmitAsync(HttpContext http, AgentService agents, TraceJobs jobs, LoginRateLimiter limiter, BackendOptions options, TraceRequest request, CancellationToken ct)
    {
        bool trusted = PublicGuard.CanSeeHidden(http); // 已认证的访问者（管理员、只读令牌）不受访客限流
        if (!options.TraceEnabled || (!trusted && options.TracePublicPerMinute <= 0))
        {
            return Problems.Create(http, MoShiroErrors.ValidationFailed, "tracing from this site is switched off");
        }

        string? target = TraceJobs.NormalizeTarget(request.Target);
        if (target is null)
        {
            return Problems.From(http, ValidationError.Single("target", "must be a public IP address or a host name"));
        }

        if (string.IsNullOrWhiteSpace(request.AgentId) || await agents.GetAsync(new NodeId(request.AgentId), ct) is not { } agent
            || agent.Agent.Status != Fleet.Server.NodeStatus.Active || !(agent.Agent.PublicVisible || trusted))
        {
            return Problems.Create(http, MoShiroErrors.AgentNotFound, "agent not found");
        }

        if (!trusted && !limiter.TryAcquire("trace:" + http.ClientAddress(), out int retryAfter, options.TracePublicPerMinute))
        {
            return Problems.RetryAfter(http, new FleetError(MoShiroErrors.TooManyRequests, "too many traces from this address; try again later"), retryAfter);
        }

        Result<TraceJob> job = jobs.Submit(agent.Agent.Id, target);
        return job.TryGet(out TraceJob? created, out FleetError? error)
            ? TypedResults.Json(ToDto(created), ApiJsonContext.Default.TraceJobDto, statusCode: StatusCodes.Status202Accepted)
            : Problems.From(http, error);
    }

    private static IResult JobAsync(HttpContext http, TraceJobs jobs, string job_id) =>
        jobs.Get(job_id) is { } job
            ? TypedResults.Json(ToDto(job), ApiJsonContext.Default.TraceJobDto)
            : Problems.Create(http, MoShiroErrors.AgentNotFound, "trace job not found (finished jobs are kept for ten minutes)");

    private static string? LineName(string? line) => line is not null && RouteAnalyzer.LineNames.TryGetValue(line, out string? name) ? name : null;

    private static RouteHopDto ToDto(TraceHop h) => new(h.Ttl, h.RttMs, h.Lost, h.Line);

    private static TraceSummaryDto ToDto(TraceRow r) =>
        new(r.Id, Mappers.Time(r.AtMs), r.IpVersion, r.Direction, r.Source, r.Reached, RouteKey(r.Label), r.Line, LineName(r.Line), r.FinalRttMs);

    private static TraceJobDto ToDto(TraceJob j) =>
        new(j.Id, j.State, j.Agent.Value,
            j.Route is { } r ? new RouteDto(r.Reached, r.Line, LineName(r.Line), r.FinalRttMs, r.ElapsedMs, [.. r.Hops.Select(ToDto)]) : null,
            j.Error switch
            {
                null => null,
                "agent_offline" or "unsupported" or "busy" => j.Error,
                _ => "trace_failed",
            });

    private static string? RouteKey(string label) => label.Length == 0
        ? null
        : Convert.ToHexStringLower(HMACSHA256.HashData(RouteKeySecret, Encoding.UTF8.GetBytes(label)));
}
