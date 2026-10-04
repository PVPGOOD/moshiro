namespace Monitor.Backend.Analysis;

/// <summary>模型的输入：一个时间段内的导出值（例如 <c>rtt.p95</c>）。没有数据的指标不存在。</summary>
public sealed class MetricView
{
    private readonly IReadOnlyDictionary<string, double> _values;

    public MetricView(IReadOnlyDictionary<string, double> values)
    {
        _values = values;
    }

    /// <summary>测量端口与被推算服务的常用端口（443）一致时为 true。默认端口 7443/7444 下总是 false。</summary>
    public bool MeasuredOnServicePort { get; init; }

    public IReadOnlyDictionary<string, double> Values => _values;

    public bool Has(string id) => _values.ContainsKey(id);

    public double? Get(string id) => _values.TryGetValue(id, out double v) ? v : null;
}

public sealed record ModelDimension(string Id, string Label, double Weight, double? Value, double? Score);

/// <summary>评分 0–100；没有任何可用维度时为 null。</summary>
public sealed record ModelScore(string ModelId, int Version, double? Score, IReadOnlyList<ModelDimension> Dimensions, IReadOnlyList<string> Caveats, bool Estimated);

/// <summary>
/// 服务体验模型：只读取指标，不读取原始列；在查询时计算，改动评分公式后立即对全部历史生效。
/// 评分函数需要有单调性测试（指标变差时，分数不能升高）。
/// </summary>
public interface IServiceModel
{
    string Id { get; }

    string Title { get; }

    int Version { get; }

    /// <summary>需要的导出值 id（用于目录展示和判断数据是否足够）。</summary>
    IReadOnlyList<string> Needs { get; }

    ModelScore Score(MetricView view);
}

/// <summary>分段线性评分曲线：点按 x 升序排列，超出两端时取端点的值。</summary>
public sealed class Curve
{
    private readonly (double X, double Y)[] _points;

    public Curve(params (double X, double Y)[] points)
    {
        _points = points;
    }

    public double Evaluate(double x)
    {
        if (x <= _points[0].X)
        {
            return _points[0].Y;
        }

        for (int i = 1; i < _points.Length; i++)
        {
            if (x <= _points[i].X)
            {
                (double x0, double y0) = _points[i - 1];
                (double x1, double y1) = _points[i];
                return y0 + ((y1 - y0) * (x - x0) / (x1 - x0));
            }
        }

        return _points[^1].Y;
    }
}

public abstract class ServiceModelBase : IServiceModel
{
    protected static readonly string[] BaseCaveats = ["traffic_shape_only"];

    public abstract string Id { get; }

    public abstract string Title { get; }

    public abstract int Version { get; }

    public abstract IReadOnlyList<string> Needs { get; }

    public abstract ModelScore Score(MetricView view);

    protected static ModelDimension Dim(MetricView view, string id, string label, double weight, Curve curve) =>
        view.Get(id) is { } value ? new ModelDimension(id, label, weight, value, curve.Evaluate(value)) : new ModelDimension(id, label, weight, null, null);

    /// <summary>按权重对可用的维度加权平均（缺失的维度不参与）。</summary>
    protected ModelScore Combine(MetricView view, List<ModelDimension> dimensions, bool estimated, params string[] extraCaveats)
    {
        double weight = 0;
        double sum = 0;
        foreach (ModelDimension d in dimensions)
        {
            if (d.Score is { } score)
            {
                weight += d.Weight;
                sum += d.Weight * score;
            }
        }

        var caveats = new List<string>(BaseCaveats);
        if (!view.MeasuredOnServicePort)
        {
            caveats.Add("port_differs_from_service");
        }

        caveats.AddRange(extraCaveats);
        if (estimated)
        {
            caveats.Add("estimated");
        }

        return new ModelScore(Id, Version, weight > 0 ? Math.Round(sum / weight, 1) : null, dimensions, caveats, estimated);
    }
}
