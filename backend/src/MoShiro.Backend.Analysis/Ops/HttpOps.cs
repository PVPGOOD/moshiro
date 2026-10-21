using MoShiro.Protocol;

namespace MoShiro.Backend.Analysis;

/// <summary>http 请求的结果，编码与 Agent 的 <c>HttpOutcomes</c> 一致。</summary>
public enum HttpOutcome
{
    Ok = 0,
    Timeout = 1,
    Reset = 2,
    Tls = 3,
    Other = 4,
    Dns = 5,
    BadStatus = 6,
    Unsupported = 7,
    NotAllowed = 8,
}

/// <summary>http 流（req）的公共读法：权重 <c>w</c> 是这一行代表的网格间隔数（自适应降频后每次请求代表更长的时间）。</summary>
internal readonly struct HttpColumns
{
    public HttpColumns(RawStream stream)
    {
        Stream = stream;
        Ts = stream.Find("ts");
        Outcome = stream.Find("outcome");
        Weights = stream.Find("w");
    }

    public RawStream Stream { get; }

    public RawColumn? Ts { get; }

    public RawColumn? Outcome { get; }

    private RawColumn? Weights { get; }

    public bool Has => Ts is not null && Outcome is not null;

    public int Weight(int row) => Weights is not null && Weights.IsValid(row) ? (int)Math.Clamp(Weights.Values[row], 1, 65535) : 1;
}

/// <summary>成功率（分子是按权重累计的成功次数）或某种结果的次数。</summary>
internal sealed class HttpOutcomeOp : MetricOp
{
    private readonly HttpOutcome _code;
    private readonly bool _asRatio;

    public HttpOutcomeOp(HttpOutcome code, bool asRatio)
    {
        _code = code;
        _asRatio = asRatio;
    }

    public override string Signature => $"http_outcome/{_code}/{(_asRatio ? "ratio" : "count")}/1";

    public override void Evaluate(ChunkView view, RawStream stream, IObservationSink sink)
    {
        var c = new HttpColumns(stream);
        if (!c.Has)
        {
            return;
        }

        for (int i = 0; i < stream.Count; i++)
        {
            bool hit = c.Outcome!.Values[i] == (long)_code;
            long at = view.ColumnToUtcMs(c.Ts!, c.Ts!.Values[i]);
            if (_asRatio)
            {
                int w = c.Weight(i);
                sink.Emit(at, hit ? w : 0, w);
            }
            else if (hit)
            {
                sink.Emit(at, 1);
            }
        }
    }
}

/// <summary>一个阶段的耗时（毫秒）：只统计成功的请求，按权重累计，所以分位数是按时间平均的。</summary>
internal sealed class HttpPhaseMsOp : MetricOp
{
    private const int MaxRepeat = 256;

    private readonly string _column;

    public HttpPhaseMsOp(string column)
    {
        _column = column;
    }

    public override string Signature => $"http_phase_ms/{_column}/1";

    public override void Evaluate(ChunkView view, RawStream stream, IObservationSink sink)
    {
        var c = new HttpColumns(stream);
        RawColumn? column = stream.Find(_column);
        if (!c.Has || column is null)
        {
            return;
        }

        for (int i = 0; i < stream.Count; i++)
        {
            if (c.Outcome!.Values[i] != (long)HttpOutcome.Ok || !column.IsValid(i))
            {
                continue;
            }

            long at = view.ColumnToUtcMs(c.Ts!, c.Ts!.Values[i]);
            for (int k = Math.Min(c.Weight(i), MaxRepeat); k > 0; k--)
            {
                sink.Emit(at, column.Values[i] / 1000.0);
            }
        }
    }
}
