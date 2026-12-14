using System.Net;
using System.Text.Json.Nodes;
using Fleet.Core;
using Microsoft.Extensions.DependencyInjection;
using MoShiro.Backend.Application;
using MoShiro.Protocol;
using MoShiro.TestSupport;

namespace MoShiro.Backend.Tests;

public sealed class TraceTests : IClassFixture<BackendFixture>
{
    private readonly BackendFixture _backend;

    public TraceTests(BackendFixture backend)
    {
        _backend = backend;
    }

    private static TraceHop Hop(int ttl, int? asn, string? org = null, bool isPrivate = false, string? carrier = null, string? line = null) =>
        new(ttl, asn is null && !isPrivate ? null : $"1.0.0.{ttl}", [], [1.0 * ttl], 0, asn, org, null, isPrivate, carrier, line);

    /// <summary>线路总结：相邻同一个 ASN 合并，私网和沉默的跳不算，经过 CN2 就是 CN2（哪怕前面走了 163），认不出的 ASN 显示组织名。</summary>
    [Fact]
    public void Summarize_NamesTheRouteByItsAsPath_AndPicksTheMostSpecificLine()
    {
        TraceHop[] hops =
        [
            Hop(1, null, isPrivate: true),
            Hop(2, 4134, "CHINANET", carrier: "telecom", line: "163"),
            Hop(3, 4134, "CHINANET", carrier: "telecom", line: "163"),
            Hop(4, null),
            Hop(5, 4809, "CHINATELECOM", carrier: "telecom", line: "CN2"),
            Hop(6, 13335, "Cloudflare, Inc."),
        ];

        (string label, string? line, IReadOnlyList<int> path) = RouteAnalyzer.Summarize(hops);

        Assert.Equal([4134, 4809, 13335], path);
        Assert.Equal("CN2", line);
        Assert.Equal("AS4134 电信 163 → AS4809 电信 CN2 → AS13335 Cloudflare", label);
        Assert.Equal(("", null), (RouteAnalyzer.Summarize([Hop(1, null, isPrivate: true)]).Label, RouteAnalyzer.Summarize([Hop(1, null, isPrivate: true)]).Line));
    }

    [Theory]
    [InlineData(4809, "telecom", "CN2")]
    [InlineData(9929, "unicom", "9929")]
    [InlineData(58453, "mobile", "CMI")]
    [InlineData(56041, "mobile", null)]   // 移动的省网：认得运营商，没有线路标记
    [InlineData(13335, null, null)]
    public void Classify_KnowsTheChineseCarrierBackbones(int asn, string? carrier, string? line) =>
        Assert.Equal((carrier, line), RouteAnalyzer.Classify(asn, null));

    [Theory]
    [InlineData("10.1.2.3", true)]
    [InlineData("100.64.0.1", true)]
    [InlineData("192.168.1.1", true)]
    [InlineData("172.20.0.1", true)]
    [InlineData("169.254.0.1", true)]
    [InlineData("fd00::1", true)]
    [InlineData("fe80::1", true)]
    [InlineData("8.8.8.8", false)]
    [InlineData("172.32.0.1", false)]
    [InlineData("2001:4860::1", false)]
    public void IsPrivate_RecognisesTheAddressesNoOneCanLookUp(string address, bool expected) =>
        Assert.Equal(expected, RouteAnalyzer.IsPrivate(IPAddress.Parse(address)));

    /// <summary>高峰时段按本地时间（UTC 偏移）算，多个窗口用分号分开，跨零点的也认。</summary>
    [Theory]
    [InlineData("2026-10-22T11:30:00Z", 8, "08:00-10:00;19:00-23:00", true)]   // 北京 19:30
    [InlineData("2026-10-22T01:30:00Z", 8, "08:00-10:00;19:00-23:00", true)]   // 北京 09:30
    [InlineData("2026-10-22T05:00:00Z", 8, "08:00-10:00;19:00-23:00", false)]  // 北京 13:00
    [InlineData("2026-10-22T15:00:00Z", 8, "08:00-10:00;19:00-23:00", false)]  // 北京 23:00：窗口右端是开区间
    [InlineData("2026-10-22T17:30:00Z", 8, "22:00-02:00", true)]               // 北京 01:30：跨零点
    [InlineData("2026-10-22T12:00:00Z", 8, "nonsense", false)]
    public void InPeak_UsesTheLocalClockAndHandlesWindowsAcrossMidnight(string utcNow, int offset, string windows, bool expected) =>
        Assert.Equal(expected, TraceScheduler.InPeak(windows, DateTimeOffset.Parse(utcNow), offset));

    [Theory]
    [InlineData("8.8.8.8", "8.8.8.8")]
    [InlineData("Example.com", "example.com")]
    [InlineData("2001:4860:4860::8888", "2001:4860:4860::8888")]
    [InlineData("10.0.0.1", null)]
    [InlineData("127.0.0.1", null)]
    [InlineData("224.0.0.1", null)]
    [InlineData("0.0.0.0", null)]
    [InlineData("::1", null)]
    [InlineData("https://example.com/", null)]
    [InlineData("example.com:443", null)]
    [InlineData("not a host", null)]
    public void NormalizeTarget_AcceptsPublicAddressesAndHostNamesOnly(string target, string? expected) =>
        Assert.Equal(expected, TraceJobs.NormalizeTarget(target));

    private static string UniqueLineId(AgentSimulator listener, AgentSimulator dialer) => listener.NodeId.Value + "~" + dialer.NodeId.Value;

