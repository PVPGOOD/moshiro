using System.Collections.Concurrent;
using System.Net;
using Fleet.Core;
using MoShiro.Protocol;

namespace MoShiro.Backend.Application;

/// <summary>一次手动 trace（访客或管理员在前端输入目标）。<see cref="State"/>：queued、running、done、failed。</summary>
public sealed record TraceJob(string Id, NodeId Agent, string Target, string State, RouteTrace? Route, string? Error, long CreatedMs);

/// <summary>
/// 手动 trace 的任务：提交之后在后台跑，前端轮询结果。结果只在内存里留十分钟，不存库（自动 trace 才存）。
/// 同时最多两个在跑、最多二十个排队，目标 IP 字面量必须是公网单播地址；域名在节点上解析，每个地址都要过节点本机的目标限制。
/// 访客的限流（每个来源地址每分钟几次）由接口层做。
/// </summary>
public sealed class TraceJobs : IDisposable
{
    private const int MaxQueued = 20;
    private static readonly TimeSpan s_keep = TimeSpan.FromMinutes(10);

    private readonly TraceService _traces;
    private readonly TimeProvider _time;
    private readonly ConcurrentDictionary<string, TraceJob> _jobs = new();
    private readonly SemaphoreSlim _running = new(2, 2);

    public TraceJobs(TraceService traces, TimeProvider time)
    {
        _traces = traces;
        _time = time;
    }

    public TraceJob? Get(string id) => _jobs.GetValueOrDefault(id);

    /// <summary>目标合法吗：主机名或 IP（不带端口、不是 URL），IP 字面量必须是公网单播地址。返回规范化后的目标。</summary>
    public static string? NormalizeTarget(string? target)
    {
        if (!TargetHost.TryParse(target, out string host, out int port, out Uri? url) || url is not null || port != 0)
        {
            return null;
        }

        if (IPAddress.TryParse(host, out IPAddress? address))
        {
            return IsPublicUnicast(address) ? address.ToString() : null;
        }

        return host;
    }

    private static bool IsPublicUnicast(IPAddress address)
    {
        if (address.IsIPv4MappedToIPv6)
        {
            address = address.MapToIPv4();
        }

        if (RouteAnalyzer.IsPrivate(address) || address.Equals(IPAddress.Any) || address.Equals(IPAddress.IPv6Any) || address.Equals(IPAddress.Broadcast))
        {
            return false;
        }

        byte[] b = address.GetAddressBytes();
        return address.AddressFamily == System.Net.Sockets.AddressFamily.InterNetwork ? b[0] < 224 : b[0] != 0xFF;
    }

    public Result<TraceJob> Submit(NodeId agent, string target)
    {
        if (!_traces.Enabled)
        {
            return Result<TraceJob>.Fail(MoShiroErrors.ValidationFailed, "tracing is switched off");
        }

        long now = _time.GetUtcNow().ToUnixTimeMilliseconds();
        foreach ((string id, TraceJob job) in _jobs)
        {
            if (now - job.CreatedMs > s_keep.TotalMilliseconds)
            {
                _jobs.TryRemove(id, out _);
            }
        }

        if (_jobs.Values.Count(j => j.State is "queued" or "running") >= MaxQueued)
        {
            return Result<TraceJob>.Fail(MoShiroErrors.TooManyRequests, "too many traces are waiting");
        }

        var created = new TraceJob(Guid.NewGuid().ToString("N")[..16], agent, target, "queued", null, null, now);
        _jobs[created.Id] = created;
        _ = Task.Run(() => RunAsync(created));
        return Result<TraceJob>.Ok(created);
    }

    private async Task RunAsync(TraceJob job)
    {
        await _running.WaitAsync();
        try
        {
            _jobs[job.Id] = job with { State = "running" };
            Result<(RouteTrace Route, string? Error)> result = await _traces.TraceAsync(job.Agent, job.Target, CancellationToken.None);
            if (!result.TryGet(out (RouteTrace Route, string? Error) done, out FleetError? error))
            {
                _jobs[job.Id] = job with { State = "failed", Error = error.Code == MoShiroErrors.AgentOffline ? "agent_offline" : error.Code == FleetErrors.Unsupported ? "unsupported" : error.Message };
                return;
            }

            _jobs[job.Id] = done.Error is not null && done.Route.Hops.Count == 0
                ? job with { State = "failed", Error = done.Error }
                : job with { State = "done", Route = done.Route, Error = done.Error };
        }
        catch (Exception ex) when (ex is not OutOfMemoryException)
        {
            _jobs[job.Id] = job with { State = "failed", Error = ex.GetType().Name };
        }
        finally
        {
            _running.Release();
        }
    }

    public void Dispose() => _running.Dispose();
}
