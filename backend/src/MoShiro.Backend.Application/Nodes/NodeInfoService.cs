using System.Collections.Concurrent;
using System.Net;
using System.Net.Sockets;
using MoShiro.Protocol;

namespace MoShiro.Backend.Application;

/// <summary>
/// 节点的展示信息：系统和架构（节点自报），国家和运营商（Backend 用节点的来源地址查一次）。
/// <list type="bullet">
/// <item>拨号方、Agent 不访问任何外部服务（客户的防火墙常常要审计），查询只由 Backend 发起。</item>
/// <item>只查公网地址：回环、内网、CGNAT、链路本地的地址一律不发出去。</item>
/// <item>查询结果只留国家代码和运营商；IP 不对外，也不和展示信息一起返回。</item>
/// </list>
/// </summary>
public sealed class NodeInfoService
{
    /// <summary>同一个地址已经查过的结果保留多久，过期后在节点下次出现时重新查（运营商偶尔会变）。</summary>
    private static readonly TimeSpan s_geoTtl = TimeSpan.FromDays(7);

    /// <summary>查询失败之后多久再试。</summary>
    private static readonly TimeSpan s_retryAfter = TimeSpan.FromMinutes(10);

    private readonly INodeMetaStore _store;
    private readonly IGeoLookup _geo;
    private readonly TimeProvider _time;
    private readonly ConcurrentDictionary<string, NodeMeta> _cache = new();
    private readonly ConcurrentDictionary<string, byte> _inflight = new();
    private readonly ConcurrentDictionary<string, long> _lastTry = new();
    private Task? _load;

    /// <summary>某个节点的国家变了（第一次查到或查到了不同的结果）时调用：线路的默认方向取决于国家，需要重新下发。</summary>
    public Func<ValueTask>? OnCountryChanged { get; set; }

    public NodeInfoService(INodeMetaStore store, IGeoLookup geo, TimeProvider time)
    {
        _store = store;
        _geo = geo;
        _time = time;
    }

    /// <summary>所有节点的展示信息（Agent）。</summary>
    public async ValueTask<IReadOnlyList<NodeInfo>> ListAsync(CancellationToken ct)
    {
        await EnsureLoadedAsync(ct);
        return [.. _cache.Values.Select(m => m.Info)];
    }

    /// <summary>
    /// 手动指定节点的运营商（telecom / unicom / mobile / broadnet / other）；传 null 回到自动识别（下次节点出现时重新查）。
    /// 返回 false 表示取值不认识。
    /// </summary>
    public async ValueTask<bool> SetIspAsync(string nodeId, string? key, CancellationToken ct)
    {
        await EnsureLoadedAsync(ct);
        NodeMeta current = _cache.TryGetValue(nodeId, out NodeMeta? found) ? found : Empty(nodeId);
        if (key is null)
        {
            // 清掉手动值，并让下一次心跳重新查询
            await SaveAsync(current with { Info = current.Info with { IspKey = null, IspName = null, IspManual = false }, GeoHost = null, GeoAtMs = 0, UpdatedAtMs = Now() }, ct);
            return true;
        }

        string? name = IspClassifier.NameOf(key);
        if (name is null)
        {
            return false;
        }

        await SaveAsync(current with { Info = current.Info with { IspKey = key, IspName = name, IspManual = true }, UpdatedAtMs = Now() }, ct);
        return true;
    }

    /// <summary>节点自报的系统、架构和构建信息；没有变化就不写库。</summary>
    public async ValueTask SetPlatformAsync(string nodeId, PlatformInfo? platform, CancellationToken ct)
    {
        if (platform is null)
        {
            return;
        }

        await EnsureLoadedAsync(ct);
        NodeMeta current = _cache.TryGetValue(nodeId, out NodeMeta? found) ? found : Empty(nodeId);
        string? os = Clean(platform.Os, 16);
        string? name = Clean(platform.Name, 40);
        string? arch = Clean(platform.Arch, 16);
        string? version = Clean(platform.Version, 32);
        string? tag = Clean(platform.Tag, 64);
        string? commit = Clean(platform.Commit, 40);
        string? builtAt = Clean(platform.BuiltAt, 32);
        NodeInfo i = current.Info;
        if (i.Os == os && i.OsName == name && i.Arch == arch && i.Version == version && i.Tag == tag && i.Commit == commit && i.BuiltAt == builtAt)
        {
            return;
        }

        await SaveAsync(current with { Info = i with { Os = os, OsName = name, Arch = arch, Version = version, Tag = tag, Commit = commit, BuiltAt = builtAt }, UpdatedAtMs = Now() }, ct);
    }

