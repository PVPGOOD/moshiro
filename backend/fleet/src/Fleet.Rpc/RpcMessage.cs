using System.Text.Json;
using System.Text.Json.Serialization;
using System.Text.Json.Serialization.Metadata;
using Fleet.Core;

namespace Fleet.Rpc;

/// <summary>JSON-RPC 2.0 信封。请求、响应、通知共用一个类型，缺失的字段不序列化。</summary>
public sealed class RpcMessage
{
    [JsonPropertyName("jsonrpc")]
    public string Jsonrpc { get; set; } = "2.0";

    [JsonPropertyName("id")]
    public long? Id { get; set; }

    [JsonPropertyName("method")]
    public string? Method { get; set; }

    [JsonPropertyName("params")]
    public JsonElement? Params { get; set; }

    [JsonPropertyName("result")]
    public JsonElement? Result { get; set; }

    [JsonPropertyName("error")]
    public RpcError? Error { get; set; }

    [JsonIgnore]
    public bool IsRequest => Method is not null && Id is not null;

    [JsonIgnore]
    public bool IsNotification => Method is not null && Id is null;

    [JsonIgnore]
    public bool IsResponse => Method is null && Id is not null;

    public static RpcMessage Request<T>(long id, string method, T value, JsonTypeInfo<T> typeInfo) =>
        new() { Id = id, Method = method, Params = JsonSerializer.SerializeToElement(value, typeInfo) };

    public static RpcMessage Notification<T>(string method, T value, JsonTypeInfo<T> typeInfo) =>
        new() { Method = method, Params = JsonSerializer.SerializeToElement(value, typeInfo) };

    public static RpcMessage Success<T>(long id, T value, JsonTypeInfo<T> typeInfo) =>
        new() { Id = id, Result = JsonSerializer.SerializeToElement(value, typeInfo) };

    public static RpcMessage Failure(long? id, FleetError error) =>
        new() { Id = id, Error = RpcError.From(error) };
}

public sealed class RpcError
{
    public const int MethodNotFound = -32601;
    public const int InvalidParams = -32602;
    public const int InternalError = -32603;
    public const int ApplicationError = -32000;

    [JsonPropertyName("code")]
    public int Code { get; set; }

    [JsonPropertyName("message")]
    public string Message { get; set; } = "";

    [JsonPropertyName("data")]
    public RpcErrorData? Data { get; set; }

    public static RpcError From(FleetError error)
    {
        int code = error.Code == FleetErrors.Unsupported ? MethodNotFound
            : error.Code == FleetErrors.InvalidParams ? InvalidParams
            : error.Code == FleetErrors.Internal ? InternalError
            : ApplicationError;
        return new RpcError { Code = code, Message = error.Message, Data = new RpcErrorData { Code = error.Code.Value } };
    }

    public FleetError ToFleetError() =>
        new(new ErrorCode(Data?.Code ?? "fleet_internal"), Message);
}

public sealed class RpcErrorData
{
    [JsonPropertyName("code")]
    public string Code { get; set; } = "";

    [JsonPropertyName("detail")]
    public string? Detail { get; set; }
}
