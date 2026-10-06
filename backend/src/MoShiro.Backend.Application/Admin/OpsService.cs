using System.Globalization;
using System.Text;

namespace MoShiro.Backend.Application;

/// <summary>运维：健康检查和 Prometheus 指标（在线数、块入库速率、分析队列长度、重算进度、磁盘占用、SSE 连接数）。</summary>
public sealed class OpsService
{
    private readonly IStorageHealth _health;
    private readonly IMetricStore _metrics;
    private readonly IRawStore _raw;
    private readonly IAgentGateway _gateway;
    private readonly BackendCounters _counters;
    private readonly MetricRecompute _recompute;

    public OpsService(IStorageHealth health, IMetricStore metrics, IRawStore raw, IAgentGateway gateway, BackendCounters counters, MetricRecompute recompute)
    {
        _health = health;
        _metrics = metrics;
        _raw = raw;
        _gateway = gateway;
        _counters = counters;
        _recompute = recompute;
    }

    public ValueTask<StorageHealth> HealthAsync(CancellationToken ct) => _health.CheckAsync(ct);

    public RecomputeProgress RecomputeProgress => _recompute.Progress;

    public ValueTask<int> QueueLengthAsync(CancellationToken ct) => _metrics.QueueLengthAsync(ct);

    public async ValueTask<string> RenderPrometheusAsync(CancellationToken ct)
    {
        var text = new StringBuilder();
        void Metric(string name, string help, double value, string type = "gauge")
        {
            text.Append("# HELP ").Append(name).Append(' ').AppendLine(help);
            text.Append("# TYPE ").Append(name).Append(' ').AppendLine(type);
            text.Append(name).Append(' ').AppendLine(value.ToString(CultureInfo.InvariantCulture));
        }

        RecomputeProgress progress = _recompute.Progress;
        Metric("moshiro_agents_online", "Agents with an open control connection.", _gateway.OnlineAgents.Count);
        Metric("moshiro_chunks_ingested_total", "Raw chunks stored.", _counters.ChunksIngested, "counter");
        Metric("moshiro_chunks_duplicate_total", "Raw chunks received more than once.", _counters.ChunksDuplicate, "counter");
        Metric("moshiro_chunks_discarded_total", "Raw chunks rejected as invalid.", _counters.ChunksDiscarded, "counter");
        Metric("moshiro_ingest_bytes_total", "Bytes of raw chunks stored.", _counters.BytesIngested, "counter");
        Metric("moshiro_windows_analyzed_total", "Minute windows computed.", _counters.WindowsAnalyzed, "counter");
        Metric("moshiro_analysis_queue_length", "Minute windows waiting to be computed.", await _metrics.QueueLengthAsync(ct));
        Metric("moshiro_recompute_windows_done", "Windows recomputed by the current backfill.", progress.WindowsDone);
        Metric("moshiro_recompute_windows_total", "Windows to recompute in the current backfill.", progress.WindowsTotal);
        Metric("moshiro_raw_bytes", "Disk used by raw segment files.", _raw.TotalBytes);
        Metric("moshiro_sse_connections", "Open server-sent event connections.", _counters.SseConnections);
        return text.ToString();
    }
}