    /// <summary>Keep the displayed build version aligned with the authenticated Fleet hello, even if platform metadata is absent.</summary>
    public async ValueTask SetVersionAsync(string nodeId, string? version, CancellationToken ct)
    {
        string? clean = Clean(version, 32);
        if (clean is null)
        {
            return;
        }

        await EnsureLoadedAsync(ct);
        NodeMeta current = _cache.TryGetValue(nodeId, out NodeMeta? found) ? found : Empty(nodeId);
        if (current.Info.Version == clean)
        {
            return;
        }

        await SaveAsync(current with { Info = current.Info with { Version = clean }, UpdatedAtMs = Now() }, ct);
    }

    /// <summary>
    /// 节点从某个地址连上来了：查一次它的国家和运营商。已经查过同一个地址（并且没过期）就什么也不做；
    /// 私有地址不查；查询失败或服务关着，不影响别的，隔一阵再试。
    /// </summary>
    public async ValueTask ObserveAddressAsync(string nodeId, string? host, CancellationToken ct)
    {
        host = host?.Trim();
        _lastTry[nodeId] = Now();
        if (string.IsNullOrEmpty(host) || !IsPublic(host) || !_inflight.TryAdd(nodeId, 0))
        {
            return;
        }

        try
        {
            await EnsureLoadedAsync(ct);
            NodeMeta current = _cache.TryGetValue(nodeId, out NodeMeta? found) ? found : Empty(nodeId);
            long now = Now();
            bool same = string.Equals(current.GeoHost, host, StringComparison.OrdinalIgnoreCase);
            bool fresh = current.Info.Country is not null && now - current.GeoAtMs < s_geoTtl.TotalMilliseconds;
            bool recentlyFailed = current.Info.Country is null && now - current.GeoAtMs < s_retryAfter.TotalMilliseconds;
            if (same && (fresh || recentlyFailed))
            {
                return;
            }

            GeoInfo? geo = await _geo.LookupAsync(host, ct);
            if (geo is null || geo.IsPrivate || string.IsNullOrEmpty(geo.Country))
            {
                // 记下这次没查到（地址和时间），免得每次心跳都去查
                await SaveAsync(current with { GeoHost = host, GeoAtMs = now, UpdatedAtMs = now }, ct);
                return;
            }

            string country = geo.Country.ToUpperInvariant();
            bool countryChanged = !string.Equals(current.Info.Country, country, StringComparison.Ordinal);
            if (current.Info.IspManual)
            {
                // 运营商是手动指定的：只更新国家，不覆盖运营商
                await SaveAsync(current with { Info = current.Info with { Country = country }, GeoHost = host, GeoAtMs = now, UpdatedAtMs = now }, ct);
            }
            else
            {
                (string key, string name) = IspClassifier.Classify(geo.Asn, geo.Organization);
                await SaveAsync(current with { Info = current.Info with { Country = country, IspKey = key, IspName = Clean(name, 40) }, GeoHost = host, GeoAtMs = now, UpdatedAtMs = now }, ct);
            }

            if (countryChanged && OnCountryChanged is { } notify)
            {
                await notify();
            }
        }
        finally
        {
            _inflight.TryRemove(nodeId, out _);
        }
    }

    /// <summary>国家还没查到、并且离上一次尝试已经过了重试间隔：调用方可以再查一次（心跳里调，不会每次都真去查）。</summary>
    public bool ShouldRetryGeo(string nodeId)
    {
        if (_cache.TryGetValue(nodeId, out NodeMeta? meta) && (meta.Info.Country is not null || meta.Info.IspManual))
        {
            return false;
        }

        return !_lastTry.TryGetValue(nodeId, out long at) || Now() - at >= s_retryAfter.TotalMilliseconds;
    }

