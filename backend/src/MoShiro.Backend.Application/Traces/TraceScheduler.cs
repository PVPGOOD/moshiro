using System.Collections.Concurrent;
using System.Globalization;
using Microsoft.Extensions.Hosting;
using Microsoft.Extensions.Logging;
using MoShiro.Protocol;

namespace MoShiro.Backend.Application;

/// <summary>
/// 自动 trace 的定时部分：高峰时段（本地时间，默认早 8–10、晚 19–23）每条线路每 15 分钟一次，平时每小时一次作对照；
/// 每条线路的两个方向（见 <see cref="TraceService.TraceLineAsync"/>）。质量变差时的触发见 <see cref="TraceTriggers"/>。
/// </summary>
public sealed partial class TraceScheduler : BackgroundService
{
    private static readonly TimeSpan s_startupDelay = TimeSpan.FromMinutes(3);
    private static readonly TimeSpan s_tick = TimeSpan.FromMinutes(1);

    private readonly TraceService _traces;
    private readonly LineService _lines;
    private readonly BackendOptions _options;
    private readonly TimeProvider _time;
    private readonly ILogger<TraceScheduler> _log;
    private readonly ConcurrentDictionary<string, long> _last = new();

    public TraceScheduler(TraceService traces, LineService lines, BackendOptions options, TimeProvider time, ILogger<TraceScheduler> log)
    {
        _traces = traces;
        _lines = lines;
        _options = options;
        _time = time;
        _log = log;
    }

    /// <summary>这一刻是不是高峰时段：<c>HH:mm-HH:mm</c>，多个用分号分开；跨零点的（22:00-02:00）也认。</summary>
    public static bool InPeak(string windows, DateTimeOffset utcNow, int utcOffsetHours)
    {
        TimeSpan local = utcNow.ToOffset(TimeSpan.FromHours(utcOffsetHours)).TimeOfDay;
        foreach (string window in windows.Split(';', StringSplitOptions.RemoveEmptyEntries | StringSplitOptions.TrimEntries))
        {
            string[] ends = window.Split('-', 2, StringSplitOptions.TrimEntries);
            if (ends.Length == 2 && TimeSpan.TryParseExact(ends[0], @"h\:mm", CultureInfo.InvariantCulture, out TimeSpan start) && TimeSpan.TryParseExact(ends[1], @"h\:mm", CultureInfo.InvariantCulture, out TimeSpan end))
            {
                if (start <= end ? local >= start && local < end : local >= start || local < end)
                {
                    return true;
                }
            }
        }

        return false;
    }

    protected override async Task ExecuteAsync(CancellationToken stoppingToken)
    {
        try
        {
            await Task.Delay(s_startupDelay, _time, stoppingToken);
            using var timer = new PeriodicTimer(s_tick, _time);
            do
            {
                try
                {
                    await RunOnceAsync(stoppingToken);
                }
                catch (Exception ex) when (ex is not OperationCanceledException)
                {
                    Failed(ex);
                }
            }
            while (await timer.WaitForNextTickAsync(stoppingToken));
        }
        catch (OperationCanceledException)
        {
            // 后端正在停止
        }
    }

    /// <summary>到点的线路各 trace 一次；返回 trace 了几条线路。</summary>
    public async Task<int> RunOnceAsync(CancellationToken ct)
    {
        if (!_traces.Enabled)
        {
            return 0;
        }

        DateTimeOffset now = _time.GetUtcNow();
        bool peak = InPeak(_options.TracePeakWindows, now, _options.TraceUtcOffsetHours);
        int minutes = peak ? _options.TracePeakIntervalMinutes : _options.TraceBaselineIntervalMinutes;
        if (minutes <= 0)
        {
            return 0;
        }

        long nowMs = now.ToUnixTimeMilliseconds();
        string source = peak ? TraceSources.Peak : TraceSources.Baseline;
        IReadOnlyList<LineView> lines = await _lines.ListAsync(a => a.Agent.Status == Fleet.Server.NodeStatus.Active, ct);
        LineView[] due = [.. lines.Where(l => l.Connected && nowMs - _last.GetValueOrDefault(l.Key.Id) >= (minutes * 60_000L) - 5_000)];
        foreach (LineView line in due)
        {
            _last[line.Key.Id] = nowMs;
        }

        // 一条一条来：每个节点同时只接两个 trace，线路多了排队比并发更稳
        await Parallel.ForEachAsync(due, new ParallelOptions { MaxDegreeOfParallelism = 3, CancellationToken = ct }, async (line, token) =>
        {
            try
            {
                await _traces.TraceLineAsync(line, source, token);
            }
            catch (Exception ex) when (ex is not OperationCanceledException)
            {
                Failed(ex);
            }
        });
        return due.Length;
    }

    [LoggerMessage(Level = LogLevel.Warning, Message = "the scheduled trace pass failed")]
    private partial void Failed(Exception exception);
}

/// <summary>质量变差时的 trace：节点上报的状态变化里，自适应进入活跃（持续丢包）或 RTT 高于基线，就 trace 这条线路（有冷却，见 <see cref="TraceService.ShouldTraceOnDegradation"/>）。</summary>
public sealed class TraceTriggers
{
    private readonly TraceService _traces;
    private readonly LineService _lines;

    public TraceTriggers(TraceService traces, LineService lines)
    {
        _traces = traces;
        _lines = lines;
    }

    /// <summary>是不是「变差」：进入活跃或 RTT 高于基线。</summary>
    public static bool IsDegradation(RateChange change) => change.To == "active" || change.Reason == "rtt above baseline";

    public void OnRateChange(string reporter, RateChange change)
    {
        if (!_traces.Enabled || change.Listener is not { Length: > 0 } listener || !IsDegradation(change))
        {
            return;
        }

        string version = change.IpVersion ?? IpVersions.V4;
        string key = listener + "~" + reporter + (version == IpVersions.V6 ? "~ipv6" : "");
        if (!_traces.ShouldTraceOnDegradation(key))
        {
            return;
        }

        _ = Task.Run(async () =>
        {
            Fleet.Core.Result<LineView> line = await _lines.ResolveAsync(key, CancellationToken.None);
            if (line.IsSuccess)
            {
                await _traces.TraceLineAsync(line.Value, TraceSources.Quality, CancellationToken.None);
            }
        });
    }
}
