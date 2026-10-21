namespace MoShiro.Backend.Analysis;

/// <summary>TCP 指标：回显的 RTT 与卡顿、内核采样的重传、批量传输的吞吐。</summary>
public static class TcpMetrics
{
    private static readonly string[] s_tcpMsg = ["tcp_ping.msg"];
    private static readonly string[] s_tcpInfo = ["tcp_ping.tcp_info", "tcp_transfer.tcp_info"];
    private static readonly string[] s_bulkBytes = ["tcp_transfer.bytes"];

    public static readonly MetricDef Rtt = Metric.Histogram(
        "tcp.rtt", s_tcpMsg, Ops.Rtt, "TCP RTT", "Application-level echo round trip over TCP (includes retransmission delay).", Unit.Ms,
        [Stat.P50, Stat.P95, Stat.P99, Stat.P999, Stat.Max, Stat.Tail], good: 60, poor: 200);

    public static readonly MetricDef Slow = Metric.Ratio(
        "tcp.slow", s_tcpMsg, Ops.SlowShare(minSamples: 20), "TCP long-tail echoes",
        "Share of echoes slower than the long-tail threshold: max(1.8 x baseline, baseline + max(15 ms, 0.35 x baseline)), where the baseline is the median RTT of the same 10 s chunk.",
        good: 1, poor: 5);

    public static readonly MetricDef Stall = Metric.Counter(
        "tcp.stall", s_tcpMsg, Ops.Gap(GapOutput.Count, "rate_hz", thresholdMs: 100), "TCP stalls",
        "Arrival gaps longer than the expected interval plus 100 ms (head-of-line blocking).",
        new MetricExport("tcp.stall.per_min", Stat.PerMin, Unit.PerMin, 0.5, 5));

    public static readonly MetricDef StallMax = Metric.Max(
        "tcp.stall_max", s_tcpMsg, Ops.Gap(GapOutput.MaxMs, "rate_hz", thresholdMs: 100), "Longest TCP stall", "Longest stall in the period.", Unit.Ms, good: 200, poor: 1000);

    public static readonly MetricDef Retrans = Metric.Ratio(
        "tcp.retrans", s_tcpInfo, Ops.KernelDelta("retrans_total", "segs_out"), "TCP retransmissions", "Retransmitted segments as a share of segments sent (kernel counters).", good: 0.5, poor: 3);

    public static readonly MetricDef RetransUp = Metric.Ratio(
        "tcp.retrans.up", s_tcpInfo, Ops.KernelDelta("retrans_total", "segs_out", TcpSide.Forward), "TCP retransmissions (forward)",
        "Retransmitted segments as a share of segments sent by the 拨号方 (kernel counters): loss on the 拨号方 to Agent path.", good: 0.5, poor: 3);

    public static readonly MetricDef RetransDown = Metric.Ratio(
        "tcp.retrans.down", s_tcpInfo, Ops.KernelDelta("retrans_total", "segs_out", TcpSide.Return), "TCP retransmissions (return)",
        "Retransmitted segments as a share of segments sent by the Agent (kernel counters): loss on the Agent to 拨号方 path.", good: 0.5, poor: 3);

    public static readonly MetricDef Srtt = Metric.Histogram(
        "tcp.srtt", s_tcpInfo, Ops.Column("srtt_us", 0.001), "Kernel srtt", "Smoothed RTT sampled from the kernel.", Unit.Ms, [Stat.P95], good: 60, poor: 200);

    public static readonly MetricDef BulkRate = Metric.Histogram(
        "tcp.bulk.mbps", s_bulkBytes, Ops.BulkRate, "Bulk throughput", "Aggregate throughput of the bulk transfer streams.", Unit.Mbps,
        [Stat.P50, Stat.Mean, Stat.Max], Better.Higher);

    public static readonly MetricDef BulkPeak = Metric.Histogram(
        "tcp.bulk.peak", s_bulkBytes, Ops.BulkPeak, "Peak bulk throughput", "Best sustained 1 s throughput of the bulk transfer: how fast this line can go.", Unit.Mbps,
        [Stat.Max], Better.Higher);

    public static readonly MetricDef SamplesTcp = Metric.Counter(
        "n.tcp_ping", s_tcpMsg, Ops.RowCount, "tcp_ping samples", "Number of tcp_ping records.", new MetricExport("n.tcp_ping", Stat.Count, Unit.Count), Better.None);
}