    /// <summary>Agent 报告某个 拨号方 连着它：在后台用 拨号方 的来源地址查国家和运营商（系统信息是 拨号方 自己连上面板时报的）。出错只吞掉。</summary>
    public void ObserveDialerInBackground(string dialerId, string? remote) =>
        _ = Task.Run(async () =>
        {
            try
            {
                using var cts = new CancellationTokenSource(TimeSpan.FromSeconds(15));
                await ObserveAddressAsync(dialerId, remote, cts.Token);
            }
            catch (Exception ex) when (ex is OperationCanceledException or InvalidOperationException or IOException)
            {
                // 展示信息拿不到也没关系，下次再试
            }
        });

    /// <summary>Agent 打招呼（hello）：记下它的系统信息，并用它的公开地址在后台查国家和运营商。</summary>
    public void ObserveAgentInBackground(string agentId, string? publicHost, PlatformInfo? platform) =>
        _ = Task.Run(async () =>
        {
            try
            {
                using var cts = new CancellationTokenSource(TimeSpan.FromSeconds(15));
                await SetPlatformAsync(agentId, platform, cts.Token);
                await ObserveAddressAsync(agentId, publicHost, cts.Token);
            }
            catch (Exception ex) when (ex is OperationCanceledException or InvalidOperationException or IOException)
            {
                // 同上
            }
        });

    public async ValueTask ForgetAsync(string nodeId, CancellationToken ct)
    {
        _cache.TryRemove(nodeId, out _);
        await _store.DeleteAsync(nodeId, ct);
    }

    /// <summary>公网地址才值得查：回环、内网、CGNAT、链路本地、未指定的地址一律不发出去。域名放行（由查询服务自己解析）。</summary>
    public static bool IsPublic(string host)
    {
        if (!IPAddress.TryParse(host, out IPAddress? ip))
        {
            return host.Contains('.', StringComparison.Ordinal) && !host.EndsWith(".local", StringComparison.OrdinalIgnoreCase) && !host.EndsWith(".internal", StringComparison.OrdinalIgnoreCase);
        }

        if (IPAddress.IsLoopback(ip) || ip.Equals(IPAddress.Any) || ip.Equals(IPAddress.IPv6Any) || ip.Equals(IPAddress.None))
        {
            return false;
        }

        if (ip.IsIPv4MappedToIPv6)
        {
            ip = ip.MapToIPv4();
        }

        if (ip.AddressFamily == AddressFamily.InterNetwork)
        {
            byte[] b = ip.GetAddressBytes();
            return !(b[0] == 10
                || (b[0] == 172 && b[1] is >= 16 and <= 31)
                || (b[0] == 192 && b[1] == 168)
                || (b[0] == 169 && b[1] == 254)
                || (b[0] == 100 && b[1] is >= 64 and <= 127)
                || b[0] == 0
                || b[0] >= 224);
        }

        byte[] v6 = ip.GetAddressBytes();
        bool linkLocal = v6[0] == 0xfe && (v6[1] & 0xc0) == 0x80;
        bool uniqueLocal = (v6[0] & 0xfe) == 0xfc;
        bool multicast = v6[0] == 0xff;
        return !(linkLocal || uniqueLocal || multicast);
    }

    /// <summary>第一次用到时从库里读一次（只读一次，之后都在内存里）。</summary>
    private async ValueTask EnsureLoadedAsync(CancellationToken ct)
    {
        Task load = Volatile.Read(ref _load) ?? Interlocked.CompareExchange(ref _load, LoadAsync(), null) ?? _load!;
        await load.WaitAsync(ct);
    }

    private async Task LoadAsync()
    {
        foreach (NodeMeta meta in await _store.ListAsync(CancellationToken.None))
        {
            _cache.TryAdd(meta.Info.NodeId, meta);
        }
    }

    private async ValueTask SaveAsync(NodeMeta meta, CancellationToken ct)
    {
        _cache[meta.Info.NodeId] = meta;
        await _store.SaveAsync(meta, ct);
    }

    private long Now() => _time.GetUtcNow().ToUnixTimeMilliseconds();

    private static NodeMeta Empty(string nodeId) => new(new NodeInfo(nodeId, null, null, null, null, null, null), null, 0, 0);

    /// <summary>节点自报的字符串只用于展示：去掉首尾空白，截断，没有内容就当没有。</summary>
    private static string? Clean(string? text, int max)
    {
        string trimmed = text?.Trim() ?? string.Empty;
        return trimmed.Length == 0 ? null : trimmed.Length > max ? trimmed[..max] : trimmed;
    }
}
