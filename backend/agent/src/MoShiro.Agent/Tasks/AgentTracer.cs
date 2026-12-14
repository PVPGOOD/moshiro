using System.Net;
using Fleet.Core;
using MoShiro.Measurement;
using MoShiro.Protocol;

namespace MoShiro.Agent;

/// <summary>
/// Backend 让这个节点 trace 到一个地址（<c>moshiro.trace.run</c>）：自动 trace（高峰时段、质量变差）和访客在前端手动输入的目标都走这里。
/// 目标按本机的目标限制检查（默认只允许公网地址，和单个 Agent 任务同一条规则），域名在这里解析、每个地址都要过；
/// 同时最多跑 <see cref="MaxConcurrent"/> 个，满了直接返回「忙」，由 Backend 排队重试，不在节点上堆积。
/// </summary>
public sealed class AgentTracer
{
    public const int MaxConcurrent = 2;

    private int _running;
    private readonly Func<IPAddress, bool> _allowed;
    private readonly TimeProvider _time;
    private readonly INodeLog _log;

    public AgentTracer(Func<IPAddress, bool> allowed, TimeProvider time, INodeLog log)
    {
        _allowed = allowed;
        _time = time;
        _log = log;
    }

    public async ValueTask<Result<TraceRunResult>> RunAsync(TraceRunParams request, CancellationToken ct)
    {
        var result = new TraceRunResult { Target = request.Target };
        if (string.IsNullOrWhiteSpace(request.Target) || request.Target.Length > 253 || request.Target.Any(char.IsWhiteSpace))
        {
            result.Error = "target must be an IP address or a host name";
            return Result<TraceRunResult>.Ok(result);
        }

        if (!TraceRoute.Supported)
        {
            result.Error = "this agent cannot trace (Linux only)";
            return Result<TraceRunResult>.Ok(result);
        }

        if (Interlocked.Increment(ref _running) > MaxConcurrent)
        {
            Interlocked.Decrement(ref _running);
            result.Error = "busy";
            return Result<TraceRunResult>.Ok(result);
        }

        long started = _time.GetTimestamp();
        try
        {
            IPAddress? target = await ResolveAsync(request.Target, ct);
            if (target is null)
            {
                result.Error = "the target did not resolve to an address this agent may probe";
                return Result<TraceRunResult>.Ok(result);
            }

            result.Resolved = target.ToString();
            TraceOutcome outcome = await TraceRoute.RunAsync(
                target,
                new TraceSettings
                {
                    Method = request.Method switch { "icmp" => TraceMethod.Icmp, "udp" => TraceMethod.Udp, _ => TraceMethod.Auto },
                    MaxHops = Math.Clamp(request.MaxHops, 1, 32),
                    Probes = Math.Clamp(request.Probes, 1, 5),
                    TimeoutMs = Math.Clamp(request.TimeoutMs, 200, 5000),
                },
                _time,
                ct);
            result.Reached = outcome.Reached;
            result.Error = outcome.Error;
            result.Hops =
            [
                .. outcome.Hops.Select(h => new TraceHopDto { Ttl = h.Ttl, Ip = h.Ip, Alternatives = [.. h.Alternatives], RttMs = [.. h.RttMs], Lost = h.Lost }),
            ];
            return Result<TraceRunResult>.Ok(result);
        }
        finally
        {
            result.ElapsedMs = (long)_time.GetElapsedTime(started).TotalMilliseconds;
            Interlocked.Decrement(ref _running);
        }
    }

    /// <summary>IP 字面量直接检查；域名解析后取第一个允许的地址（先 IPv4）。没有允许的返回 null。</summary>
    private async Task<IPAddress?> ResolveAsync(string host, CancellationToken ct)
    {
        IPAddress[] addresses;
        if (IPAddress.TryParse(host, out IPAddress? literal))
        {
            addresses = [literal];
        }
        else
        {
            try
            {
                addresses = await Dns.GetHostAddressesAsync(host, ct);
            }
            catch (System.Net.Sockets.SocketException ex)
            {
                _log.Warn("trace target did not resolve", ("host", host), ("err", ex.Message));
                return null;
            }
        }

        return addresses.OrderBy(a => a.AddressFamily == System.Net.Sockets.AddressFamily.InterNetwork ? 0 : 1).FirstOrDefault(_allowed);
    }
}
