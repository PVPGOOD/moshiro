using System.Text.Json;
using Fleet.Core;
using System.Text.Json.Serialization;

namespace MoShiro.Backend.Storage.Sqlite;

[JsonSerializable(typeof(List<string>))]
[JsonSerializable(typeof(SignedStatementDto))]
[JsonSerializable(typeof(MemberProofDto))]
[JsonSerializable(typeof(List<int>))]
[JsonSerializable(typeof(Dictionary<string, JsonElement>), TypeInfoPropertyName = "ParamMap")]
internal sealed partial class StorageJson : JsonSerializerContext
{
    public static string ToJson(IEnumerable<string> values) => JsonSerializer.Serialize([.. values], Default.ListString);

    public static string ToJson(IEnumerable<int> values) => JsonSerializer.Serialize([.. values], Default.ListInt32);

    public static List<string> Strings(string? json) =>
        string.IsNullOrEmpty(json) ? [] : JsonSerializer.Deserialize(json, Default.ListString) ?? [];

    public static string? ToJson(SignedStatementDto? value) => value is null ? null : JsonSerializer.Serialize(value, Default.SignedStatementDto);

    public static string? ToJson(MemberProofDto? value) => value is null ? null : JsonSerializer.Serialize(value, Default.MemberProofDto);

    public static SignedStatementDto? Grant(string? json) => string.IsNullOrEmpty(json) ? null : JsonSerializer.Deserialize(json, Default.SignedStatementDto);

    public static MemberProofDto? Proof(string? json) => string.IsNullOrEmpty(json) ? null : JsonSerializer.Deserialize(json, Default.MemberProofDto);

    public static List<int> Ints(string? json) =>
        string.IsNullOrEmpty(json) ? [] : JsonSerializer.Deserialize(json, Default.ListInt32) ?? [];
}
