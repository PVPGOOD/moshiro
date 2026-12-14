using System.Collections.Concurrent;
using System.Net;
using System.Net.Sockets;

namespace MoShiro.Backend.Application;

/// <summary>
/// 查 hop 地址的归属（ASN、组织、国家），复用节点展示信息用的 <see cref="IGeoLookup"/>。同一个网段（IPv4 /24、IPv6 /48）的结果缓存一周，
/// 查不到的缓存十分钟；同一时间最多四个查询在飞，所以一次 trace 的十几个 hop 不会把查询服务打满，也不会重复查同一个网段。
/// </summary>
public sealed class AsnLookup : IDisposable
{
    private static readonly TimeSpan s_found = TimeSpan.FromDays(7);
    private static readonly TimeSpan s_missing = TimeSpan.FromMinutes(10);

    private readonly IGeoLookup _geo;
    private readonly TimeProvider _time;
    private readonly ConcurrentDictionary<string, Lazy<Task<(GeoInfo? Info, long ExpiresMs)>>> _cache = new();
    private readonly SemaphoreSlim _slots = new(4, 4);

    public AsnLookup(IGeoLookup geo, TimeProvider time)
    {
        _geo = geo;
        _time = time;
    }

    public async ValueTask<GeoInfo?> LookupAsync(IPAddress address, CancellationToken ct)
    {
        string key = PrefixOf(address);
        long now = _time.GetUtcNow().ToUnixTimeMilliseconds();
        Lazy<Task<(GeoInfo? Info, long ExpiresMs)>> entry = _cache.GetOrAdd(key, _ => new(() => FetchAsync(address, ct)));
        (GeoInfo? info, long expires) = await entry.Value.WaitAsync(ct);
        if (expires <= now)
        {
            _cache.TryRemove(new KeyValuePair<string, Lazy<Task<(GeoInfo?, long)>>>(key, entry));
            return await LookupAsync(address, ct);
        }

        return info;
    }

    private async Task<(GeoInfo? Info, long ExpiresMs)> FetchAsync(IPAddress address, CancellationToken ct)
    {
        await _slots.WaitAsync(ct);
        try
        {
            GeoInfo? info = await _geo.LookupAsync(address.ToString(), ct);
            return (info, _time.GetUtcNow().ToUnixTimeMilliseconds() + (long)(info is null ? s_missing : s_found).TotalMilliseconds);
        }
        finally
        {
            _slots.Release();
        }
    }

    public void Dispose() => _slots.Dispose();

    private static string PrefixOf(IPAddress address)
    {
        if (address.IsIPv4MappedToIPv6)
        {
            address = address.MapToIPv4();
        }

        byte[] b = address.GetAddressBytes();
        return address.AddressFamily == AddressFamily.InterNetwork ? $"{b[0]}.{b[1]}.{b[2]}" : Convert.ToHexString(b.AsSpan(0, 6));
    }
}
