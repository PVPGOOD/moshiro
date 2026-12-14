using System.Text.Json.Serialization;

namespace MoShiro.Backend.Application;

/// <summary>trace 逐跳结果存库用的 JSON（源生成，AOT 安全）。</summary>
[JsonSerializable(typeof(IReadOnlyList<TraceHop>))]
public sealed partial class TraceJsonContext : JsonSerializerContext;
