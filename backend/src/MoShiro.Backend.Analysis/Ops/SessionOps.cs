using MoShiro.Protocol;

namespace MoShiro.Backend.Analysis;

/// <summary>tcp_info 流的辅助：<c>side</c> 为 0 表示 拨号方 一侧记录（拨号方 时钟），否则为 Agent 一侧。</summary>
internal static class TcpInfoTime
{
    public static long ToUtcMs(ChunkView view, RawColumn ts, RawColumn? side, int row) =>
        side is not null && side.Values[row] == 0 ? view.DialerToUtcMs(ts.Values[row]) : view.AgentToUtcMs(ts.Values[row]);
}

/// <summary>哪一侧的内核采样：拨号方 一侧发出的段走去程（拨号方到 Agent），Agent 一侧发出的段走回程。</summary>
public enum TcpSide
{
    Both,
    Forward,
    Return,
}

/// <summary>
/// 两次采样之间累计计数的差值（分子）与另一个累计计数的差值（分母），按 (side, conn) 分别计算；旧数据没有 conn 时按 side 计算。
/// 只取一侧时，另一侧的行整个跳过（基线也不记），所以去程和回程的重传各自只由自己这一侧发出的段算出。
/// </summary>
internal sealed class KernelDeltaOp : MetricOp
{
    private readonly string _field;
    private readonly string _over;
    private readonly TcpSide _only;

    public KernelDeltaOp(string field, string over, TcpSide only = TcpSide.Both)
    {
        _field = field;
        _over = over;
        _only = only;
    }

    public override string Signature => _only == TcpSide.Both ? $"kernel_delta/{_field}/{_over}/2" : $"kernel_delta/{_field}/{_over}/{_only}/2";

    public override void Evaluate(ChunkView view, RawStream stream, IObservationSink sink)
    {
        RawColumn? ts = stream.Find("ts");
        RawColumn? side = stream.Find("side");
        RawColumn? connection = stream.Find("conn");
        RawColumn? field = stream.Find(_field);
        RawColumn? over = stream.Find(_over);
        if (ts is null || field is null || over is null)
        {
            return;
        }

        var last = new Dictionary<(long Side, long Connection), (long Ts, long Field, long Over)>();
        for (int i = 0; i < stream.Count; i++)
        {
            if (!ts.IsValid(i) || !field.IsValid(i) || !over.IsValid(i))
            {
                continue;
            }

            long rowSide = side?.Values[i] ?? 0;
            if ((_only == TcpSide.Forward && rowSide != 0) || (_only == TcpSide.Return && rowSide == 0))
            {
                continue;
            }

            var key = (rowSide, connection?.IsValid(i) == true ? connection.Values[i] : 0);
            if (last.TryGetValue(key, out (long Ts, long Field, long Over) previous))
            {
                // Ignore delayed/duplicate samples without replacing the newer baseline.
                if (ts.Values[i] <= previous.Ts)
                {
                    continue;
                }

                // Either counter falling means reset/wrap: discard the whole
                // interval rather than mixing a new numerator with an old denominator.
                long dField = field.Values[i] - previous.Field;
                long dOver = over.Values[i] - previous.Over;
                if (dField >= 0 && dOver > 0)
                {
                    sink.Emit(TcpInfoTime.ToUtcMs(view, ts, side, i), dField, dOver);
                }
            }

            last[key] = (ts.Values[i], field.Values[i], over.Values[i]);
        }
    }
}

/// <summary>直接取某一列的值并乘以系数（例如 srtt_us × 0.001 得到毫秒）。</summary>
internal sealed class ColumnValueOp : MetricOp
{
    private readonly string _column;
    private readonly double _scale;

    public ColumnValueOp(string column, double scale)
    {
        _column = column;
        _scale = scale;
    }

    public override string Signature => $"column/{_column}/{_scale}/1";

    public override void Evaluate(ChunkView view, RawStream stream, IObservationSink sink)
    {
        RawColumn? ts = stream.Find("ts");
        RawColumn? side = stream.Find("side");
        RawColumn? column = stream.Find(_column);
        if (ts is null || column is null)
        {
            return;
        }

        for (int i = 0; i < stream.Count; i++)
        {
            if (column.IsValid(i))
            {
                sink.Emit(TcpInfoTime.ToUtcMs(view, ts, side, i), column.Values[i] * _scale);
            }
        }
    }
}

