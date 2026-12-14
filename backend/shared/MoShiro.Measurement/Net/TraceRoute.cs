using System.Net;
using System.Net.Sockets;
using System.Runtime.InteropServices;

namespace MoShiro.Measurement;

/// <summary>一跳：TTL、应答的地址（沉默为 null）、收到的各次往返时延（毫秒）、丢了几个探测包，以及别的探测包看到的其他地址（负载均衡）。</summary>
public sealed record TraceHopResult(int Ttl, string? Ip, IReadOnlyList<double> RttMs, int Lost, IReadOnlyList<string> Alternatives);

public sealed record TraceOutcome(IPAddress Target, bool Reached, IReadOnlyList<TraceHopResult> Hops, string? Error);

/// <summary>探测包的种类：UDP（TTL 受限的数据报，目标回「端口不可达」）或 ICMP 回显（目标回应答，要求 <c>ping_group_range</c> 放行）；Auto 先 ICMP，到不了目标再试 UDP，取更好的一个。</summary>
public enum TraceMethod
{
    Auto,
    Udp,
    Icmp,
}

public sealed record TraceSettings
{
    public TraceMethod Method { get; init; } = TraceMethod.Auto;

    public int MaxHops { get; init; } = 30;

    /// <summary>每一跳并发发几个探测包。</summary>
    public int Probes { get; init; } = 3;

    /// <summary>每个探测包等多久（毫秒）。</summary>
    public int TimeoutMs { get; init; } = 1500;

    /// <summary>连续这么多跳都没有应答就放弃（目标之后一般就不回了）。</summary>
    public int GapLimit { get; init; } = 5;

    /// <summary>整个 trace 的上限（毫秒）。</summary>
    public int TotalMs { get; init; } = 25_000;
}

/// <summary>
/// traceroute：每个探测包是一个 TTL 受限的 UDP 数据报（目的端口固定，同一条 trace 的所有包走同一个哈希，
/// 负载均衡不会把它们拆到不同路径上），路由器回的 ICMP「超时」和目标回的「端口不可达」靠 Linux 的 <c>IP_RECVERR</c> 错误队列读出来。
/// 这条路不需要 <c>CAP_NET_RAW</c>，也不需要 <c>ping_group_range</c>（Agent 的容器是 <c>cap_drop: ALL</c>），套接字本身用 .NET 的，
/// 只有读错误队列这一步（<c>recvmsg</c> + <c>MSG_ERRQUEUE</c>）要调 libc。只支持 Linux，其他平台 <see cref="Supported"/> 为 false。
/// </summary>
public static partial class TraceRoute
{
    private const int SolIp = 0;
    private const int IpRecvErr = 11;
    private const int SolIpv6 = 41;
    private const int Ipv6RecvErr = 25;
    private const int MsgErrQueue = 0x2000;
    private const int MsgDontWait = 0x40;
    private const int OriginIcmp = 2;
    private const int OriginIcmp6 = 3;

    public static bool Supported => OperatingSystem.IsLinux();

    public static async Task<TraceOutcome> RunAsync(IPAddress target, TraceSettings settings, TimeProvider time, CancellationToken ct)
    {
        if (!Supported)
        {
            return new TraceOutcome(target, false, [], "trace is only supported on Linux agents");
        }

        if (settings.Method != TraceMethod.Auto)
        {
            return await RunOnceAsync(target, settings, settings.Method, time, ct);
        }

        // 先 ICMP（目标一般会回应答，到得了）；套接字建不了（ping_group_range 没放行）或到不了目标，再用 UDP 试一遍，取到达了的、或者有应答的跳更多的
        TraceOutcome icmp = await RunOnceAsync(target, settings, TraceMethod.Icmp, time, ct);
        if (icmp.Reached)
        {
            return icmp;
        }

        TraceOutcome udp = await RunOnceAsync(target, settings, TraceMethod.Udp, time, ct);
        int answered(TraceOutcome o) => o.Hops.Count(h => h.Ip is not null);
        return udp.Reached || answered(udp) > answered(icmp) ? udp : icmp;
    }

