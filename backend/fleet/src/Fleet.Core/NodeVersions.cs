using System.Globalization;

namespace Fleet.Core;

/// <summary>
/// 版本号比较，给「要求的最低版本」用。认得 <c>主.次.修订</c>，可以带预发布后缀；开发构建 <c>0.4.2-dev.73-5245f03</c> 按 <c>dev.73</c> 的序号比较，
/// 提交哈希不参与比较。同一个主次修订里，正式版高于任何预发布版。认不出来的版本号不拒绝（返回 false），免得一个奇怪的版本字符串把节点挡在门外。
/// </summary>
public static class NodeVersions
{
    private readonly record struct Parsed(int Major, int Minor, int Patch, bool Prerelease, long Dev, string Suffix);

    /// <summary><paramref name="actual"/> 低于 <paramref name="required"/> 返回 true；任何一个为空或无法解析返回 false。</summary>
    public static bool IsBelow(string? actual, string? required)
    {
        if (string.IsNullOrWhiteSpace(required) || string.IsNullOrWhiteSpace(actual))
        {
            return false;
        }

        if (!TryParse(actual, out Parsed have) || !TryParse(required, out Parsed need))
        {
            return false;
        }

        return Compare(have, need) < 0;
    }

    private static int Compare(Parsed a, Parsed b)
    {
        int core = (a.Major, a.Minor, a.Patch).CompareTo((b.Major, b.Minor, b.Patch));
        if (core != 0)
        {
            return core;
        }

        if (a.Prerelease != b.Prerelease)
        {
            return a.Prerelease ? -1 : 1; // 正式版高于预发布版
        }

        if (!a.Prerelease)
        {
            return 0;
        }

        int dev = a.Dev.CompareTo(b.Dev);
        return dev != 0 ? dev : 0;
    }

    private static bool TryParse(string text, out Parsed parsed)
    {
        parsed = default;
        string value = text.Trim().TrimStart('v');
        int plus = value.IndexOf('+', StringComparison.Ordinal);
        if (plus >= 0)
        {
            value = value[..plus];
        }

        int dash = value.IndexOf('-', StringComparison.Ordinal);
        string core = dash < 0 ? value : value[..dash];
        string suffix = dash < 0 ? "" : value[(dash + 1)..];
        string[] parts = core.Split('.');
        if (parts.Length != 3
            || !int.TryParse(parts[0], NumberStyles.None, CultureInfo.InvariantCulture, out int major)
            || !int.TryParse(parts[1], NumberStyles.None, CultureInfo.InvariantCulture, out int minor)
            || !int.TryParse(parts[2], NumberStyles.None, CultureInfo.InvariantCulture, out int patch))
        {
            return false;
        }

        long dev = 0;
        if (suffix.StartsWith("dev.", StringComparison.Ordinal))
        {
            string number = suffix[4..];
            int end = number.IndexOf('-', StringComparison.Ordinal);
            if (!long.TryParse(end < 0 ? number : number[..end], NumberStyles.None, CultureInfo.InvariantCulture, out dev))
            {
                return false;
            }
        }

        parsed = new Parsed(major, minor, patch, suffix.Length > 0, dev, suffix);
        return true;
    }
}
