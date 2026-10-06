using Fleet.Core;
using MoShiro.Backend.Analysis;
using MoShiro.Protocol;

namespace MoShiro.Backend.Application;

/// <summary>
/// 从原始块重新计算一个窗口（持久路径与回填共用）：读取与窗口重叠的块 → 评估 → 取出窗口对应的累加器。
/// 完全由原始数据决定，所以重复执行结果相同（幂等）。
/// </summary>
public sealed class WindowComputer
{
    /// <summary>块最长 10 分钟，所以起点早于窗口 10 分钟的块不会与窗口重叠。</summary>
    private const long MaxChunkSpanMs = 600_000;

    private readonly IRawStore _raw;

    public WindowComputer(IRawStore raw)
    {
        _raw = raw;
    }

    public sealed record Computed(SortedDictionary<long, MetricSet> Buckets, bool AnyPartial, int ChunkCount);

    /// <summary>
    /// 在 [windowStart, windowEnd) 内按 <paramref name="bucketMs"/> 分桶评估；<paramref name="only"/> 不为空时只算这些指标。
    /// </summary>
    public async ValueTask<Computed> ComputeAsync(NodeId agent, string series, long windowStart, long windowEnd, long bucketMs, ISet<string>? only, CancellationToken ct)
    {
        IReadOnlyList<RawChunkMeta> metas = await _raw.FindAsync(
            new RawQuery(agent, series, FromMs: windowStart - MaxChunkSpanMs, ToMs: windowEnd, Limit: 2000), ct);
        var all = new SortedDictionary<long, MetricSet>();
        bool partial = false;
        int count = 0;
        foreach (RawChunkMeta meta in metas)
        {
            if (meta.TestId is not null || meta.StartTs + meta.DurationMs <= windowStart)
            {
                continue;
            }

            byte[]? bytes = await _raw.ReadAsync(meta, ct);
            if (bytes is null || !RawChunkCodec.Decode(bytes).TryGet(out RawChunk? chunk, out _))
            {
                continue;
            }

            count++;
            partial |= meta.Partial;
            WindowEvaluator.Default.Evaluate(chunk, bucketMs, all, only);
        }

        var inside = new SortedDictionary<long, MetricSet>();
        foreach ((long start, MetricSet set) in all)
        {
            if (start >= windowStart && start < windowEnd)
            {
                inside[start] = set;
            }
        }

        return new Computed(inside, partial, count);
    }
}
