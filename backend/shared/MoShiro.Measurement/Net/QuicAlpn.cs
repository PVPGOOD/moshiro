namespace MoShiro.Measurement;

/// <summary>The application protocol negotiated by the Agent and 拨号方 QUIC endpoints.</summary>
internal static class QuicAlpn
{
    internal static readonly byte[] Value = "h3"u8.ToArray();
}
