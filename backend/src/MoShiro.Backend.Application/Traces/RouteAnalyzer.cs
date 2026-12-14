using System.Net;
using System.Net.Sockets;

namespace MoShiro.Backend.Application;

/// <summary>
/// 从 trace 的 ASN 串判断实际走的线路。国内三家的骨干和国际出口各有一个 ASN：电信 163（4134）和 CN2（4809）、联通 169（4837）和 9929、
/// 移动 CMNET（9808）、移动国际 CMI（58453）和 CMIN2（58807）等；这些 ASN 在路径里出现与否，就是「走的是不是高品质线路」的判断依据。
/// 表是内置的，认不出的 ASN 只显示组织名。
/// </summary>
public static class RouteAnalyzer
{
    /// <summary>线路标记，按「越靠前越能代表这条路径的品质」排序。</summary>
    private static readonly string[] s_priority = ["CN2", "9929", "CMIN2", "CMI", "CTG", "CUG", "163", "169", "CMNET"];

    private static readonly Dictionary<int, (string Carrier, string Line)> s_lines = new()
    {
        [4809] = (IspClassifier.Telecom, "CN2"),
        [4134] = (IspClassifier.Telecom, "163"),
        [23764] = (IspClassifier.Telecom, "CTG"),
        [4837] = (IspClassifier.Unicom, "169"),
        [4808] = (IspClassifier.Unicom, "169"),
        [9929] = (IspClassifier.Unicom, "9929"),
        [10099] = (IspClassifier.Unicom, "CUG"),
        [58807] = (IspClassifier.Mobile, "CMIN2"),
        [58453] = (IspClassifier.Mobile, "CMI"),
        [9808] = (IspClassifier.Mobile, "CMNET"),
    };

    /// <summary>线路标记的中文说明。</summary>
    public static readonly IReadOnlyDictionary<string, string> LineNames = new Dictionary<string, string>
    {
        ["CN2"] = "电信 CN2",
        ["163"] = "电信 163",
        ["CTG"] = "电信国际 CTG",
        ["169"] = "联通 169",
        ["9929"] = "联通 9929（A 网）",
        ["CUG"] = "联通国际 CUG",
        ["CMI"] = "移动国际 CMI",
        ["CMIN2"] = "移动 CMIN2",
        ["CMNET"] = "移动 CMNET",
    };

    /// <summary>私网、回环、链路本地、运营商 NAT（100.64/10）、唯一本地（IPv6 ULA）：trace 里它们没有归属可查。</summary>
    public static bool IsPrivate(IPAddress address)
    {
        if (address.IsIPv4MappedToIPv6)
        {
            address = address.MapToIPv4();
        }

        if (IPAddress.IsLoopback(address))
        {
            return true;
        }

        byte[] b = address.GetAddressBytes();
        if (address.AddressFamily == AddressFamily.InterNetwork)
        {
            return b[0] == 10 || (b[0] == 172 && b[1] is >= 16 and <= 31) || (b[0] == 192 && b[1] == 168) || (b[0] == 169 && b[1] == 254) || (b[0] == 100 && b[1] is >= 64 and <= 127) || b[0] == 0;
        }

        return address.IsIPv6LinkLocal || address.IsIPv6SiteLocal || (b[0] & 0xFE) == 0xFC;
    }

    /// <summary>一跳的运营商和线路标记（认不出是 null）。</summary>
    public static (string? Carrier, string? Line) Classify(int? asn, string? organization)
    {
        if (asn is { } a && s_lines.TryGetValue(a, out (string Carrier, string Line) known))
        {
            return (known.Carrier, known.Line);
        }

        (string key, _) = IspClassifier.Classify(asn, organization);
        return (key == IspClassifier.Other ? null : key, null);
    }

    /// <summary>
    /// 总结：<c>AS4134 电信 163 → AS4809 电信 CN2 → AS13335 Cloudflare</c>。私网和没有应答的跳不算；相邻的同一个 ASN 合并。
    /// 线路标记取优先级最高的那个（经过 CN2 就是 CN2，哪怕前面还走了 163）。
    /// </summary>
    public static (string Label, string? Line, IReadOnlyList<int> AsPath) Summarize(IReadOnlyList<TraceHop> hops)
    {
        var path = new List<int>();
        var parts = new List<string>();
        var lines = new HashSet<string>();
        foreach (TraceHop hop in hops)
        {
            if (hop.Asn is not { } asn || hop.Private)
            {
                continue;
            }

            if (hop.Line is { } line)
            {
                lines.Add(line);
            }

            if (path.Count > 0 && path[^1] == asn)
            {
                continue;
            }

            path.Add(asn);
            string name = hop.Line is { } l && LineNames.TryGetValue(l, out string? zh) ? zh : OrganizationName(hop.Organization);
            parts.Add(name.Length == 0 ? $"AS{asn}" : $"AS{asn} {name}");
        }

        string? best = s_priority.FirstOrDefault(lines.Contains);
        return (parts.Count == 0 ? "" : string.Join(" → ", parts), best, path);
    }

    /// <summary>组织名只留前两三个词（「Cloudflare, Inc.」→「Cloudflare」），太长的标签没法看。</summary>
    private static string OrganizationName(string? organization)
    {
        if (string.IsNullOrWhiteSpace(organization))
        {
            return "";
        }

        string name = organization.Split(',')[0].Trim();
        string[] words = name.Split(' ', StringSplitOptions.RemoveEmptyEntries);
        return string.Join(' ', words.Take(3));
    }
}
