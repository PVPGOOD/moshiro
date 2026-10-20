using System.Collections.Concurrent;
using System.Net;
using System.Net.Sockets;
using Fleet.Core;
using MoShiro.Protocol;

namespace MoShiro.Measurement;

/// <summary>An authenticated, per-stream QUIC Datagram delivered to a measurement block.</summary>
public readonly ref struct QuicDatagramDelivery
{
    private readonly Span<byte> _payload;
    private readonly MsQuicConnection _connection;
    private readonly DataPlaneCounters _counters;

    internal QuicDatagramDelivery(MeasurementDatagramHeader header, Span<byte> payload, long receiveUs, DataSession session, MsQuicConnection connection, DataPlaneCounters counters)
    {
        Header = header;
        _payload = payload;
        ReceiveUs = receiveUs;
        Session = session;
        _connection = connection;
        _counters = counters;
    }

    public MeasurementDatagramHeader Header { get; }
    public ReadOnlySpan<byte> Payload => _payload;
    public long ReceiveUs { get; }
    public DataSession Session { get; }

    public void ReplyAs(MeasurementDatagramType type)
    {
        _payload[3] = (byte)type;
        MeasurementDatagram.Seal(_payload, Session.Key);
        if (_connection.Send(_payload))
        {
            _counters.PacketOut();
        }
    }
}

public delegate void QuicDatagramHandler(in QuicDatagramDelivery delivery);

/// <summary>Authenticates datagrams, applies Agent admission policy, and dispatches by stream.</summary>
internal sealed class MeasurementDatagramRouter
{
    private readonly IDataSessions _sessions;
    private readonly IAdmission? _admission;
    private readonly MonoClock _clock;
    private readonly INodeLog _log;
    private long _lastDropLog;
    private readonly ConcurrentDictionary<uint, QuicDatagramHandler> _handlers = new();

    public MeasurementDatagramRouter(IDataSessions sessions, IAdmission? admission, MonoClock clock, DataPlaneCounters counters, INodeLog? log = null)
    {
        _sessions = sessions;
        _admission = admission;
        _clock = clock;
        _log = log ?? NullNodeLog.Instance;
        Counters = counters;
    }

    public DataPlaneCounters Counters { get; }

    public void Register(uint streamId, QuicDatagramHandler handler) => _handlers[streamId] = handler;

    public void Unregister(uint streamId) => _handlers.TryRemove(streamId, out _);

    public void Dispatch(MsQuicConnection connection, ReadOnlySpan<byte> datagram)
    {
        Counters.PacketIn();
        Span<byte> payload = stackalloc byte[MeasurementDatagram.MaxBytes];
        if (datagram.Length > payload.Length)
        {
            Counters.DropInvalid();
            LogDrop(connection, "oversize", datagram.Length);
            return;
        }

        datagram.CopyTo(payload);
        payload = payload[..datagram.Length];
        if (!MeasurementDatagram.TryParseHeader(payload, out MeasurementDatagramHeader header))
        {
            Counters.DropInvalid();
            LogDrop(connection, "invalid_header", datagram.Length);
            return;
        }
        if (!_handlers.TryGetValue(header.StreamId, out QuicDatagramHandler? handler))
        {
            Counters.DropInvalid();
            LogDrop(connection, "unknown_stream", datagram.Length, header.StreamId);
            return;
        }
        if (_sessions.Find(header.SessionId) is not { } session)
        {
            Counters.DropInvalid();
            LogDrop(connection, "unknown_session", datagram.Length, header.StreamId);
            return;
        }
        if (!MeasurementDatagram.VerifyMac(payload, session.Key))
        {
            Counters.DropInvalid();
            LogDrop(connection, "invalid_mac", datagram.Length, header.StreamId);
            return;
        }

        IPEndPoint? remote = connection.RefreshRemoteEndPoint();
        if (remote is null)
        {
            Counters.DropInvalid();
            LogDrop(connection, "missing_remote", datagram.Length, header.StreamId);
            return;
        }

        long receiveUs = _clock.NowUs();
        if (_admission is not null)
        {
            switch (_admission.AdmitDatagram(session, header, remote.Serialize(), receiveUs))
            {
                case Admission.Invalid:
                    Counters.DropInvalid();
                    LogDrop(connection, "admission_invalid", datagram.Length, header.StreamId);
                    return;
                case Admission.RateLimited:
                    Counters.DropRateLimited();
                    LogDrop(connection, "rate_limited", datagram.Length, header.StreamId);
                    return;
            }
        }

        session.BindDatagramConnection(connection);
        connection.NoteAuthenticatedDatagram(session.DiagnosticPeerId, header.StreamId);
        handler(new QuicDatagramDelivery(header, payload, receiveUs, session, connection, Counters));
    }

    private void LogDrop(MsQuicConnection connection, string reason, int bytes, uint? stream = null)
    {
        // One bounded throttle for this transport, regardless of attacker-controlled sources/streams.
        long now = _clock.Time.GetTimestamp();
        long previous = Interlocked.Read(ref _lastDropLog);
        if (previous != 0 && _clock.Time.GetElapsedTime(previous - 1, now) < TimeSpan.FromSeconds(30))
        {
            return;
        }
        if (Interlocked.CompareExchange(ref _lastDropLog, now + 1, previous) != previous)
        {
            return;
        }
        _log.Warn("measurement datagram dropped", ("phase", "measurement"), ("reason", reason),
            ("quic_id", connection.DiagnosticId), ("remote", connection.RemoteEndPoint), ("bytes", bytes), ("stream", stream),
            ("invalid_total", Counters.DroppedInvalid), ("rate_limited_total", Counters.DroppedRateLimited));
    }
}
