using System.Net;
using Fleet.Core;
using MoShiro.Agent;
using MoShiro.Protocol;

namespace MoShiro.Agent.Tests;

public sealed class AgentTracerTests
{
    private static AgentTracer Tracer(Func<IPAddress, bool> allowed) => new(allowed, TimeProvider.System, NullNodeLog.Instance);

    /// <summary>目标被本机限制拒绝（或解析不出允许的地址）时不探测，返回原因，而不是替请求方探内网。</summary>
    [Theory]
    [InlineData("127.0.0.1")]
    [InlineData("10.0.0.1")]
    [InlineData("not a host")]
    public async Task Run_RefusesTargetsTheAgentMayNotProbe(string target)
    {
        Result<TraceRunResult> result = await Tracer(_ => false).RunAsync(new TraceRunParams { Target = target }, default);

        TraceRunResult trace = result.Value;
        Assert.NotNull(trace.Error);
        Assert.Empty(trace.Hops);
        Assert.False(trace.Reached);
    }

    [Fact]
    public async Task Run_TracesAnAllowedTarget_AndLimitsTheRequestedSizes()
    {
        if (!OperatingSystem.IsLinux())
        {
            return;
        }

        Result<TraceRunResult> result = await Tracer(_ => true).RunAsync(new TraceRunParams { Target = "127.0.0.1", MaxHops = 500, Probes = 99, TimeoutMs = 1 }, default);

        TraceRunResult trace = result.Value;
        Assert.Null(trace.Error);
        Assert.Equal("127.0.0.1", trace.Resolved);
        Assert.True(trace.Reached);
        Assert.Equal("127.0.0.1", Assert.Single(trace.Hops).Ip);
        Assert.InRange(trace.Hops[0].RttMs.Count + trace.Hops[0].Lost, 1, 5); // 探测包数被限制在 5 以内
    }
}