/// <summary>
/// 批量传输的吞吐：每个采样间隔内所有连接的字节增量之和，换算成 Mbit/s。
/// <c>windowMs</c> 大于采样间隔时，输出的是滑动窗口（只在窗口填满之后）的平均吞吐：取最大值就是"持续了这么久的最好吞吐"，
/// 不受慢启动和单个间隔抖动的影响。
/// </summary>
internal sealed class BulkRateOp : MetricOp
{
    private readonly int _windowMs;

    public BulkRateOp(int windowMs = 0)
    {
        _windowMs = windowMs;
    }

    public override string Signature => $"bulk_rate/{_windowMs}/2";

    public override void Evaluate(ChunkView view, RawStream stream, IObservationSink sink)
    {
        RawColumn? ts = stream.Find("ts");
        RawColumn? conn = stream.Find("conn");
        RawColumn? bytes = stream.Find("bytes");
        if (ts is null || conn is null || bytes is null)
        {
            return;
        }

        double sampleMs = Math.Max(1, view.ParamNumber("sample_ms", 100));
        long binUs = (long)(sampleMs * 1000);
        var last = new Dictionary<long, long>();
        var bins = new SortedDictionary<long, double>();
        for (int i = 0; i < stream.Count; i++)
        {
            long key = conn.Values[i];
            if (last.TryGetValue(key, out long previous) && bytes.Values[i] >= previous)
            {
                long bin = ts.Values[i] / binUs;
                bins[bin] = bins.GetValueOrDefault(bin) + (bytes.Values[i] - previous);
            }

            last[key] = bytes.Values[i];
        }

        if (bins.Count == 0)
        {
            return;
        }

        long width = Math.Max(1, (long)Math.Round(_windowMs / sampleMs));
        long first = bins.Keys.First();
        foreach ((long bin, _) in bins)
        {
            if (bin - first + 1 < width)
            {
                continue; // 窗口还没填满
            }

            double total = 0;
            for (long b = bin - width + 1; b <= bin; b++)
            {
                total += bins.GetValueOrDefault(b);
            }

            double mbps = total * 8 / (width * sampleMs / 1000.0) / 1_000_000;
            sink.Emit(view.DialerToUtcMs(bin * binUs), mbps);
        }
    }
}

public enum ConnectOutcome
{
    Ok = 0,
    Timeout = 1,
    Reset = 2,
    TlsAlert = 3,
    Other = 4,
}

/// <summary>连接结果：作为比率（分子是命中的次数）或计数。</summary>
internal sealed class OutcomeOp : MetricOp
{
    private readonly ConnectOutcome _code;
    private readonly bool _asRatio;

    public OutcomeOp(ConnectOutcome code, bool asRatio)
    {
        _code = code;
        _asRatio = asRatio;
    }

    public override string Signature => $"outcome/{_code}/{(_asRatio ? "ratio" : "count")}/1";

    public override void Evaluate(ChunkView view, RawStream stream, IObservationSink sink)
    {
        RawColumn? ts = stream.Find("ts");
        RawColumn? outcome = stream.Find("outcome");
        if (ts is null || outcome is null)
        {
            return;
        }

        for (int i = 0; i < stream.Count; i++)
        {
            bool hit = outcome.Values[i] == (long)_code;
            long at = view.ColumnToUtcMs(ts, ts.Values[i]);
            if (_asRatio)
            {
                sink.Emit(at, hit ? 1 : 0, 1);
            }
            else if (hit)
            {
                sink.Emit(at, 1);
            }
        }
    }
}

/// <summary>阶段耗时（TCP 建连、TLS 握手）：只统计该阶段有值的尝试。</summary>
internal sealed class PhaseMsOp : MetricOp
{
    private readonly string _column;

    public PhaseMsOp(string column)
    {
        _column = column;
    }

    public override string Signature => $"phase_ms/{_column}/1";

    public override void Evaluate(ChunkView view, RawStream stream, IObservationSink sink)
    {
        RawColumn? ts = stream.Find("ts");
        RawColumn? column = stream.Find(_column);
        if (ts is null || column is null)
        {
            return;
        }

        for (int i = 0; i < stream.Count; i++)
        {
            if (column.IsValid(i))
            {
                sink.Emit(view.ColumnToUtcMs(ts, ts.Values[i]), column.Values[i] / 1000.0);
            }
        }
    }
}

