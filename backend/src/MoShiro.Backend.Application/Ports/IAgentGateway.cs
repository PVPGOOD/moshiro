using Fleet.Core;
using MoShiro.Protocol;

namespace MoShiro.Backend.Application;

/// <summary>
/// Application 通往 Agent 连接的端口（由 Gateway 实现）：下发状态变化、发起按需测试。
/// </summary>
public interface IAgentGateway
{
    IReadOnlyCollection<NodeId> OnlineAgents { get; }

    /// <summary>所有在线的节点。</summary>
    IReadOnlyCollection<NodeId> OnlineNodes { get; }

    bool IsOnline(NodeId agent);

    /// <summary>某个 Agent 的期望状态变了：Gateway 重新计算并推送。</summary>
    void NotifyTaskSetChanged(NodeId agent);

    void NotifyAllTaskSetsChanged();

    /// <summary>失败时错误码为 <c>dialer_offline</c>、<c>test_busy</c>、<c>agent_offline</c> 等。</summary>
    ValueTask<Result<bool>> RunTestAsync(NodeId agent, TestRunParams run, CancellationToken ct);

    ValueTask CancelTestAsync(NodeId agent, TestId test, CancellationToken ct);

    /// <summary>向节点拉取日志（编号大于 <c>AfterId</c> 的、不低于 <c>MinLevel</c> 的，最旧的在前）。节点离线时失败。</summary>
    ValueTask<Result<LogsFetchResult>> FetchLogsAsync(NodeId node, LogsFetchParams request, CancellationToken ct);

    /// <summary>让节点从它自己出发 trace 到一个地址。节点离线（<c>agent_offline</c>）或这一版不支持（<c>unsupported</c>）时失败；节点本机拒绝、忙、超时这类写在结果的 <c>Error</c> 里。</summary>
    ValueTask<Result<TraceRunResult>> TraceAsync(NodeId node, TraceRunParams request, CancellationToken ct);

    /// <summary>让监听方断开某个拨号方的会话。返回监听方是否真的有这个会话。</summary>
    ValueTask<Result<bool>> DisconnectDialerAsync(NodeId listener, NodeId dialer, CancellationToken ct);

    ValueTask DisconnectAsync(NodeId agent, string reason, CancellationToken ct);

    /// <summary>Notify an online dialer to immediately retry all IP paths to a listener.</summary>
    ValueTask<bool> NotifyLinkRetryAsync(NodeId dialer, NodeId listener, CancellationToken ct) => ValueTask.FromResult(false);

    /// <summary>把发布清单和签名原样交给节点（通知，不等回复）。</summary>
    ValueTask NotifyUpdateOfferAsync(NodeId node, string manifest, string signature, CancellationToken ct);

    /// <summary>把定时重启设置交给节点（通知，不等回复）；<paramref name="restartAt"/> 为空表示关闭。</summary>
    ValueTask NotifyScheduleAsync(NodeId node, string? restartAt, CancellationToken ct);

    /// <summary>请求节点更新到它手里的清单。节点不在线返回 false。</summary>
    ValueTask<bool> NotifyUpdateApplyAsync(NodeId node, CancellationToken ct);
}
