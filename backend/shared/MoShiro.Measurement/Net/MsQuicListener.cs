using System.Collections.Concurrent;
using System.Net;
using System.Net.Sockets;
using System.Runtime.InteropServices;
using System.Security.Cryptography.X509Certificates;
using Fleet.Core;

namespace MoShiro.Measurement;

/// <summary>Agent-side MsQuic listener. Measurement frames arrive only as QUIC DATAGRAM frames.</summary>
internal sealed class MsQuicListener : IAsyncDisposable
{
    private const int QuicAddressBytes = 28;
    private const uint ListenerEventNewConnection = 0;
    private const uint ListenerLocalAddress = 0x04000000;
    private static readonly MsQuicApi.ListenerCallback s_callback = OnListenerEvent;

    private readonly IReadOnlyList<IPAddress> _bindAddresses;
    private readonly IReadOnlyList<int> _ports;
    private readonly MsQuicDatagramCallback _datagramHandler;
    private readonly INodeLog _log;
    private readonly Action<IPEndPoint>? _peerAddressChanged;
    private readonly X509Certificate2 _certificate;
    private readonly QuicSettings? _settings;
    private readonly GCHandle _self;
    private readonly ConcurrentDictionary<nint, MsQuicConnection> _connections = new();
    private readonly List<nint> _listeners = [];
    private nint _registration;
    private nint _configuration;
    private int _disposed;

    public MsQuicListener(
        IPAddress bindAddress,
        IReadOnlyList<int> ports,
        X509Certificate2 certificate,
        MsQuicDatagramCallback datagramHandler,
        INodeLog log,
        Action<IPEndPoint>? peerAddressChanged,
        QuicSettings? settings = null)
    {
        _settings = settings;
        // MsQuic opens dual-mode wildcard sockets, but filters incoming connections using
        // the address family supplied to ListenerStart. An IPv6Any listener alone rejects
        // IPv4-mapped connections with TLS alert 120 (no_application_protocol).
        _bindAddresses = OperatingSystem.IsLinux() && bindAddress.Equals(IPAddress.IPv6Any)
            ? [IPAddress.Any, IPAddress.IPv6Any]
            : [bindAddress];
        _ports = ports.Count == 0 ? [7443] : ports;
        _certificate = certificate;
        _datagramHandler = datagramHandler;
        _log = log;
        _peerAddressChanged = peerAddressChanged;
        _self = GCHandle.Alloc(this);
    }

    public IReadOnlyList<int> BoundPorts { get; private set; } = [];

    public void Start()
    {
        if (_registration != 0)
        {
            throw new InvalidOperationException("MsQuic listener is already started.");
        }

        _registration = MsQuicApi.RegistrationOpen("moshiro-agent");
        try
        {
            _configuration = MsQuicApi.ConfigurationOpen(_registration, QuicAlpn.Value, _settings);
            MsQuicConnection.LoadServerCredentials(_configuration, _certificate);
            var bound = new List<int>(_ports.Count * _bindAddresses.Count);
            foreach (int port in _ports)
            {
                int effectivePort = port;
                foreach (IPAddress bindAddress in _bindAddresses)
                {
                    nint listener = MsQuicApi.ListenerOpen(_registration, s_callback, GCHandle.ToIntPtr(_self));
                    _listeners.Add(listener);
                    byte[] address = Serialize(new IPEndPoint(bindAddress, effectivePort));
                    MsQuicApi.ListenerStart(listener, QuicAlpn.Value, address);
                    effectivePort = ReadPort(MsQuicApi.GetAddress(listener, ListenerLocalAddress));
                    bound.Add(effectivePort);
                    _log.Info("QUIC listener ready", ("bind", bindAddress), ("port", effectivePort),
                        ("ip_version", bindAddress.AddressFamily == AddressFamily.InterNetworkV6 ? "ipv6" : "ipv4"));
                }
            }

            BoundPorts = bound.Distinct().ToArray();
        }
        catch
        {
            foreach (nint listener in _listeners)
            {
                MsQuicApi.ListenerStop(listener);
                MsQuicApi.ListenerClose(listener);
            }

            _listeners.Clear();
            DisposeHandles();
            throw;
        }
    }

    public async ValueTask DisposeAsync()
    {
        if (Interlocked.Exchange(ref _disposed, 1) != 0)
        {
            return;
        }

        foreach (nint listener in _listeners)
        {
            MsQuicApi.ListenerStop(listener);
        }

        foreach (nint listener in _listeners)
        {
            MsQuicApi.ListenerClose(listener);
        }

        _listeners.Clear();
        MsQuicConnection[] connections = [.. _connections.Values];
        await Task.WhenAll(connections.Select(c => c.DisposeAsync().AsTask())).ConfigureAwait(false);
        DisposeHandles();
        _self.Free();
    }

    private static uint OnListenerEvent(nint listener, nint context, nint @event)
    {
        try
        {
            var owner = (MsQuicListener)GCHandle.FromIntPtr(context).Target!;
            uint eventType = unchecked((uint)Marshal.ReadInt32(@event));
            if (eventType != ListenerEventNewConnection || Volatile.Read(ref owner._disposed) != 0)
            {
                return 1;
            }

            nint connectionHandle = Marshal.ReadIntPtr(@event, IntPtr.Size * 2);
            MsQuicConnection? connection = null;
            connection = MsQuicConnection.Accept(
                connectionHandle,
                owner._configuration,
                owner._datagramHandler,
                owner._log,
                closed => owner._connections.TryRemove(connectionHandle, out _),
                owner._peerAddressChanged);
            if (!owner._connections.TryAdd(connectionHandle, connection))
            {
                _ = connection.DisposeAsync().AsTask();
                return 1;
            }

            return 0;
        }
        catch (Exception ex)
        {
            try
            {
                if (context != 0 && GCHandle.FromIntPtr(context).Target is MsQuicListener owner)
                {
                    owner._log.Error("MsQuic listener callback failed", ("err", ex.Message));
                }
            }
            catch
            {
                // Keep exceptions inside the native callback boundary.
            }

            return 1;
        }
    }

    private void DisposeHandles()
    {
        if (_configuration != 0)
        {
            MsQuicApi.ConfigurationClose(_configuration);
            _configuration = 0;
        }

        if (_registration != 0)
        {
            MsQuicApi.RegistrationClose(_registration);
            _registration = 0;
        }
    }

    private static byte[] Serialize(IPEndPoint endpoint)
    {
        SocketAddress source = endpoint.Serialize();
        byte[] address = new byte[QuicAddressBytes];
        for (int i = 0; i < source.Size; i++)
        {
            address[i] = source[i];
        }

        return address;
    }

    private static int ReadPort(byte[] address)
    {
        if (address.Length < 4)
        {
            throw new InvalidOperationException("MsQuic returned a truncated bound address.");
        }

        return (address[2] << 8) | address[3];
    }
}
