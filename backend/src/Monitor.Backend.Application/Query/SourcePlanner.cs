namespace Monitor.Backend.Application;

public enum DataSource
{
    Hot,
    S10,
    M1,
    M5,
    H1,
    Raw,
}

public sealed record SourcePlan(DataSource Source, long LevelWidthMs, long StepMs, bool Degraded)
{
    public string Name => Source switch
    {
        DataSource.Hot => "hot",
        DataSource.S10 => "10s",
        DataSource.M1 => "1m",
        DataSource.M5 => "5m",
        DataSource.H1 => "1h",
        _ => "raw",
    };
}

/// <summary>
/// 选择数据源：在“覆盖该时间段”并且“粒度能整除步长”的各层中选最粗的一层，再把累加器按步长现场合并。
/// 没有这样的层时：区间 ≤ 15 分钟且步长 < 10 s，从原始块现算；否则降级为可用的最细层并标记 degraded。
/// </summary>
public sealed class SourcePlanner
{
    public const long RawComputeMaxSpanMs = 15 * Steps.Minute;

    private readonly BackendOptions _options;

    public SourcePlanner(BackendOptions options)
    {
        _options = options;
    }

    public SourcePlan Plan(QueryRange range, long nowMs, bool hotReady)
    {
        long from = range.RequestedFromMs;
        long step = range.StepMs;

        // 由粗到细
        (DataSource Source, long Width, bool Available)[] levels =
        [
            (DataSource.H1, Steps.Hour, true),
            (DataSource.M5, 5 * Steps.Minute, from >= nowMs - (long)_options.Metric5mRetentionDays * Steps.Day),
            (DataSource.M1, Steps.Minute, from >= nowMs - (long)_options.Metric1mRetentionDays * Steps.Day),
            (DataSource.S10, 10 * Steps.Second, from >= nowMs - (long)_options.Metric10sRetentionHours * Steps.Hour),
            (DataSource.Hot, Steps.Second, hotReady && from >= nowMs - Steps.Hour),
        ];

        foreach ((DataSource source, long width, bool available) in levels)
        {
            if (available && step % width == 0)
            {
                return new SourcePlan(source, width, step, false);
            }
        }

        bool rawAvailable = from >= nowMs - (long)_options.RawRetentionDays * Steps.Day;
        if (rawAvailable && step < 10 * Steps.Second && range.ToMs - range.FromMs <= RawComputeMaxSpanMs)
        {
            return new SourcePlan(DataSource.Raw, step, step, false);
        }

        // 降级：可用的最细层，步长上调到该层宽度的整数倍
        foreach ((DataSource source, long width, bool available) in levels.Reverse())
        {
            if (available)
            {
                return new SourcePlan(source, width, Steps.Snap(step, width), true);
            }
        }

        return new SourcePlan(DataSource.H1, Steps.Hour, Steps.Snap(step, Steps.Hour), true);
    }
}
