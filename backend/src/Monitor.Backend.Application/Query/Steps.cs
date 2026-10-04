using System.Globalization;

namespace Monitor.Backend.Application;

/// <summary>常用步长：1s 2s 5s 10s 15s 30s 1m 2m 5m 10m 15m 30m 1h 2h 3h 6h 12h 1d。</summary>
public static class Steps
{
    public const long Second = 1000;
    public const long Minute = 60 * Second;
    public const long Hour = 60 * Minute;
    public const long Day = 24 * Hour;

    /// <summary>每条曲线最多约 720 个点。</summary>
    public const int TargetPoints = 720;

    public static readonly IReadOnlyList<long> Common =
    [
        1 * Second, 2 * Second, 5 * Second, 10 * Second, 15 * Second, 30 * Second,
        1 * Minute, 2 * Minute, 5 * Minute, 10 * Minute, 15 * Minute, 30 * Minute,
        1 * Hour, 2 * Hour, 3 * Hour, 6 * Hour, 12 * Hour, 1 * Day,
    ];

    /// <summary>步长 = 常用步长中 ≥ 区间长度 / 720 的最小值。</summary>
    public static long Auto(long spanMs)
    {
        long wanted = (spanMs + TargetPoints - 1) / TargetPoints;
        foreach (long step in Common)
        {
            if (step >= wanted)
            {
                return step;
            }
        }

        return Common[^1];
    }

    public static bool TryParse(string text, out long ms)
    {
        foreach (long step in Common)
        {
            if (string.Equals(Format(step), text, StringComparison.Ordinal))
            {
                ms = step;
                return true;
            }
        }

        ms = 0;
        return false;
    }

    public static string Format(long ms)
    {
        if (ms % Day == 0)
        {
            return (ms / Day).ToString(CultureInfo.InvariantCulture) + "d";
        }

        if (ms % Hour == 0)
        {
            return (ms / Hour).ToString(CultureInfo.InvariantCulture) + "h";
        }

        if (ms % Minute == 0)
        {
            return (ms / Minute).ToString(CultureInfo.InvariantCulture) + "m";
        }

        return (ms / Second).ToString(CultureInfo.InvariantCulture) + "s";
    }

    /// <summary>不小于 <paramref name="step"/> 且是 <paramref name="width"/> 整数倍的最小常用步长。</summary>
    public static long Snap(long step, long width)
    {
        foreach (long candidate in Common)
        {
            if (candidate >= step && candidate % width == 0)
            {
                return candidate;
            }
        }

        return width;
    }

    public static long FloorTo(long ms, long step) => Math.DivRem(ms, step, out long rem) * step - (rem < 0 ? step : 0);

    public static long CeilTo(long ms, long step) => FloorTo(ms + step - 1, step);
}
