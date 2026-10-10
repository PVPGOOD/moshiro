using Fleet.Core;
using MoShiro.Protocol;

namespace MoShiro.Backend.Application;

/// <summary>
/// Application 通往 Agent 连接的端口（由 Gateway 实现）：下发状态变化、发起按需测试。
/// </summary>
public interface IAgentGateway
{
    IReadOnlyCollection<NodeId> OnlineAgents { get; }

    /// <summary>所有在线的节点（Agent 和 Probe）。</summary>
    IReadOnlyCollection<NodeId> OnlineNodes { get; }

    bool IsOnline(NodeId agent);

    /// <summary>某个 Agent 的期望状态变了：Gateway 重新计算并推送。</summary>
    void NotifyTaskSetChanged(NodeId agent);

    void NotifyAllTaskSetsChanged();

    /// <summary>失败时错误码为 <c>probe_offline</c>、<c>test_busy</c>、<c>agent_offline</c> 等。</summary>
    ValueTask<Result<bool>> RunTestAsync(NodeId agent, TestRunParams run, CancellationToken ct);

    ValueTask CancelTestAsync(NodeId agent, TestId test, CancellationToken ct);

    /// <summary>让 Agent 断开某个 Probe 的会话。返回 Agent 是否真的有这个会话。</summary>
    ValueTask<Result<bool>> DisconnectProbeAsync(NodeId agent, ProbeId probe, CancellationToken ct);

    ValueTask DisconnectAsync(NodeId agent, string reason, CancellationToken ct);

    /// <summary>Notify an online Probe to immediately retry all IP paths to an Agent.</summary>
    ValueTask<bool> NotifyProbeLinkRetryAsync(NodeId probe, NodeId agent, CancellationToken ct) => ValueTask.FromResult(false);

    /// <summary>把发布清单和签名原样交给节点（通知，不等回复）。</summary>
    ValueTask NotifyUpdateOfferAsync(NodeId node, string manifest, string signature, CancellationToken ct);

    /// <summary>把定时重启设置交给节点（通知，不等回复）；<paramref name="restartAt"/> 为空表示关闭。</summary>
    ValueTask NotifyScheduleAsync(NodeId node, string? restartAt, CancellationToken ct);

    /// <summary>请求节点更新到它手里的清单。节点不在线返回 false。</summary>
    ValueTask<bool> NotifyUpdateApplyAsync(NodeId node, CancellationToken ct);
}
