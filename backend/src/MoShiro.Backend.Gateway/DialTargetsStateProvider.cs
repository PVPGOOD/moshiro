using System.Text.Json;
using Fleet.Rpc;
using Fleet.Server;
using MoShiro.Backend.Application;
using MoShiro.Protocol;

namespace MoShiro.Backend.Gateway;

/// <summary>期望状态：为每个节点下发它要拨出的监听节点列表（地址、端口、证书公钥）。节点集合或线路变化时由 <c>NotifyAllChanged</c> 一起重算推送。</summary>
public sealed class DialTargetsStateProvider : IStateProvider
{
    private readonly AgentService _agents;
    private readonly IAgentStore _store;

    public DialTargetsStateProvider(AgentService agents, IAgentStore store)
    {
        _agents = agents;
        _store = store;
    }

    public string Type => DialTargets.StateType;

    public async ValueTask<StateDocument?> GetAsync(NodeRecord node, CancellationToken ct)
    {
        if (await _store.GetAsync(node.Id, ct) is not { Status: NodeStatus.Active } dialer)
        {
            return null;
        }

        DialTargets targets = await _agents.DialTargetsAsync(dialer, ct);
        return new StateDocument(targets.Version, JsonSerializer.SerializeToElement(targets, MoShiroJsonContext.Default.DialTargets));
    }

    public ValueTask OnAppliedAsync(NodeRecord node, long version, StateSyncResult result, CancellationToken ct) => ValueTask.CompletedTask;
}
