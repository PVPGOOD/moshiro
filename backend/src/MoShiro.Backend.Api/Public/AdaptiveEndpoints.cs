using Fleet.Core;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Http;
using Microsoft.AspNetCore.Routing;
using MoShiro.Backend.Application;
using MoShiro.Protocol;

namespace MoShiro.Backend.Api;

/// <summary>自适应探测频率的审计：一条线路在一段时间里每种采集方法各状态占多久、平均频率多少，以及每一次状态变化和原因。</summary>
public static class AdaptiveEndpoints
{
    private const string Tag = "public";
    private const long MaxRangeMs = 30 * Steps.Day;
    private const int MaxBuckets = 1000;

    public static void Map(RouteGroupBuilder group) =>
        group.MapGet("/lines/{line_id}/adaptive", AdaptiveAsync)
            .Api("lines_adaptive", "Adaptive probe-rate states of one line over time (audit)", Tag)
            .Returns<AdaptiveDto>().ProducesProblems(403, 404, 422, 503);

    private static Task<IResult> AdaptiveAsync(
        HttpContext http, LineService lines, AdaptiveAuditService audit, TimeProvider time, string line_id, string? range, DateTimeOffset? from, DateTimeOffset? to, string? step) =>
        QueryHelpers.GuardedAsync(http, async ct =>
        {
            Result<LineView> found = await QueryHelpers.FindVisibleLineAsync(http, lines, line_id, ct);
            if (!found.TryGet(out LineView? view, out FleetError? error))
            {
                return Problems.From(http, error);
            }

            long now = time.GetUtcNow().ToUnixTimeMilliseconds();
            long toMs = to?.ToUnixTimeMilliseconds() ?? now;
            long spanMs;
            if (from is { } start)
            {
                spanMs = toMs - start.ToUnixTimeMilliseconds();
            }
            else if (!RangeResolver.TryParseSpan(range ?? "48h", out spanMs))
            {
                return Problems.From(http, ValidationError.Single("range", "must look like 48h or 7d"));
            }

            if (spanMs <= 0 || spanMs > MaxRangeMs)
            {
                return Problems.From(http, ValidationError.Single("range", "must be between 1 minute and 30 days"));
            }

            long stepMs = Steps.Hour;
            if (step is not null && (!RangeResolver.TryParseSpan(step, out stepMs) || stepMs < Steps.Minute))
            {
                return Problems.From(http, ValidationError.Single("step", "must look like 15m or 1h"));
            }

            if (spanMs / stepMs > MaxBuckets)
            {
                return Problems.From(http, ValidationError.Single("step", $"too fine for this range (at most {MaxBuckets} buckets)"));
            }

            long fromMs = toMs - spanMs;
            AdaptiveResult result = await audit.GetAsync(view.Key, fromMs, toMs, stepMs, ct);
            var dto = new AdaptiveDto(
                view.Key.Id, Mappers.Time(result.FromMs), Mappers.Time(result.ToMs), Steps.Format(result.StepMs),
                [.. result.Kinds.Select(k => new AdaptiveKindDto(k.Kind, [.. k.Buckets.Select(b => new AdaptiveBucketDto(Mappers.Time(b.StartMs), b.QuietSeconds, b.WatchSeconds, b.ActiveSeconds, b.DeadSeconds, b.AverageHz, b.Changes, b.MaxLossPct))]))],
                [.. result.Changes.Select(c => new AdaptiveChangeDto(Mappers.Time(c.AtMs), c.Kind, c.From, c.To, c.Hz, c.Reason, c.LossPct, c.Sent, c.Lost))]);
            return TypedResults.Json(dto, ApiJsonContext.Default.AdaptiveDto);
        });
}
