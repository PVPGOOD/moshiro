using System.Text.Json.Serialization;
using Fleet.Core;

namespace MoShiro.Backend.Application;

/// <summary>一跳：节点测到的地址和时延，加上 Backend 查到的归属（ASN、组织、国家）和判断出的运营商、线路（163、CN2、9929、CMI……）。</summary>
public sealed record TraceHop(
    [property: JsonPropertyName("ttl")] int Ttl,
    [property: JsonPropertyName("ip")] string? Ip,
    [property: JsonPropertyName("alts")] IReadOnlyList<string> Alternatives,
    [property: JsonPropertyName("rtt_ms")] IReadOnlyList<double> RttMs,
    [property: JsonPropertyName("lost")] int Lost,
    [property: JsonPropertyName("asn")] int? Asn,
    [property: JsonPropertyName("org")] string? Organization,
    [property: JsonPropertyName("country")] string? Country,
    [property: JsonPropertyName("private")] bool Private,
    [property: JsonPropertyName("carrier")] string? Carrier,
    [property: JsonPropertyName("line")] string? Line);

/// <summary>
/// 一次 trace 的结果：逐跳，以及总结出来的「实际走的是什么线路」——<see cref="Label"/> 是经过的 ASN 串（相邻重复合并），
/// <see cref="Line"/> 是其中最有代表性的线路标记（CN2、9929、CMI……），<see cref="FinalRttMs"/> 是最后一个有应答的跳的时延。
/// </summary>
public sealed record RouteTrace(
    [property: JsonPropertyName("target")] string Target,
    [property: JsonPropertyName("resolved")] string? Resolved,
    [property: JsonPropertyName("reached")] bool Reached,
    [property: JsonPropertyName("label")] string Label,
    [property: JsonPropertyName("line")] string? Line,
    [property: JsonPropertyName("as_path")] IReadOnlyList<int> AsPath,
    [property: JsonPropertyName("final_rtt_ms")] double? FinalRttMs,
    [property: JsonPropertyName("elapsed_ms")] long ElapsedMs,
    [property: JsonPropertyName("hops")] IReadOnlyList<TraceHop> Hops);

public static class TraceSources
{
    public const string Manual = "manual";
    public const string Peak = "peak";
    public const string Baseline = "baseline";
    public const string Quality = "quality";
}

public static class TraceDirections
{
    /// <summary>拨号方到监听方（线路上测量流量走的方向）。</summary>
    public const string Forward = "fwd";

    /// <summary>监听方回到拨号方。</summary>
    public const string Reverse = "rev";
}

/// <summary>存下来的一次线路 trace：一条线路（监听方、拨号方、IP 版本）的一个方向。列表只带摘要，<see cref="HopsJson"/> 在列表里是空。</summary>
public sealed record TraceRow(
    long Id,
    long AtMs,
    NodeId Listener,
    NodeId Dialer,
    string IpVersion,
    string Direction,
    string Source,
    string Target,
    bool Reached,
    string Label,
    string? Line,
    double? FinalRttMs,
    string? Error,
    string HopsJson);
