using System.Collections.Concurrent;
using System.Net;
using System.Text.Json;
using Fleet.Core;
using Microsoft.Extensions.Logging;
using MoShiro.Protocol;

namespace MoShiro.Backend.Application;

/// <summary>
/// 路由追踪：让节点从它自己出发 trace 到一个地址，结果补上每一跳的 ASN、组织、运营商和线路，总结出「实际走的是什么线路」。
/// 线路 trace 两个方向各做一次：拨号方到监听方（测量流量走的方向）和监听方回到拨号方（回程，路径经常不一样）。
/// </summary>
public sealed partial class TraceService
{
    /// <summary>节点这一版不支持 trace 之后，多久再试（节点升级后自然恢复）。</summary>
    private static readonly TimeSpan s_unsupportedFor = TimeSpan.FromHours(1);

    private readonly IAgentGateway _gateway;
    private readonly AsnLookup _asn;
    private readonly ITraceStore _store;
    private readonly BackendOptions _options;
    private readonly TimeProvider _time;
    private readonly ILogger<TraceService> _log;
    private readonly ConcurrentDictionary<string, long> _unsupportedUntil = new();
    private readonly ConcurrentDictionary<string, long> _lastQuality = new();

    public TraceService(IAgentGateway gateway, AsnLookup asn, ITraceStore store, BackendOptions options, TimeProvider time, ILogger<TraceService> log)
    {
        _gateway = gateway;
        _asn = asn;
        _store = store;
        _options = options;
        _time = time;
        _log = log;
    }

    public bool Enabled => _options.TraceEnabled;

    /// <summary>让 <paramref name="from"/> trace 到 <paramref name="target"/>（IP 或域名），不存储。节点忙、本机拒绝、解析失败等写在结果里（<c>reached</c> 为 false，<c>label</c> 为空）；节点离线或不支持返回失败。</summary>
    public async ValueTask<Result<(RouteTrace Route, string? Error)>> TraceAsync(NodeId from, string target, CancellationToken ct)
    {
        long now = _time.GetUtcNow().ToUnixTimeMilliseconds();
        if (_unsupportedUntil.TryGetValue(from.Value, out long until) && until > now)
        {
            return Result<(RouteTrace, string?)>.Fail(FleetErrors.Unsupported, "this agent version cannot trace yet");
        }

        Result<TraceRunResult> response = await _gateway.TraceAsync(from, new TraceRunParams { Target = target }, ct);
        if (!response.TryGet(out TraceRunResult? raw, out FleetError? error))
        {
            if (error.Code == FleetErrors.Unsupported)
            {
                _unsupportedUntil[from.Value] = now + (long)s_unsupportedFor.TotalMilliseconds;
            }

            return Result<(RouteTrace, string?)>.Fail(error);
        }

        _unsupportedUntil.TryRemove(from.Value, out _);
        return Result<(RouteTrace, string?)>.Ok((await EnrichAsync(raw, ct), raw.Error));
    }

    /// <summary>补上每一跳的归属，总结线路。</summary>
    public async ValueTask<RouteTrace> EnrichAsync(TraceRunResult raw, CancellationToken ct)
    {
        TraceHop[] hops = await Task.WhenAll(raw.Hops.Select(h => EnrichHopAsync(h, ct)));
        (string label, string? line, IReadOnlyList<int> path) = RouteAnalyzer.Summarize(hops);
        double? last = hops.Where(h => h.Ip is not null && h.RttMs.Count > 0).Select(h => (double?)h.RttMs.Min()).LastOrDefault();
        return new RouteTrace(raw.Target, raw.Resolved, raw.Reached, label, line, path, last, raw.ElapsedMs, hops);
    }

    private async Task<TraceHop> EnrichHopAsync(TraceHopDto hop, CancellationToken ct)
    {
        if (hop.Ip is null || !IPAddress.TryParse(hop.Ip, out IPAddress? address))
        {
            return new TraceHop(hop.Ttl, hop.Ip, hop.Alternatives, hop.RttMs, hop.Lost, null, null, null, false, null, null);
        }

        if (RouteAnalyzer.IsPrivate(address))
        {
            return new TraceHop(hop.Ttl, hop.Ip, hop.Alternatives, hop.RttMs, hop.Lost, null, null, null, true, null, null);
        }

        GeoInfo? geo = await _asn.LookupAsync(address, ct);
        (string? carrier, string? line) = RouteAnalyzer.Classify(geo?.Asn, geo?.Organization);
        return new TraceHop(hop.Ttl, hop.Ip, hop.Alternatives, hop.RttMs, hop.Lost, geo?.Asn, geo?.Organization, geo?.Country, false, carrier, line);
    }

