using System.Text.Json.Serialization.Metadata;
using Fleet.Core;

namespace Fleet.Server;

/// <summary>节点的会话信息（来自 fleet.hello）。</summary>
public sealed record NodeSessionInfo(
    NodeId NodeId,
    long ConnectedAtMs,
    string? NodeVersion,
    IReadOnlyList<string> Capabilities,
    string? HelloMetaJson);

/// <summary>在线表，以及服务端向节点发起的调用。</summary>
public interface IFleetConnections
{
    IReadOnlyCollection<NodeId> OnlineNodes { get; }

    bool IsOnline(NodeId node);

    NodeSessionInfo? GetSession(NodeId node);

    /// <summary>向节点发起请求。节点不在线时返回 <c>fleet_node_offline</c>；超时返回 <c>fleet_timeout</c>。</summary>
    ValueTask<Result<TResult>> RequestAsync<TParams, TResult>(
        NodeId node,
        string method,
        TParams parameters,
        JsonTypeInfo<TParams> paramsInfo,
        JsonTypeInfo<TResult> resultInfo,
        CancellationToken ct);

    ValueTask<bool> NotifyAsync<TParams>(NodeId node, string method, TParams parameters, JsonTypeInfo<TParams> paramsInfo, CancellationToken ct);

    /// <summary>断开节点的连接（先发送 <c>fleet.revoked</c>）。</summary>
    ValueTask DisconnectAsync(NodeId node, string reason, CancellationToken ct);

    /// <summary>
    /// 服务端要停止了：对所有在线节点做 Close 握手，<b>不</b>发送 <c>fleet.revoked</c>（节点会按退避重连，等服务端回来）。
    /// 长连接不主动关闭的话，宿主的有序停止要等满超时（30 秒）才会退出。
    /// </summary>
    ValueTask CloseAllAsync(string reason);
}

/// <summary>调用方信息，传给产品注册的 RPC 处理函数。</summary>
public sealed record NodeCallContext(NodeRecord Node, NodeSessionInfo Session, IFleetConnections Connections);
