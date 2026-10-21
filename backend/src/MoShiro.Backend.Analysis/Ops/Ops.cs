namespace MoShiro.Backend.Analysis;

/// <summary>算子工厂：<c>Ops.Rtt</c>、<c>Ops.Loss(Dir.Up)</c> 等，供 <c>MetricDef</c> 声明使用。</summary>
public static class Ops
{
    public static MetricOp Rtt { get; } = new RttOp();

    public static MetricOp SlowShare(int minSamples) => new SlowShareOp(minSamples);

    public static MetricOp Loss(Dir dir) => new LossOp(dir);

    public static MetricOp OwdVar(Dir dir) => new OwdVarOp(dir);

    public static MetricOp LossRuns(Dir direction) => new LossRunsOp(direction);

    public static MetricOp LossRunMax(Dir direction) => new LossRunMaxOp(direction);

    public static MetricOp Reorder { get; } = new ReorderOp();

    public static MetricOp Dup { get; } = new DupOp();

    public static MetricOp Gap(GapOutput output, string expectedFrom, double thresholdMs) => new GapOp(output, expectedFrom, thresholdMs);

    public static MetricOp RowCount { get; } = new RowCountOp();

    public static MetricOp KernelDelta(string field, string over, TcpSide only = TcpSide.Both) => new KernelDeltaOp(field, over, only);

    public static MetricOp Column(string column, double scale) => new ColumnValueOp(column, scale);

    public static MetricOp BulkRate { get; } = new BulkRateOp();

    public static MetricOp BulkPeak { get; } = new BulkRateOp(windowMs: 1000);

    public static MetricOp PhaseMs(string column) => new PhaseMsOp(column);

    public static MetricOp OutcomeRatio(ConnectOutcome code) => new OutcomeOp(code, asRatio: true);

    public static MetricOp OutcomeCount(ConnectOutcome code) => new OutcomeOp(code, asRatio: false);

    public static MetricOp HttpSuccess { get; } = new HttpOutcomeOp(HttpOutcome.Ok, asRatio: true);

    public static MetricOp HttpOutcomeCount(HttpOutcome code) => new HttpOutcomeOp(code, asRatio: false);

    public static MetricOp HttpPhaseMs(string column) => new HttpPhaseMsOp(column);

    public static MetricOp HoldEvents(HoldEvent holdEvent) => new HoldEventOp(holdEvent);

    public static MetricOp HoldLifetime { get; } = new HoldLifetimeOp();

    public static MetricOp TrainLoss { get; } = new TrainLossOp();

    public static MetricOp TrainJitter { get; } = new TrainJitterOp();

    public static MetricOp TrainRate { get; } = new TrainRateOp();
}
