namespace Monitor.Backend.Analysis;

/// <summary>
/// 固定对数桶直方图：100 µs ～ 30 s，每 2 倍 8 个桶（相对误差 ≤ 4.5%）。
/// 稀疏存储（只保留非空桶），因为 1 秒热层里每个桶只有几个样本。数值单位是毫秒。
/// </summary>
public sealed class HistogramAcc : Accumulator
{
    public const double MinValueMs = 0.1;
    public const double MaxValueMs = 30_000;
    public const int BucketsPerOctave = 8;

    /// <summary>桶 0 是下溢桶 [0, 0.1)，桶 i≥1 是 [0.1·2^((i−1)/8), 0.1·2^(i/8))。</summary>
    public static readonly int BucketCount = 1 + (int)Math.Ceiling(BucketsPerOctave * Math.Log2(MaxValueMs / MinValueMs));

    private int[] _index = new int[4];
    private ulong[] _counts = new ulong[4];
    private int _used;

    public override AccKind Kind => AccKind.Histogram;

    public ulong Count { get; private set; }

    public double Sum { get; private set; }

    public double Min { get; private set; } = double.PositiveInfinity;

    public double Max { get; private set; } = double.NegativeInfinity;

    public override ulong SampleCount => Count;

    public double? Mean => Count == 0 ? null : Sum / Count;

    public int NonEmptyBuckets => _used;

    public static int BucketOf(double valueMs)
    {
        if (!(valueMs >= MinValueMs))
        {
            return 0;
        }

        int bucket = 1 + (int)Math.Floor(BucketsPerOctave * Math.Log2(valueMs / MinValueMs));
        return Math.Min(bucket, BucketCount - 1);
    }

    public static double LowerBound(int bucket) => bucket == 0 ? 0 : MinValueMs * Math.Pow(2, (bucket - 1) / (double)BucketsPerOctave);

    public static double UpperBound(int bucket) => MinValueMs * Math.Pow(2, bucket / (double)BucketsPerOctave);

    public override void Add(double a, double b = 0)
    {
        if (double.IsNaN(a) || a < 0)
        {
            return;
        }

        AddToBucket(BucketOf(a), 1);
        Count++;
        Sum += a;
        Min = Math.Min(Min, a);
        Max = Math.Max(Max, a);
    }

    public override void Merge(Accumulator other)
    {
        var o = Cast<HistogramAcc>(other);
        for (int i = 0; i < o._used; i++)
        {
            AddToBucket(o._index[i], o._counts[i]);
        }

        Count += o.Count;
        Sum += o.Sum;
        Min = Math.Min(Min, o.Min);
        Max = Math.Max(Max, o.Max);
    }

    public override Accumulator Clone()
    {
        var copy = new HistogramAcc
        {
            _index = (int[])_index.Clone(),
            _counts = (ulong[])_counts.Clone(),
            _used = _used,
            Count = Count,
            Sum = Sum,
            Min = Min,
            Max = Max,
        };
        return copy;
    }

    /// <summary>分位数：取累计计数首次达到 q·N 的桶的几何中点，并限制在实际的最小/最大值之内。</summary>
    public double? Quantile(double q)
    {
        if (Count == 0)
        {
            return null;
        }

        double target = Math.Clamp(q, 0, 1) * Count;
        ulong cumulative = 0;
        for (int i = 0; i < _used; i++)
        {
            cumulative += _counts[i];
            if (cumulative >= target && cumulative > 0)
            {
                int bucket = _index[i];
                double estimate = bucket == 0 ? Min : Math.Sqrt(LowerBound(bucket) * UpperBound(bucket));
                return Math.Clamp(estimate, Min, Max);
            }
        }

        return Max;
    }

    /// <summary>按桶遍历（桶号升序）。</summary>
    public IEnumerable<(int Bucket, ulong Count)> Buckets()
    {
        for (int i = 0; i < _used; i++)
        {
            yield return (_index[i], _counts[i]);
        }
    }

    /// <summary>用于反序列化：直接设置状态。</summary>
    internal void Restore(IReadOnlyList<(int Bucket, ulong Count)> buckets, ulong count, double sum, double min, double max)
    {
        _used = 0;
        foreach ((int bucket, ulong n) in buckets)
        {
            AddToBucket(bucket, n);
        }

        Count = count;
        Sum = sum;
        Min = min;
        Max = max;
    }

    private void AddToBucket(int bucket, ulong n)
    {
        int pos = Array.BinarySearch(_index, 0, _used, bucket);
        if (pos >= 0)
        {
            _counts[pos] += n;
            return;
        }

        pos = ~pos;
        if (_used == _index.Length)
        {
            Array.Resize(ref _index, _used * 2);
            Array.Resize(ref _counts, _used * 2);
        }

        Array.Copy(_index, pos, _index, pos + 1, _used - pos);
        Array.Copy(_counts, pos, _counts, pos + 1, _used - pos);
        _index[pos] = bucket;
        _counts[pos] = n;
        _used++;
    }
}
