using System.Net;

namespace MoShiro.Measurement.Tests;

public sealed class TraceRouteTests
{
    /// <summary>回环地址：第一跳就是目标，由内核回「端口不可达」。不需要网络，能验证错误队列的读取和到达判断。</summary>
    [Theory]
    [InlineData("127.0.0.1")]
    [InlineData("::1")]
    public async Task Trace_ToALoopbackAddress_ReachesTheTargetAtTheFirstHop(string address)
    {
        if (!TraceRoute.Supported || (address == "::1" && !Socket_SupportsIpv6()))
        {
            return;
        }

        IPAddress target = IPAddress.Parse(address);
        TraceOutcome outcome = await TraceRoute.RunAsync(target, new TraceSettings { Probes = 2, TimeoutMs = 1000, MaxHops = 5 }, TimeProvider.System, default);

        Assert.Null(outcome.Error);
        Assert.True(outcome.Reached);
        TraceHopResult hop = Assert.Single(outcome.Hops);
        Assert.Equal(1, hop.Ttl);
        Assert.Equal(address, hop.Ip);
        Assert.NotEmpty(hop.RttMs);
        Assert.Equal(0, hop.Lost);
    }

    private static bool Socket_SupportsIpv6() => System.Net.Sockets.Socket.OSSupportsIPv6;
}