public enum HoldEvent
{
    Open = 0,
    Heartbeat = 1,
    Reset = 2,
    Close = 3,
}

internal sealed class HoldEventOp : MetricOp
{
    private readonly HoldEvent _event;

    public HoldEventOp(HoldEvent holdEvent)
    {
        _event = holdEvent;
    }

    public override string Signature => $"hold_event/{_event}/1";

    public override void Evaluate(ChunkView view, RawStream stream, IObservationSink sink)
    {
        RawColumn? ts = stream.Find("ts");
        RawColumn? ev = stream.Find("event");
        if (ts is null || ev is null)
        {
            return;
        }

        for (int i = 0; i < stream.Count; i++)
        {
            if (ev.Values[i] == (long)_event)
            {
                sink.Emit(view.ColumnToUtcMs(ts, ts.Values[i]), 1);
            }
        }
    }
}

/// <summary>连接存活时长：在重置或正常关闭时记录。</summary>
internal sealed class HoldLifetimeOp : MetricOp
{
    public override string Signature => "hold_lifetime/1";

    public override void Evaluate(ChunkView view, RawStream stream, IObservationSink sink)
    {
        RawColumn? ts = stream.Find("ts");
        RawColumn? ev = stream.Find("event");
        RawColumn? lifetime = stream.Find("lifetime_ms");
        if (ts is null || ev is null || lifetime is null)
        {
            return;
        }

        for (int i = 0; i < stream.Count; i++)
        {
            if (ev.Values[i] is (long)HoldEvent.Reset or (long)HoldEvent.Close)
            {
                sink.Emit(view.ColumnToUtcMs(ts, ts.Values[i]), lifetime.Values[i]);
            }
        }
    }
}

/// <summary>单向 UDP 流（quic_stream）的丢包：接收端没有记录到 t_recv 即为丢失。</summary>
internal sealed class TrainLossOp : MetricOp
{
    public override string Signature => "train_loss/1";

    public override void Evaluate(ChunkView view, RawStream stream, IObservationSink sink)
    {
        RawColumn? send = stream.Find("t_send");
        RawColumn? recv = stream.Find("t_recv");
        if (send is null || recv is null)
        {
            return;
        }

        for (int i = 0; i < stream.Count; i++)
        {
            sink.Emit(view.ColumnToUtcMs(send, send.Values[i]), recv.IsValid(i) ? 0 : 1, 1);
        }
    }
}

/// <summary>单向时延变化：t_recv(拨号方) − t_send(Agent)，去除偏移和漂移。</summary>
internal sealed class TrainJitterOp : MetricOp
{
    public override string Signature => "train_jitter/1";

    public override void Evaluate(ChunkView view, RawStream stream, IObservationSink sink)
    {
        RawColumn? send = stream.Find("t_send");
        RawColumn? recv = stream.Find("t_recv");
        if (send is null || recv is null)
        {
            return;
        }

        var times = new List<double>(stream.Count);
        var delays = new List<double>(stream.Count);
        var utc = new List<long>(stream.Count);
        for (int i = 0; i < stream.Count; i++)
        {
            if (!recv.IsValid(i))
            {
                continue;
            }

            times.Add(send.Values[i]);
            delays.Add(recv.Values[i] - send.Values[i]);
            utc.Add(view.ColumnToUtcMs(send, send.Values[i]));
        }

        JitterEmitter.Emit(times, delays, utc, sink);
    }
}

/// <summary>每秒实际收到的速率（Mbit/s）。</summary>
internal sealed class TrainRateOp : MetricOp
{
    public override string Signature => "train_rate/1";

    public override void Evaluate(ChunkView view, RawStream stream, IObservationSink sink)
    {
        RawColumn? recv = stream.Find("t_recv");
        RawColumn? size = stream.Find("size");
        if (recv is null || size is null)
        {
            return;
        }

        var bins = new SortedDictionary<long, long>();
        for (int i = 0; i < stream.Count; i++)
        {
            if (!recv.IsValid(i))
            {
                continue;
            }

            long second = view.ColumnToUtcMs(recv, recv.Values[i]) / 1000;
            bins[second] = bins.GetValueOrDefault(second) + size.Values[i];
        }

        foreach ((long second, long bytes) in bins)
        {
            sink.Emit(second * 1000, bytes * 8 / 1_000_000.0);
        }
    }
}
