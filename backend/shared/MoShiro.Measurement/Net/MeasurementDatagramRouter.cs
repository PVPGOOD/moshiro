using System.Collections.Concurrent;
using System.Net;
using System.Net.Sockets;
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
    private readonly ConcurrentDictionary<uint, QuicDatagramHandler> _handlers = new();

    public MeasurementDatagramRouter(IDataSessions sessions, IAdmission? admission, MonoClock clock, DataPlaneCounters counters)
    {
        _sessions = sessions;
        _admission = admission;
        _clock = clock;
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
            return;
        }

        datagram.CopyTo(payload);
        payload = payload[..datagram.Length];
        if (!MeasurementDatagram.TryParseHeader(payload, out MeasurementDatagramHeader header)
            || !_handlers.TryGetValue(header.StreamId, out QuicDatagramHandler? handler)
            || _sessions.Find(header.SessionId) is not { } session
            || !MeasurementDatagram.VerifyMac(payload, session.Key))
        {
            Counters.DropInvalid();
            return;
        }

        IPEndPoint? remote = connection.RefreshRemoteEndPoint();
        if (remote is null)
        {
            Counters.DropInvalid();
            return;
        }

        long receiveUs = _clock.NowUs();
        if (_admission is not null)
        {
            switch (_admission.AdmitDatagram(session, header, remote.Serialize(), receiveUs))
            {
                case Admission.Invalid:
                    Counters.DropInvalid();
                    return;
                case Admission.RateLimited:
                    Counters.DropRateLimited();
                    return;
            }
        }

        session.BindDatagramConnection(connection);
        handler(new QuicDatagramDelivery(header, payload, receiveUs, session, connection, Counters));
    }
}
