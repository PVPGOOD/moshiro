using System.Text.Json;
using System.Text.Json.Serialization;
using Monitor.Backend.Analysis;

namespace Monitor.Backend.Application;

public sealed class StoredTestMetrics
{
    [JsonPropertyName("metrics")]
    public Dictionary<string, double> Metrics { get; set; } = [];

    [JsonPropertyName("caveats")]
    public List<string> Caveats { get; set; } = [];

    [JsonPropertyName("steps")]
    public List<TestStepResult> Steps { get; set; } = [];
}

[JsonSerializable(typeof(StoredTestMetrics))]
[JsonSerializable(typeof(Dictionary<string, double?[]>), TypeInfoPropertyName = "SeriesMap")]
[JsonSerializable(typeof(Dictionary<string, JsonElement>), TypeInfoPropertyName = "ParamMap")]
internal sealed partial class TestJson : JsonSerializerContext;

public sealed record ScoreView(double? Score, int Version, bool Estimated, IReadOnlyList<ModelDimension> Dimensions, IReadOnlyList<string> Caveats);

public sealed record TestResultView(
    IReadOnlyDictionary<string, double> Metrics,
    IReadOnlyDictionary<string, ScoreView> Scores,
    IReadOnlyDictionary<string, double?[]> Series,
    IReadOnlyList<TestStepResult> Steps,
    IReadOnlyList<string> Caveats);

public sealed record TestDetail(TestRecord Test, IReadOnlyList<string> PhaseKinds, TestResultView? Result);

public sealed record StartTestRequest(string Plan, IReadOnlyDictionary<string, JsonElement>? Params);