    private static async Task<TraceOutcome> RunOnceAsync(IPAddress target, TraceSettings settings, TraceMethod method, TimeProvider time, CancellationToken ct)
    {
        using var limit = new CancellationTokenSource(TimeSpan.FromMilliseconds(settings.TotalMs), time);
        using var total = CancellationTokenSource.CreateLinkedTokenSource(ct, limit.Token);
        var hops = new List<TraceHopResult>();
        int port = 33434 + Random.Shared.Next(0, 20000);
        int silent = 0;
        bool reached = false;
        try
        {
            for (int ttl = 1; ttl <= settings.MaxHops && !reached; ttl++)
            {
                Task<Probe>[] probes = [.. Enumerable.Range(0, settings.Probes).Select(_ => ProbeAsync(target, ttl, port, method, settings.TimeoutMs, time, total.Token))];
                Probe[] results = await Task.WhenAll(probes);
                reached = results.Any(p => p.Reached);
                string?[] seen = [.. results.Where(p => p.Ip is not null).Select(p => p.Ip)];
                string? best = seen.GroupBy(ip => ip).OrderByDescending(g => g.Count()).Select(g => g.Key).FirstOrDefault();
                hops.Add(new TraceHopResult(
                    ttl, best, [.. results.Where(p => p.RttMs is not null).Select(p => Math.Round(p.RttMs!.Value, 2))], results.Count(p => p.Ip is null),
                    [.. seen.Distinct().Where(ip => ip != best)!]));
                silent = best is null ? silent + 1 : 0;
                if (silent >= settings.GapLimit)
                {
                    break;
                }
            }
        }
        catch (OperationCanceledException) when (!ct.IsCancellationRequested)
        {
            return new TraceOutcome(target, reached, hops, "trace timed out");
        }

        return new TraceOutcome(target, reached, hops, null);
    }

    private readonly record struct Probe(string? Ip, double? RttMs, bool Reached);

    private static async Task<Probe> ProbeAsync(IPAddress target, int ttl, int port, TraceMethod method, int timeoutMs, TimeProvider time, CancellationToken ct)
    {
        bool v6 = target.AddressFamily == AddressFamily.InterNetworkV6;
        bool icmp = method == TraceMethod.Icmp;
        Socket socket;
        try
        {
            socket = new Socket(target.AddressFamily, SocketType.Dgram, icmp ? (v6 ? ProtocolType.IcmpV6 : ProtocolType.Icmp) : ProtocolType.Udp);
        }
        catch (SocketException)
        {
            return new Probe(null, null, false); // ICMP 套接字建不了：ping_group_range 没放行
        }

        using (socket)
        {
            return await ProbeOnSocketAsync(socket, target, ttl, port, icmp, timeoutMs, time, ct);
        }
    }

    private static async Task<Probe> ProbeOnSocketAsync(Socket socket, IPAddress target, int ttl, int port, bool icmp, int timeoutMs, TimeProvider time, CancellationToken ct)
    {
        bool v6 = target.AddressFamily == AddressFamily.InterNetworkV6;
        try
        {
            socket.SetRawSocketOption(v6 ? SolIpv6 : SolIp, v6 ? Ipv6RecvErr : IpRecvErr, BitConverter.GetBytes(1));
            socket.Ttl = (short)ttl;
            socket.Connect(new IPEndPoint(target, icmp ? 0 : port));
            // ICMP 回显请求：类型 8（IPv6 是 128），内核补标识符和校验和；序号放 TTL 好认
            byte[] payload = icmp ? [v6 ? (byte)128 : (byte)8, 0, 0, 0, 0, 0, 0, (byte)ttl, .. new byte[24]] : new byte[32];
            long start = time.GetTimestamp();
            await socket.SendAsync(payload, SocketFlags.None, ct);
            using var wait = new CancellationTokenSource(TimeSpan.FromMilliseconds(timeoutMs), time);
            using var deadline = CancellationTokenSource.CreateLinkedTokenSource(ct, wait.Token);
            try
            {
                // 出了 ICMP 错误之后这次接收会以套接字错误结束（超时是 EHOSTUNREACH，端口不可达是 ECONNREFUSED）；目标真的回了 UDP 也算到达
                byte[] buffer = new byte[128];
                int received = await socket.ReceiveAsync(buffer, SocketFlags.None, deadline.Token);
                // ICMP：只有回显应答（类型 0 / 129）才算到达；UDP：目标回了数据报也算
                bool answer = !icmp || (received > 0 && buffer[0] == (v6 ? (byte)129 : (byte)0));
                return answer ? new Probe(target.ToString(), time.GetElapsedTime(start).TotalMilliseconds, true) : new Probe(null, null, false);
            }
            catch (SocketException ex) when (ex.SocketErrorCode is SocketError.HostUnreachable or SocketError.ConnectionRefused or SocketError.NetworkUnreachable or SocketError.TimedOut or SocketError.HostDown or SocketError.NoBufferSpaceAvailable or SocketError.MessageSize or SocketError.AccessDenied)
            {
                double rtt = time.GetElapsedTime(start).TotalMilliseconds;
                (IPAddress? from, bool reachedTarget) = ReadErrorQueue(socket, v6);
                return from is null ? new Probe(null, null, false) : new Probe(from.ToString(), rtt, reachedTarget);
            }
        }
        catch (OperationCanceledException) when (!ct.IsCancellationRequested)
        {
            return new Probe(null, null, false);
        }
        catch (SocketException)
        {
            return new Probe(null, null, false);
        }
    }

