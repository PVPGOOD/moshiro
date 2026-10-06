using System.Text.Json;
using MoShiro.Protocol;

namespace MoShiro.Backend.Analysis;

/// <summary>算子把观测值交给这里；窗口评估器负责按时间分桶。</summary>
public interface IObservationSink
{
    void Emit(long utcMs, double a, double b = 0);
}

/// <summary>
/// 原始块的列视图：按列名读取，并把 Probe / Agent 各自的单调时钟换算成 UTC。
/// Agent 时钟 → UTC 使用块头的锚点；Probe 时钟 → Agent 时钟使用估计的偏移。
/// </summary>
public sealed class ChunkView
{
    public ChunkView(RawChunk chunk)
    {
        Chunk = chunk;
    }

    public RawChunk Chunk { get; }

    public RawChunkHeader Header => Chunk.Header;

    public long AgentToUtcMs(long agentUs) => Header.Clock.UtcMs + FloorDiv(agentUs - Header.Clock.AgentMonoUs, 1000);

    public long ProbeToUtcMs(long probeUs) => AgentToUtcMs(probeUs + Header.Clock.ProbeOffsetUs);

    public long ColumnToUtcMs(RawColumn column, long value) => column.Role == ColumnRole.TsProbe ? ProbeToUtcMs(value) : AgentToUtcMs(value);

    public double ParamNumber(string name, double fallback) =>
        Header.Params.TryGetValue(name, out JsonElement v) && v.ValueKind == JsonValueKind.Number && v.TryGetDouble(out double d) ? d : fallback;

    private static long FloorDiv(long a, long b) => (a / b) - ((a % b != 0 && (a < 0) != (b < 0)) ? 1 : 0);
}
