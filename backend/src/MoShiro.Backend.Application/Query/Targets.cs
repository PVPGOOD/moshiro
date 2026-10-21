using Fleet.Server;

namespace MoShiro.Backend.Application;

/// <summary>一个 Agent 上正在（或应该）运行的单个 Agent 任务：这个 Agent 的有效任务集里 <c>scope=target</c> 的那些。</summary>
public sealed record TargetView(AgentView Agent, EffectiveTask Task);

/// <summary>单个 Agent 任务目录：按 Agent 展开模板、覆盖和专属任务，列出每个 Agent 实际执行的目标。</summary>
public sealed class TargetService
{
    private readonly AgentService _agents;
    private readonly ITaskStore _tasks;

    public TargetService(AgentService agents, ITaskStore tasks)
    {
        _agents = agents;
        _tasks = tasks;
    }

    public async ValueTask<IReadOnlyList<TargetView>> ListAsync(Func<AgentView, bool> include, CancellationToken ct)
    {
        IReadOnlyList<TaskRecord> all = await _tasks.ListAsync(ct);
        var result = new List<TargetView>();
        foreach (AgentView view in await _agents.ListAsync(ct))
        {
            if (view.Agent.Status != NodeStatus.Active || !include(view))
            {
                continue;
            }

            foreach (EffectiveTask task in EffectiveTasks.Compute(all, view.Agent, filterByAgentKinds: false).Where(t => t.Scope == EffectiveTasks.TargetScope))
            {
                result.Add(new TargetView(view, task));
            }
        }

        return result;
    }
}