    /// <summary>
    /// 端到端：线路 trace 让拨号方从它自己出发 trace 到监听方的对外地址，结果存下来，接口按线路列出、再按 id 取到逐跳详情；
    /// 手动 trace 先提交、再轮询，匿名访客每分钟只能提交一次。
    /// </summary>
    [Fact]
    public async Task LineTraces_AreStoredAndServed_AndManualTracesArePolledAndRateLimited()
    {
        await _backend.SiteMustBePublicAsync(); // 访客（匿名）能用手动 trace，前提是站点公开
        await using AgentSimulator first = await _backend.ConnectAgentAsync();
        await using AgentSimulator second = await _backend.ConnectAgentAsync();
        (AgentSimulator dialer, AgentSimulator listener) = string.CompareOrdinal(first.NodeId.Value, second.NodeId.Value) < 0 ? (first, second) : (second, first); // 小 id 拨大 id
        string lineId = UniqueLineId(listener, dialer);
        TraceService traces = _backend.Services.GetRequiredService<TraceService>();
        LineView line = (await _backend.Services.GetRequiredService<LineService>().ResolveAsync(lineId, default)).Value;

        int stored = await traces.TraceLineAsync(line, TraceSources.Peak, default);

        Assert.True(stored >= 1); // 正向一定有；回程要监听方上报了这个拨号方的来源地址
        TraceRunParams asked = Assert.Single(dialer.Traces);
        Assert.False(string.IsNullOrEmpty(asked.Target));
        JsonNode listed = await _backend.GetJsonAsync(_backend.Admin, $"/api/public/lines/{lineId}/traces?range=1h");
        JsonNode item = Assert.Single(listed["items"]!.AsArray(), i => i!["direction"]!.GetValue<string>() == "fwd")!;
        Assert.Equal("peak", item["source"]!.GetValue<string>());
        Assert.True(item["reached"]!.GetValue<bool>());
        Assert.False(item.AsObject().ContainsKey("target"));
        Assert.False(item.AsObject().ContainsKey("label"));
        JsonNode detail = await _backend.GetJsonAsync(_backend.Admin, $"/api/public/traces/{item["id"]!.GetValue<long>()}");
        Assert.Equal(2, detail["hops"]!.AsArray().Count);
        JsonObject hop = detail["hops"]![0]!.AsObject();
        Assert.False(hop.ContainsKey("ip"));
        Assert.False(hop.ContainsKey("alts"));
        Assert.False(hop.ContainsKey("asn"));

        // 手动 trace：先 202 拿任务，再轮询到 done；匿名访客第二次提交被限流
        using HttpResponseMessage submitted = await _backend.Anonymous.PostAsync("/api/public/trace", BackendFixture.Json(new JsonObject { ["agent_id"] = listener.NodeId.Value, ["target"] = "8.8.8.8" }));
        Assert.Equal(HttpStatusCode.Accepted, submitted.StatusCode);
        string job = JsonNode.Parse(await submitted.Content.ReadAsStringAsync())!["id"]!.GetValue<string>();
        JsonNode? result = null;
        await BackendFixture.EventuallyAsync(async () =>
        {
            using HttpResponseMessage poll = await _backend.Anonymous.GetAsync($"/api/public/trace/{job}");
            result = JsonNode.Parse(await poll.Content.ReadAsStringAsync());
            return result!["state"]!.GetValue<string>() == "done";
        });
        Assert.True(result!["route"]!["reached"]!.GetValue<bool>());
        Assert.False(result["route"]!.AsObject().ContainsKey("as_path"));
        Assert.DoesNotContain("8.8.8.8", result.ToJsonString(), StringComparison.Ordinal);
        Assert.Contains(listener.Traces, t => t.Target == "8.8.8.8");

        using HttpResponseMessage limited = await _backend.Anonymous.PostAsync("/api/public/trace", BackendFixture.Json(new JsonObject { ["agent_id"] = listener.NodeId.Value, ["target"] = "8.8.4.4" }));
        Assert.Equal(HttpStatusCode.TooManyRequests, limited.StatusCode);
        Assert.True(limited.Headers.Contains("Retry-After"));

        // 内网目标、不存在的 Agent 被拒绝
        using HttpResponseMessage priv = await _backend.Admin.PostAsync("/api/public/trace", BackendFixture.Json(new JsonObject { ["agent_id"] = listener.NodeId.Value, ["target"] = "10.0.0.1" }));
        Assert.Equal(HttpStatusCode.BadRequest, priv.StatusCode);
        using HttpResponseMessage nobody = await _backend.Admin.PostAsync("/api/public/trace", BackendFixture.Json(new JsonObject { ["agent_id"] = "agt_missing", ["target"] = "8.8.8.8" }));
        Assert.Equal(HttpStatusCode.NotFound, nobody.StatusCode);
    }

    /// <summary>质量变差（进入活跃或 RTT 高于基线）才触发，同一条线路在冷却时间内只触发一次。</summary>
    [Fact]
    public void Degradation_TriggersOncePerLinePerCooldown_AndOnlyForWorseStates()
    {
        TraceService traces = _backend.Services.GetRequiredService<TraceService>();
        string line = "agt_a~agt_b" + Guid.NewGuid().ToString("N");

        Assert.True(TraceTriggers.IsDegradation(new RateChange { To = "active", Reason = "sustained loss" }));
        Assert.True(TraceTriggers.IsDegradation(new RateChange { To = "watch", Reason = "rtt above baseline" }));
        Assert.False(TraceTriggers.IsDegradation(new RateChange { To = "quiet", Reason = "quiet" }));

        Assert.True(traces.ShouldTraceOnDegradation(line));
        Assert.False(traces.ShouldTraceOnDegradation(line));
        Assert.True(traces.ShouldTraceOnDegradation(line + "-other"));
    }
}
