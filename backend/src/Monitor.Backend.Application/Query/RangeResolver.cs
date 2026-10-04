using System.Globalization;
using System.Text.RegularExpressions;
using Fleet.Core;
using Monitor.Protocol;

namespace Monitor.Backend.Application;

/// <param name="Anchor"><c>now</c>（默认）或 <c>latest</c>：相对时间段（<c>range=</c>）以当前时间还是以这条线路最后一个样本为终点。后者让离线的线路显示它最后一段数据，而不是空图。</param>
public sealed record RangeRequest(string? Range, DateTimeOffset? From, DateTimeOffset? To, string? Step, string? TimeZone, string? Anchor = null);

/// <summary>对齐之后的查询时间段：<c>[FromMs, ToMs)</c>，区间内每个桶宽 <see cref="StepMs"/>。</summary>
public sealed record QueryRange(long FromMs, long ToMs, long StepMs, bool IsRelative, long RequestedFromMs, long RequestedToMs)
{
    public int Points => (int)((ToMs - FromMs) / StepMs);

    public bool FirstPartial => RequestedFromMs != FromMs;

    public bool LastPartial => RequestedToMs != ToMs;

    public QueryRange WithStep(long step) => this with { StepMs = step, FromMs = Steps.FloorTo(RequestedFromMs, step), ToMs = Steps.CeilTo(RequestedToMs, step) };
}

/// <summary>range 或 from/to 与 step → 对齐后的桶序列。</summary>
public sealed partial class RangeResolver
{
    private const long MaxSpanMs = 400 * Steps.Day;

    private readonly BackendOptions _options;

    public RangeResolver(BackendOptions options)
    {
        _options = options;
    }

    public Result<QueryRange> Resolve(RangeRequest request, long nowMs, string defaultRange = "5m")
    {
        // 目前所有分桶都按 UTC 对齐；其他时区（例如“按天”从本地零点切分）还没有实现，明确拒绝而不是悄悄忽略
        if (!string.IsNullOrEmpty(request.TimeZone) && !request.TimeZone.Equals("UTC", StringComparison.OrdinalIgnoreCase) && request.TimeZone != "Z")
        {
            return ValidationError.Fail<QueryRange>("tz", "only UTC is supported at the moment");
        }

        if (request.Anchor is not null && !request.Anchor.Equals("now", StringComparison.OrdinalIgnoreCase) && !request.Anchor.Equals("latest", StringComparison.OrdinalIgnoreCase))
        {
            return ValidationError.Fail<QueryRange>("anchor", "must be now or latest");
        }

        if (request.Range is not null && (request.From is not null || request.To is not null))
        {
            return ValidationError.Fail<QueryRange>("range", "is mutually exclusive with from and to");
        }

        long from;
        long to;
        bool relative;
        if (request.From is not null || request.To is not null)
        {
            to = request.To?.ToUnixTimeMilliseconds() ?? nowMs;
            from = request.From?.ToUnixTimeMilliseconds() ?? (to - Steps.Hour);
            relative = request.To is null;
        }
        else
        {
            if (!TryParseSpan(request.Range ?? defaultRange, out long span))
            {
                return Result<QueryRange>.Fail(MonitorErrors.InvalidRange, "range must look like 5m, 6h or 7d");
            }

            to = nowMs;
            from = nowMs - span;
            relative = true;
        }

        if (from >= to)
        {
            return Result<QueryRange>.Fail(MonitorErrors.InvalidRange, "from must be earlier than to");
        }

        if (to - from > MaxSpanMs)
        {
            return Result<QueryRange>.Fail(MonitorErrors.RangeTooLarge, "the range is longer than 400 days");
        }

        long step;
        if (request.Step is null or "auto")
        {
            step = Steps.Auto(to - from);
        }
        else if (!Steps.TryParse(request.Step, out step))
        {
            return Result<QueryRange>.Fail(MonitorErrors.InvalidStep, "step must be one of: " + string.Join(", ", Steps.Common.Select(Steps.Format)));
        }

        var range = new QueryRange(Steps.FloorTo(from, step), Steps.CeilTo(to, step), step, relative, from, to);
        if (range.Points > _options.MaxPointsPerSeries)
        {
            long suggested = Steps.Common.FirstOrDefault(s => (Steps.CeilTo(to, s) - Steps.FloorTo(from, s)) / s <= _options.MaxPointsPerSeries, Steps.Day);
            return Result<QueryRange>.Fail(MonitorErrors.RangeTooLarge, $"{range.Points} points exceed the limit of {_options.MaxPointsPerSeries}; use step={Steps.Format(suggested)} or a shorter range");
        }

        return Result<QueryRange>.Ok(range);
    }

    public static bool TryParseSpan(string text, out long ms)
    {
        ms = 0;
        Match m = SpanPattern().Match(text);
        if (!m.Success || !long.TryParse(m.Groups[1].ValueSpan, NumberStyles.None, CultureInfo.InvariantCulture, out long n) || n <= 0)
        {
            return false;
        }

        long unit = m.Groups[2].Value switch
        {
            "s" => Steps.Second,
            "m" => Steps.Minute,
            "h" => Steps.Hour,
            _ => Steps.Day,
        };
        if (n > MaxSpanMs / unit)
        {
            return false;
        }

        ms = n * unit;
        return true;
    }

    [GeneratedRegex(@"^(\d{1,6})([smhd])$")]
    private static partial Regex SpanPattern();
}
