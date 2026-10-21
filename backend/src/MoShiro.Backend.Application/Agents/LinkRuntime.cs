using System.Collections.Concurrent;
using MoShiro.Protocol;

namespace MoShiro.Backend.Application;

/// <summary><paramref name="DownSinceMs"/>：控制层从什么时候起一直不是在线（Unix 毫秒）；在线时为空。重试会让控制层状态反复进出退避，所以由 Backend 连着记，不用状态自己的时间。</summary>
public sealed record ReportedLink(LinkHealth Health, long AtMs, long? DownSinceMs = null);

/// <summary>Latest per-line control and task health reported by dialing nodes. Volatile runtime state, not historical metrics.</summary>
public sealed class LinkRuntime
{
    private readonly ConcurrentDictionary<(string Dialer, string Listener, string IpVersion), ReportedLink> _links = new();

    public ReportedLink? Get(string dialerId, string listenerId, string ipVersion) =>
        _links.TryGetValue((dialerId, listenerId, ipVersion), out ReportedLink? snapshot) ? snapshot : null;

    public void Replace(string dialerId, long atMs, IReadOnlyList<LinkHealth> links)
    {
        var current = new HashSet<(string Dialer, string Listener, string IpVersion)>();
        foreach (LinkHealth link in links)
        {
            var key = (dialerId, link.ListenerId, link.IpVersion);
            current.Add(key);
            long? downSince = link.Control.State == ControlState.Up ? null : _links.TryGetValue(key, out ReportedLink? previous) && previous.DownSinceMs is { } since ? since : atMs;
            _links[key] = new ReportedLink(link, atMs, downSince);
        }

        foreach ((string Dialer, string Listener, string IpVersion) key in _links.Keys.Where(k => k.Dialer == dialerId && !current.Contains(k)))
        {
            _links.TryRemove(key, out _);
        }
    }

    /// <summary>拨号方与 Backend 的连接中断：它到各监听方的线路状态不再可知，按控制层退避显示，保留最后一次的统计。</summary>
    public void MarkDialerOffline(string dialerId, long atMs)
    {
        foreach (KeyValuePair<(string Dialer, string Listener, string IpVersion), ReportedLink> pair in _links.ToArray().Where(p => p.Key.Dialer == dialerId))
        {
            LinkHealth old = pair.Value.Health;
            old.Control.State = ControlState.Backoff;
            old.Control.SinceMs = atMs;
            old.Control.LastError = new LinkFault { Phase = "backend", Kind = "node_offline", Message = "节点与 Backend 的连接中断" };
            old.Control.RetryInMs = null;
            old.Task.Quic.State = QuicState.Idle;
            old.Task.Quic.RetryInMs = null;
            _links[pair.Key] = new ReportedLink(old, atMs, pair.Value.DownSinceMs ?? atMs);
        }
    }
}
