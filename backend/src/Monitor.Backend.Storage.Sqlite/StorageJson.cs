using System.Text.Json;
using System.Text.Json.Serialization;

namespace Monitor.Backend.Storage.Sqlite;

[JsonSerializable(typeof(List<string>))]
[JsonSerializable(typeof(List<int>))]
[JsonSerializable(typeof(Dictionary<string, JsonElement>), TypeInfoPropertyName = "ParamMap")]
internal sealed partial class StorageJson : JsonSerializerContext
{
    public static string ToJson(IEnumerable<string> values) => JsonSerializer.Serialize([.. values], Default.ListString);

    public static string ToJson(IEnumerable<int> values) => JsonSerializer.Serialize([.. values], Default.ListInt32);

    public static List<string> Strings(string? json) =>
        string.IsNullOrEmpty(json) ? [] : JsonSerializer.Deserialize(json, Default.ListString) ?? [];

    public static List<int> Ints(string? json) =>
        string.IsNullOrEmpty(json) ? [] : JsonSerializer.Deserialize(json, Default.ListInt32) ?? [];
}
