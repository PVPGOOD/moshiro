using System.Net;
using System.Net.Sockets;
using System.Security.Cryptography.X509Certificates;
using Fleet.Core;

namespace MoShiro.Measurement;

/// <summary>
/// Measurement data transport. Agent instances listen on configured QUIC UDP ports; Probe instances
/// open one QUIC connection from a newly selected ephemeral source port. Measurement frames are sent
/// only with MsQuic DATAGRAM calls; the existing TLS peer connection continues to carry session control.
/// </summary>
public sealed class QuicDatagramTransport : IDisposable, IAsyncDisposable
{
    private readonly MeasurementDatagramRouter _router;
    private readonly INodeLog _log;
    private readonly MsQuicDatagramCallback _onDatagram;
    private readonly IPAddress _bind;
    private readonly IReadOnlyList<int> _ports;
    private readonly X509Certificate2? _serverCertificate;
    private readonly DataSession? _clientSession;
    private readonly IPEndPoint? _remote;
    private readonly byte[]? _peerSpki;
    private readonly int _previousSourcePort;
    private readonly TaskCompletionSource _clientReady = new(TaskCreationOptions.RunContinuationsAsynchronously);
    private MsQuicListener? _listener;
    private MsQuicConnection? _client;
    private int _disposed;

    /// <summary>Constructs an Agent-side QUIC listener.</summary>
    public QuicDatagramTransport(IDataSessions sessions, IAdmission? admission, MonoClock clock, DataPlaneCounters counters, INodeLog log, IPAddress bind, IReadOnlyList<int> ports, X509Certificate2 serverCertificate)
    {
        _router = new MeasurementDatagramRouter(sessions, admission, clock, counters);
        _log = log;
        _onDatagram = _router.Dispatch;
        _bind = bind;
        _ports = ports;
        _serverCertificate = serverCertificate;
    }

    /// <summary>Constructs a Probe-side QUIC dialer for one Agent session.</summary>
    public QuicDatagramTransport(DataSession session, MonoClock clock, DataPlaneCounters counters, INodeLog log, IPEndPoint remote, byte[] peerSpki, int previousSourcePort)
    {
        _router = new MeasurementDatagramRouter(new SingleSession(session), null, clock, counters);
        _log = log;
        _onDatagram = _router.Dispatch;
        _bind = remote.AddressFamily == AddressFamily.InterNetworkV6 ? IPAddress.IPv6Any : IPAddress.Any;
        _ports = [];
        _clientSession = session;
        _remote = remote;
        _peerSpki = peerSpki;
        _previousSourcePort = previousSourcePort;
    }

    public IReadOnlyList<int> BoundPorts { get; private set; } = [];

    public DataPlaneCounters Counters => _router.Counters;

    public bool IsConnected => _client?.IsReady == true;

    public double? HandshakeDurationMs => _client?.HandshakeDurationMs;

    public QuicTransportSnapshot? GetTransportSnapshot()
    {
        if (_client is null || !_client.TryGetStatistics(out MsQuicApi.QuicStatisticsV2 stats))
        {
            return null;
        }

        ulong lost = stats.SendSuspectedLostPackets >= stats.SendSpuriousLostPackets
            ? stats.SendSuspectedLostPackets - stats.SendSpuriousLostPackets
            : 0;
        double? packetLossRate = stats.SendTotalPackets > 0 ? lost * 100.0 / stats.SendTotalPackets : null;
        return new QuicTransportSnapshot(packetLossRate, stats.SendTotalPackets, stats.SendCongestionCount, stats.SendEcnCongestionCount, stats.SendPathMtu);
    }

    public void Bind()
    {
        if (_remote is not null)
        {
            return;
        }

        if (_listener is not null)
        {
            throw new InvalidOperationException("QUIC listener is already bound.");
        }

        _listener = new MsQuicListener(_bind, _ports, _serverCertificate!, _onDatagram, _log, null);
        _listener.Start();
        BoundPorts = _listener.BoundPorts;
    }

    public async Task ConnectAsync(CancellationToken ct)
    {
        if (_remote is null || _clientSession is null || _peerSpki is null)
        {
            throw new InvalidOperationException("Only Probe-side QUIC transports can connect.");
        }

        try
        {
            int sourcePort = SelectSourcePort(_remote.AddressFamily, _previousSourcePort);
            _client = await MsQuicConnection.ConnectAsync(
                _remote.Address,
                _remote.Port,
                sourcePort,
                _peerSpki,
                _onDatagram,
                _log,
                ct);
            _clientSession.BindDatagramConnection(_client);
            BoundPorts = _client.LocalEndPoint is { } local ? [local.Port] : [sourcePort];
            _clientReady.TrySetResult();
        }
        catch (Exception ex)
        {
            _log.Error("QUIC client connection failed", ("err", ex.Message));
            _clientReady.TrySetException(ex);
            throw;
        }
    }

    public Task WaitUntilConnectedAsync(CancellationToken ct) => _remote is null ? Task.CompletedTask : _clientReady.Task.WaitAsync(ct);

    public void Register(uint streamId, QuicDatagramHandler handler) => _router.Register(streamId, handler);

    public void Unregister(uint streamId) => _router.Unregister(streamId);

    /// <summary>Sends one measurement datagram on the connection for the supplied session.</summary>
    public bool Send(DataSession session, EndPoint target, ReadOnlySpan<byte> packet)
    {
        _ = target; // A QUIC connection owns its path; the Agent learns it from authenticated datagrams.
        if (session.DatagramConnection?.Send(packet) == true)
        {
            _router.Counters.PacketOut();
            return true;
        }

        return false;
    }

    public async Task RunAsync(CancellationToken ct)
    {
        if (_remote is not null)
        {
            await _clientReady.Task.WaitAsync(ct);
            await _client!.WaitForShutdownAsync().WaitAsync(ct);
            return;
        }

        try
        {
            await Task.Delay(Timeout.InfiniteTimeSpan, ct);
        }
        catch (OperationCanceledException) when (ct.IsCancellationRequested)
        {
            // Listener lifetime is controlled by AgentApp.
        }
    }

    public void Dispose()
    {
        if (Interlocked.Exchange(ref _disposed, 1) != 0)
        {
            return;
        }

        _ = DisposeNativeResourcesAsync();
    }

    public async ValueTask DisposeAsync()
    {
        if (Interlocked.Exchange(ref _disposed, 1) != 0)
        {
            return;
        }

        await DisposeNativeResourcesAsync().ConfigureAwait(false);
    }

    private async Task DisposeNativeResourcesAsync()
    {
        try
        {
            if (_client is not null)
            {
                await _client.DisposeAsync().ConfigureAwait(false);
            }

            if (_listener is not null)
            {
                await _listener.DisposeAsync().ConfigureAwait(false);
            }
        }
        catch (Exception ex) when (ex is IOException or InvalidOperationException or ObjectDisposedException)
        {
            _log.Error("QUIC datagram transport shutdown failed", ("err", ex.Message));
        }
    }

    private static int SelectSourcePort(AddressFamily family, int previousPort)
    {
        IPAddress local = family == AddressFamily.InterNetworkV6 ? IPAddress.IPv6Any : IPAddress.Any;
        for (int attempt = 0; attempt < 8; attempt++)
        {
            using var socket = new Socket(family, SocketType.Dgram, ProtocolType.Udp);
            socket.Bind(new IPEndPoint(local, 0));
            int port = ((IPEndPoint)socket.LocalEndPoint!).Port;
            if (port != previousPort)
            {
                return port;
            }
        }

        throw new SocketException((int)SocketError.AddressAlreadyInUse);
    }
}
