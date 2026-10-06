using Fleet.Core;
using MoShiro.Protocol;

namespace MoShiro.Backend.Application;

/// <summary>校验失败，带逐字段的原因（键是 JSON 字段路径）。Api 层把它映射成 problem+json 的 <c>errors</c>。</summary>
public sealed record ValidationError(string Message, IReadOnlyDictionary<string, string> Fields)
    : FleetError(MoShiroErrors.ValidationFailed, Message)
{
    public static ValidationError Single(string field, string message) =>
        new("Validation failed", new Dictionary<string, string> { [field] = message });

    public static Result<T> Fail<T>(string field, string message) => Result<T>.Fail(Single(field, message));

    public static Result<T> Fail<T>(IReadOnlyDictionary<string, string> fields) =>
        Result<T>.Fail(new ValidationError("Validation failed", fields));
}
