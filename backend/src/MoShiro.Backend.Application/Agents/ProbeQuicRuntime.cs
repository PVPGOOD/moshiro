using System.Collections.Concurrent;
using MoShiro.Protocol;

namespace MoShiro.Backend.Application;

public sealed record ProbeQuicLinkSnapshot(ProbeQuicLinkHealth Health, long AtMs);

/// <summary>Latest per-line QUIC health reported by connected Probes. Volatile runtime state, not historical metrics.</summary>
public sealed class ProbeQuicRuntime
{
    private readonly ConcurrentDictionary<(string Probe, string Agent, string IpVersion), ProbeQuicLinkSnapshot> _links = new();

    public ProbeQuicLinkSnapshot? Get(string probeId, string agentId, string ipVersion) =>
        _links.TryGetValue((probeId, agentId, ipVersion), out ProbeQuicLinkSnapshot? snapshot) ? snapshot : null;

    public void Replace(string probeId, long atMs, IReadOnlyList<ProbeQuicLinkHealth> links)
    {
        var current = new HashSet<(string Probe, string Agent, string IpVersion)>();
        foreach (ProbeQuicLinkHealth link in links)
        {
            var key = (probeId, link.AgentId, link.IpVersion);
            current.Add(key);
            _links[key] = new ProbeQuicLinkSnapshot(link, atMs);
        }

        foreach ((string Probe, string Agent, string IpVersion) key in _links.Keys.Where(k => k.Probe == probeId && !current.Contains(k)))
        {
            _links.TryRemove(key, out _);
        }
    }

    public void MarkProbeOffline(string probeId, long atMs)
    {
        foreach (KeyValuePair<(string Probe, string Agent, string IpVersion), ProbeQuicLinkSnapshot> pair in _links.ToArray().Where(p => p.Key.Probe == probeId))
        {
            ProbeQuicLinkHealth old = pair.Value.Health;
            _links[pair.Key] = new ProbeQuicLinkSnapshot(new ProbeQuicLinkHealth
            {
                AgentId = old.AgentId,
                IpVersion = old.IpVersion,
                Connected = false,
                State = ProbeLinkAttemptState.RetryWait,
                LastError = "Probe 与 Backend 的连接中断",
                RetryAttempt = old.RetryAttempt,
                RetryInMs = old.RetryInMs,
                HandshakeAttempts = old.HandshakeAttempts,
                HandshakeSuccesses = old.HandshakeSuccesses,
                HandshakeFailures = old.HandshakeFailures,
                HandshakeTimeouts = old.HandshakeTimeouts,
                HandshakeP95Ms = old.HandshakeP95Ms,
                HandshakeSampleCount = old.HandshakeSampleCount,
                TransportPacketLossRate = old.TransportPacketLossRate,
                TransportPacketsSent = old.TransportPacketsSent,
                TransportCongestionEvents = old.TransportCongestionEvents,
                TransportEcnCongestionEvents = old.TransportEcnCongestionEvents,
                PathMtu = old.PathMtu,
            }, atMs);
        }
    }
}