    /// <summary>
    /// trace 一条线路的两个方向并存下来：正向是拨号方到监听方的地址（IPv4 用对外地址，IPv6 用 IPv6 地址），
    /// 回程是监听方到监听方看到的拨号方来源地址。拿不到地址、节点离线或不支持的方向跳过。返回存了几条。
    /// </summary>
    public async ValueTask<int> TraceLineAsync(LineView line, string source, CancellationToken ct)
    {
        if (!Enabled)
        {
            return 0;
        }

        int stored = 0;
        string? forward = line.IpVersion == IpVersions.V6 ? (line.Listener.Agent.Ipv6Host.Length > 0 ? line.Listener.Agent.Ipv6Host : null) : (line.Listener.Agent.PublicHost.Length > 0 ? line.Listener.Agent.PublicHost : null);
        if (forward is not null && _gateway.IsOnline(line.Dialer.Id) && await StoreAsync(line, TraceDirections.Forward, source, line.Dialer.Id, forward, ct))
        {
            stored++;
        }

        string? back = line.Connection?.Remote is { } remote && IPEndPoint.TryParse(remote, out IPEndPoint? endpoint) ? endpoint.Address.ToString() : null;
        if (back is not null && _gateway.IsOnline(line.Listener.Agent.Id) && await StoreAsync(line, TraceDirections.Reverse, source, line.Listener.Agent.Id, back, ct))
        {
            stored++;
        }

        return stored;
    }

    private async ValueTask<bool> StoreAsync(LineView line, string direction, string source, NodeId from, string target, CancellationToken ct)
    {
        Result<(RouteTrace Route, string? Error)> result;
        try
        {
            result = await TraceAsync(from, target, ct);
        }
        catch (Exception ex) when (ex is not OperationCanceledException)
        {
            Failed(ex, line.Key.Id, direction);
            return false;
        }

        if (!result.TryGet(out (RouteTrace Route, string? Error) done, out FleetError? error))
        {
            Skipped(line.Key.Id, direction, error.Code.Value);
            return false;
        }

        // 节点忙：没有测到东西，不存
        if (done.Error == "busy")
        {
            return false;
        }

        RouteTrace route = done.Route;
        await _store.AddAsync(
            new TraceRow(
                0, _time.GetUtcNow().ToUnixTimeMilliseconds(), line.Key.Listener, line.Key.Dialer, line.IpVersion, direction, source, target, route.Reached, route.Label, route.Line, route.FinalRttMs,
                done.Error, JsonSerializer.Serialize(route.Hops, TraceJsonContext.Default.IReadOnlyListTraceHop)),
            ct);
        return true;
    }

    /// <summary>
    /// 质量变差（自适应进入活跃，或 RTT 高于基线）时 trace 这条线路；同一条线路在冷却时间内只做一次。
    /// 节点上报的状态变化到这里；放进后台任务里做，不拖住心跳的处理。
    /// </summary>
    public bool ShouldTraceOnDegradation(string lineKey)
    {
        if (!Enabled || _options.TraceDegradationCooldownMinutes <= 0)
        {
            return false;
        }

        long now = _time.GetUtcNow().ToUnixTimeMilliseconds();
        long cooldown = _options.TraceDegradationCooldownMinutes * 60_000L;
        while (true)
        {
            if (_lastQuality.TryGetValue(lineKey, out long last))
            {
                if (now - last < cooldown)
                {
                    return false;
                }

                if (_lastQuality.TryUpdate(lineKey, now, last))
                {
                    return true;
                }
            }
            else if (_lastQuality.TryAdd(lineKey, now))
            {
                return true;
            }
        }
    }

    [LoggerMessage(Level = LogLevel.Warning, Message = "trace of {Line} ({Direction}) failed")]
    private partial void Failed(Exception exception, string line, string direction);

    [LoggerMessage(Level = LogLevel.Debug, Message = "trace of {Line} ({Direction}) skipped: {Code}")]
    private partial void Skipped(string line, string direction, string code);
}