    /// <summary>读出错误队列里的 ICMP 错误：返回应答的路由器（或目标）地址，以及它是不是「到达目标」（目的端口不可达，由目标自己发出）。</summary>
    private static unsafe (IPAddress? From, bool Reached) ReadErrorQueue(Socket socket, bool v6)
    {
        byte* name = stackalloc byte[128];
        byte* data = stackalloc byte[256];
        byte* control = stackalloc byte[512];
        var iov = new IoVec { Base = data, Len = 256 };
        var msg = new MsgHdr { Name = name, NameLen = 128, Iov = &iov, IovLen = 1, Control = control, ControlLen = 512 };
        nint fd = socket.SafeHandle.DangerousGetHandle();
        nint read = RecvMsg(fd, ref msg, MsgErrQueue | MsgDontWait);
        if (read < 0)
        {
            return (null, false);
        }

        int headerSize = (int)AlignUp((nuint)(sizeof(nuint) + 8), (nuint)sizeof(nuint)); // cmsghdr：长度 + level + type，数据对齐到 size_t
        byte* cursor = (byte*)msg.Control;
        byte* end = cursor + (nuint)msg.ControlLen;
        while (cursor + headerSize <= end)
        {
            nuint length = *(nuint*)cursor;
            int level = *(int*)(cursor + sizeof(nuint));
            int type = *(int*)(cursor + sizeof(nuint) + 4);
            if (length < (nuint)headerSize)
            {
                break;
            }

            bool match = v6 ? level == SolIpv6 && type == Ipv6RecvErr : level == SolIp && type == IpRecvErr;
            if (match && length >= (nuint)(headerSize + 16))
            {
                byte* err = cursor + headerSize;
                byte origin = err[4];
                byte icmpType = err[5];
                byte icmpCode = err[6];
                byte* offender = err + 16;
                IPAddress? from = ReadAddress(offender, (nuint)(length - (nuint)headerSize - 16));
                bool icmp = origin == (v6 ? OriginIcmp6 : OriginIcmp);
                // IPv4：类型 3 是目的不可达（代码 3 端口不可达 = 目标回的）；IPv6：类型 1 是目的不可达（代码 4 端口不可达）
                bool reachedTarget = icmp && (v6 ? icmpType == 1 && icmpCode == 4 : icmpType == 3 && icmpCode == 3);
                return (from, reachedTarget);
            }

            cursor += AlignUp(length, (nuint)sizeof(nuint));
        }

        return (null, false);
    }

    private static unsafe IPAddress? ReadAddress(byte* sockaddr, nuint available)
    {
        ushort family = *(ushort*)sockaddr;
        if (family == 2 && available >= 8)
        {
            return new IPAddress(new ReadOnlySpan<byte>(sockaddr + 4, 4));
        }

        if (family == 10 && available >= 24)
        {
            return new IPAddress(new ReadOnlySpan<byte>(sockaddr + 8, 16));
        }

        return null;
    }

    private static nuint AlignUp(nuint value, nuint alignment) => (value + alignment - 1) & ~(alignment - 1);

    [StructLayout(LayoutKind.Sequential)]
    private unsafe struct IoVec
    {
        public void* Base;
        public nuint Len;
    }

    [StructLayout(LayoutKind.Sequential)]
    private unsafe struct MsgHdr
    {
        public void* Name;
        public uint NameLen;
        public IoVec* Iov;
        public nuint IovLen;
        public void* Control;
        public nuint ControlLen;
        public int Flags;
    }

    [LibraryImport("libc", EntryPoint = "recvmsg", SetLastError = true)]
    private static partial nint RecvMsg(nint fd, ref MsgHdr message, int flags);
}
