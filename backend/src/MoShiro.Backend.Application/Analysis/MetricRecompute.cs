using Fleet.Core;
using Microsoft.Extensions.Hosting;
using Microsoft.Extensions.Logging;
using MoShiro.Backend.Analysis;

namespace MoShiro.Backend.Application;

public sealed record RecomputeProgress(string State, IReadOnlyList<string> Metrics, long WindowsDone, long WindowsTotal, long? FromMs, long? ToMs);

/// <summary>
/// 指标版本与回填：每个 <see cref="MetricDef"/> 有指纹（声明内容 + 算子签名）。启动时与 metric_versions 比对，
/// 发现新增或变化的指标，就在保留期内的原始数据上重新计算这些指标（低优先级、限速），完成后记录新指纹。
/// 回填结果只替换这些指标，其他指标保持不变；超出原始数据保留期的历史保留旧口径。
/// </summary>
public sealed partial class MetricRecompute : BackgroundService
{
    private static readonly TimeSpan s_pause = TimeSpan.FromMilliseconds(5);

    private readonly IMetricStore _metrics;
    private readonly IRawStore _raw;
    private readonly WindowComputer _computer;
    private readonly AnalysisScheduler _scheduler;
    private readonly BackendOptions _options;
    private readonly TimeProvider _time;
    private readonly ILogger<MetricRecompute> _logger;
    private RecomputeProgress _progress = new("idle", [], 0, 0, null, null);

    public MetricRecompute(IMetricStore metrics, IRawStore raw, WindowComputer computer, AnalysisScheduler scheduler, BackendOptions options, TimeProvider time, ILogger<MetricRecompute> logger)
    {
        _metrics = metrics;
        _raw = raw;
        _computer = computer;
        _scheduler = scheduler;
        _options = options;
        _time = time;
        _logger = logger;
    }

    public RecomputeProgress Progress => Volatile.Read(ref _progress);

    protected override async Task ExecuteAsync(CancellationToken stoppingToken)
    {
        try
        {
            await RunAsync(stoppingToken);
        }
        catch (OperationCanceledException) when (stoppingToken.IsCancellationRequested)
        {
            // 正常停止
        }
        catch (Exception ex)
        {
            LogFailed(ex);
            Volatile.Write(ref _progress, Progress with { State = "failed" });
        }
    }

    /// <summary>比对指纹并回填（也供测试直接调用）。</summary>
    public async Task RunAsync(CancellationToken ct)
    {
        IReadOnlyList<MetricVersionRecord> known = await _metrics.GetVersionsAsync(ct);
        var knownById = known.ToDictionary(k => k.MetricId, k => k.Fingerprint, StringComparer.Ordinal);
        List<MetricDef> changed = [.. MetricRegistry.All.Where(m => !knownById.TryGetValue(m.Id, out string? fp) || fp != m.Fingerprint)];
        if (changed.Count == 0)
        {
            Volatile.Write(ref _progress, new RecomputeProgress("idle", [], 0, 0, null, null));
            return;
        }

        long now = _time.GetUtcNow().ToUnixTimeMilliseconds();
        long from = now - (long)TimeSpan.FromDays(_options.RawRetentionDays).TotalMilliseconds;
        HashSet<string> ids = [.. changed.Select(m => m.Id)];
        IReadOnlyList<(NodeId AgentId, string Series)> series = await _raw.ListSeriesAsync(from, now, ct);

        // 先数一遍窗口，用于进度
        var plan = new List<(NodeId Agent, string Series, List<long> Windows)>();
        long total = 0;
        foreach ((NodeId agent, string seriesId) in series)
        {
            List<long> windows = await ListWindowsAsync(agent, seriesId, from, now, ct);
            plan.Add((agent, seriesId, windows));
            total += windows.Count;
        }

        Volatile.Write(ref _progress, new RecomputeProgress("running", [.. ids], 0, total, from, now));
        long done = 0;
        long tenSecondsFloor = now - (long)TimeSpan.FromHours(_options.Metric10sRetentionHours).TotalMilliseconds;
        foreach ((NodeId agent, string seriesId, List<long> windows) in plan)
        {
            foreach (long window in windows)
            {
                ct.ThrowIfCancellationRequested();
                await RecomputeWindowAsync(agent, seriesId, window, ids, window >= tenSecondsFloor, ct);
                Volatile.Write(ref _progress, new RecomputeProgress("running", [.. ids], ++done, total, from, now));
                await Task.Delay(s_pause, _time, ct);
            }
        }

        foreach (MetricDef metric in changed)
        {
            await _metrics.SetVersionAsync(new MetricVersionRecord(metric.Id, metric.Fingerprint, null, null), ct);
        }

        Volatile.Write(ref _progress, new RecomputeProgress("done", [.. ids], done, total, from, now));
    }

    private async ValueTask<List<long>> ListWindowsAsync(NodeId agent, string series, long from, long to, CancellationToken ct)
    {
        long minute = MetricLevel.M1.WidthMs();
        var windows = new SortedSet<long>();
        long? cursor = null;
        while (true)
        {
            IReadOnlyList<RawChunkMeta> page = await _raw.FindAsync(new RawQuery(agent, series, FromMs: from, ToMs: to, AfterStartTs: cursor, Limit: 500), ct);
            foreach (RawChunkMeta meta in page.Where(m => m.TestId is null))
            {
                for (long w = Math.DivRem(meta.StartTs, minute, out _) * minute; w <= meta.StartTs + meta.DurationMs; w += minute)
                {
                    windows.Add(w);
                }
            }

            if (page.Count < 500)
            {
                return [.. windows];
            }

            cursor = page[^1].StartTs;
        }
    }

    private async ValueTask RecomputeWindowAsync(NodeId agent, string series, long window, ISet<string> only, bool includeTenSeconds, CancellationToken ct)
    {
        long minute = MetricLevel.M1.WidthMs();
        if (includeTenSeconds)
        {
            WindowComputer.Computed ten = await _computer.ComputeAsync(agent, series, window, window + minute, MetricLevel.S10.WidthMs(), only, ct);
            if (ten.Buckets.Count > 0)
            {
                await _metrics.PatchAsync(
                    MetricLevel.S10,
                    [.. ten.Buckets.Select(b => new MetricRow(agent, series, b.Key, ten.AnyPartial, AccumulatorCodec.Encode(b.Value)))],
                    (IReadOnlySet<string>)only, ct);
            }
        }

        WindowComputer.Computed one = await _computer.ComputeAsync(agent, series, window, window + minute, minute, only, ct);
        if (one.Buckets.TryGetValue(window, out MetricSet? set))
        {
            await _metrics.PatchAsync(MetricLevel.M1, [new MetricRow(agent, series, window, one.AnyPartial, AccumulatorCodec.Encode(set))], (IReadOnlySet<string>)only, ct);
            await _scheduler.MarkUpperLevelsAsync(agent, series, window, ct);
        }
    }

    [LoggerMessage(Level = LogLevel.Error, Message = "metric recompute failed")]
    private partial void LogFailed(Exception exception);
}
