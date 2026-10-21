using System.Text.Json;
using MoShiro.Protocol;

namespace MoShiro.Backend.Analysis;

/// <summary>算子把观测值交给这里；窗口评估器负责按时间分桶。</summary>
public interface IObservationSink
{
    void Emit(long utcMs, double a, double b = 0);
}

/// <summary>
/// 原始块的列视图：按列名读取，并把 拨号方 / 监听方 各自的单调时钟换算成 UTC。
/// Agent 时钟 → UTC 使用块头的锚点；拨号方 时钟 → Agent 时钟使用估计的偏移。
/// </summary>
public sealed class ChunkView
{
    public ChunkView(RawChunk chunk)
    {
        Chunk = chunk;
    }

    public RawChunk Chunk { get; }

    public RawChunkHeader Header => Chunk.Header;

    public long AgentToUtcMs(long agentUs) => Header.Clock.UtcMs + FloorDiv(agentUs - Header.Clock.ListenerMonoUs, 1000);

    public long DialerToUtcMs(long dialerUs) => AgentToUtcMs(dialerUs + Header.Clock.DialerOffsetUs);

    public long ColumnToUtcMs(RawColumn column, long value) => column.Role == ColumnRole.TsDialer ? DialerToUtcMs(value) : AgentToUtcMs(value);

    public double ParamNumber(string name, double fallback) =>
        Header.Params.TryGetValue(name, out JsonElement v) && v.ValueKind == JsonValueKind.Number && v.TryGetDouble(out double d) ? d : fallback;

    public bool ParamBool(string name, bool fallback) =>
        Header.Params.TryGetValue(name, out JsonElement v) && v.ValueKind is JsonValueKind.True or JsonValueKind.False ? v.GetBoolean() : fallback;

    private static long FloorDiv(long a, long b) => (a / b) - ((a % b != 0 && (a < 0) != (b < 0)) ? 1 : 0);
}
