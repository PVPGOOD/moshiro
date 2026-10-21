namespace MoShiro.Agent;

/// <summary>Reconnect cadence for the control connection of a single dialer-to-listener path: 1, 2, 4, 8, 16, then five 32-second waits, then once per minute.</summary>
public sealed class ControlBackoff
{
    private static readonly TimeSpan[] s_delays =
    [
        TimeSpan.FromSeconds(1),
        TimeSpan.FromSeconds(2),
        TimeSpan.FromSeconds(4),
        TimeSpan.FromSeconds(8),
        TimeSpan.FromSeconds(16),
        TimeSpan.FromSeconds(32),
        TimeSpan.FromSeconds(32),
        TimeSpan.FromSeconds(32),
        TimeSpan.FromSeconds(32),
        TimeSpan.FromSeconds(32),
    ];

    private int _attempt;

    public int Attempts => Volatile.Read(ref _attempt);

    public TimeSpan Next()
    {
        int attempt = Interlocked.Increment(ref _attempt) - 1;
        return attempt < s_delays.Length ? s_delays[attempt] : TimeSpan.FromMinutes(1);
    }

    public void Reset() => Interlocked.Exchange(ref _attempt, 0);
}
