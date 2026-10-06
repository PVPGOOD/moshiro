using System.Text.Json;
using Fleet.Rpc;
using Fleet.Server;
using Monitor.Backend.Application;
using Monitor.Protocol;

namespace Monitor.Backend.Gateway;

/// <summary>期望状态：为每个 Probe 下发要连接的 Agent 列表（地址、端口、证书指纹）。Agent 集合变化时由 <c>NotifyAllChanged</c> 一起重算推送。</summary>
public sealed class ProbeAgentsStateProvider : IStateProvider
{
    private readonly AgentService _agents;

    public ProbeAgentsStateProvider(AgentService agents)
    {
        _agents = agents;
    }

    public string Type => ProbeAgentList.StateType;

    public async ValueTask<StateDocument?> GetAsync(NodeRecord node, CancellationToken ct)
    {
        if (!node.Id.Value.StartsWith(ProbeId.Prefix, StringComparison.Ordinal))
        {
            return null;
        }

        ProbeAgentList list = await _agents.ProbeAgentsAsync(node.Id.Value, ct);
        return new StateDocument(list.Version, JsonSerializer.SerializeToElement(list, MonitorJsonContext.Default.ProbeAgentList));
    }

    public ValueTask OnAppliedAsync(NodeRecord node, long version, StateSyncResult result, CancellationToken ct) => ValueTask.CompletedTask;
}
