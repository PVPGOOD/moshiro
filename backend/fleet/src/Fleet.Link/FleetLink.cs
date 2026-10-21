using System.Net;
using System.Net.Http;
using System.Net.Sockets;
using System.Net.WebSockets;
using System.Text.Json;
using System.Text.Json.Serialization.Metadata;
using Fleet.Core;
using Fleet.Identity;
using Fleet.Rpc;

namespace Fleet.Link;

public sealed record LinkContext(FleetLink Link);

/// <summary>期望状态的处理者：应用完整快照，返回已应用的版本和被拒绝的条目（带结构化原因）。</summary>
public interface IStateHandler
{
    string Type { get; }

    ValueTask<StateSyncResult> ApplyAsync(long version, JsonElement document, CancellationToken ct);
}

public sealed class StateHandler<TDoc> : IStateHandler
{
    private readonly JsonTypeInfo<TDoc> _info;
    private readonly Func<long, TDoc, CancellationToken, ValueTask<StateSyncResult>> _apply;

    public StateHandler(string type, JsonTypeInfo<TDoc> info, Func<long, TDoc, CancellationToken, ValueTask<StateSyncResult>> apply)
    {
        Type = type;
        _info = info;
        _apply = apply;
    }

    public string Type { get; }

    public async ValueTask<StateSyncResult> ApplyAsync(long version, JsonElement document, CancellationToken ct)
    {
        TDoc? doc = document.Deserialize(_info);
        return doc is null ? new StateSyncResult { AppliedVersion = 0 } : await _apply(version, doc, ct);
    }
}

public sealed class FleetLinkOptions
{
    /// <summary>面板的地址（http 或 https），连接路径固定为 <c>/api/agent/v1/rpc</c>。</summary>
    public required Uri Server { get; init; }

    public required NodeIdentity Identity { get; init; }

    public required NodeId NodeId { get; init; }

    public string NodeVersion { get; init; } = "0.0.0";

    /// <summary>服务端至少要是哪个版本（每次握手重新取）；空表示不要求。不够就关掉这条连接，等 <see cref="VersionRetry"/> 再握手，服务端可能正在更新。</summary>
    public Func<string?>? MinServerVersion { get; init; }

    /// <summary>框架之外的能力，例如 <c>moshiro.v1</c> 与 <c>moshiro.kinds:quic_ping,tcp_ping</c>。</summary>
    public IReadOnlyList<string> Capabilities { get; init; } = [];

    /// <summary>附加到 <c>fleet.hello</c> 的产品元数据。</summary>
    public Func<JsonElement?>? HelloMeta { get; init; }

    /// <summary>附加到 <c>fleet.heartbeat</c> 的进程内计数（不能包含主机信息）。</summary>
    public Func<JsonElement?>? HeartbeatExtra { get; init; }

    /// <summary>Optional reason for an orderly client shutdown, so the server can distinguish updates from service stops.</summary>
    public Func<string>? ShutdownReason { get; init; }

    /// <summary>连上服务器的整个过程（TCP、TLS、升级）最多等多久；卡住就放弃，由外层退避重试。</summary>
    public TimeSpan ConnectTimeout { get; init; } = TimeSpan.FromSeconds(20);

    public TimeSpan HeartbeatInterval { get; init; } = TimeSpan.FromSeconds(10);

    public int MaxFrameBytes { get; init; } = 16 << 20;

    /// <summary>发件箱在途字节上限（服务端慢时不会把内存撑爆）。</summary>
    public long MaxInflightBytes { get; init; } = 4 << 20;

    public Backoff Backoff { get; init; } = new();

    /// <summary>
    /// 校验服务器身份：<see cref="IServerVerifier.Required"/> 为真（节点固定的操作员集合里登记了服务器密钥）时，
    /// 服务器必须在挑战里证明自己，之后这条链路用应用层加密；否则按旧的方式（没有固定信任根的节点）。
    /// </summary>
    public IServerVerifier? ServerVerifier { get; init; }
}

/// <summary>
/// 节点到服务端的连接：挑战 → 签名认证 → hello → 状态调和 / 可靠发件箱 / 心跳，断线之后指数退避重连。
/// 被服务端撤销（<c>fleet.revoked</c>）或禁用时停止重试。
/// </summary>
public sealed class FleetLink
{
    private const string RpcPath = "/api/agent/v1/rpc";

    private readonly FleetLinkOptions _options;
    private volatile bool _secure;
    private readonly RpcRouter<LinkContext> _router;
    private readonly Dictionary<string, IStateHandler> _handlers;
    private readonly TimeProvider _time;
    private readonly INodeLog _log;
    private volatile RpcSession<LinkContext>? _session;
    private volatile bool _stopped;

    /// <summary>版本不够时重新握手的间隔：固定，不退避（对方更新完马上就能连上）。</summary>
    public static readonly TimeSpan VersionRetry = TimeSpan.FromSeconds(5);

    private static readonly TimeSpan s_tcpTimeout = TimeSpan.FromSeconds(4);
    private TimeSpan? _fixedRetry;
    private int _failedConnects;

    public FleetLink(FleetLinkOptions options, RpcRouter<LinkContext> router, IEnumerable<IStateHandler> handlers, Outbox outbox, TimeProvider time, INodeLog log)
    {
        _options = options;
        _router = router;
        _handlers = handlers.ToDictionary(h => h.Type, StringComparer.Ordinal);
        Outbox = outbox;
        _time = time;
        _log = log;

        _router
            .On(FleetMethods.StateSync, FleetRpcContext.Default.StateSyncParams, FleetRpcContext.Default.StateSyncResult, HandleStateSyncAsync)
            .OnNotify(FleetMethods.OutboxAck, FleetRpcContext.Default.OutboxAckParams, HandleAckAsync)
            .OnNotify(FleetMethods.Revoked, FleetRpcContext.Default.RevokedParams, HandleRevokedAsync);
    }

    public Outbox Outbox { get; }

    public bool IsConnected => _session is not null;

    public RpcSession<LinkContext>? CurrentSession => _session;

    /// <summary>入站方法的路由器（只读，测试用它核对声明表和实际注册的处理函数）。</summary>
    public RpcRouter<LinkContext> Router => _router;

    /// <summary>被服务端撤销或禁用：不会再重连。</summary>
    public bool Revoked => _stopped;

    /// <summary>每次连接并完成 hello 之后调用。</summary>
    public Func<RpcSession<LinkContext>, CancellationToken, ValueTask>? OnConnected { get; set; }

    public Action<string>? OnDisconnected { get; set; }

    public async Task RunAsync(CancellationToken ct)
    {
        while (!ct.IsCancellationRequested && !_stopped)
        {
            string reason;
            try
            {
                reason = await RunOnceAsync(ct);
                _options.Backoff.Reset();
            }
            catch (OperationCanceledException) when (ct.IsCancellationRequested)
            {
                return;
            }
            catch (Exception ex)
            {
                reason = ex.Message;
            }

            OnDisconnected?.Invoke(reason);
            if (ct.IsCancellationRequested)
            {
                return;
            }

            if (_stopped)
            {
                _log.Warn("link stopped", ("err", reason));
                return;
            }

            TimeSpan delay = _fixedRetry ?? _options.Backoff.Next();
            _fixedRetry = null;
            _log.Warn("link down, retrying", ("err", reason), ("retry_ms", (long)delay.TotalMilliseconds));
            await Task.Delay(delay, _time, ct);
        }
    }

    /// <summary>
    /// 连上面板：整个握手（TCP、TLS、升级）限时，卡住就放弃重试；每个地址的 TCP 连接也单独限时。
    /// 失败之后下一次换着先试另一个地址族（IPv6 / IPv4）：有的网络上到某个地址族的 TCP 能连上、之后的 TLS 却被卡住，换一个往往就通。
    /// </summary>
    private async Task ConnectAsync(ClientWebSocket socket, Uri uri, CancellationToken ct)
    {
        int attempt = Volatile.Read(ref _failedConnects);
        using var handler = new SocketsHttpHandler { ConnectCallback = (context, token) => ConnectTcpAsync(context, attempt, token) };
        using var invoker = new HttpMessageInvoker(handler, disposeHandler: false);
        using CancellationTokenSource timeout = CancellationTokenSource.CreateLinkedTokenSource(ct);
        timeout.CancelAfter(_options.ConnectTimeout);
        try
        {
            await socket.ConnectAsync(uri, invoker, timeout.Token);
            Volatile.Write(ref _failedConnects, 0);
        }
        catch (OperationCanceledException) when (!ct.IsCancellationRequested)
        {
            Interlocked.Increment(ref _failedConnects);
            throw new TimeoutException("connecting to the server timed out");
        }
        catch
        {
            Interlocked.Increment(ref _failedConnects);
            throw;
        }
    }

    private static async ValueTask<Stream> ConnectTcpAsync(SocketsHttpConnectionContext context, int attempt, CancellationToken ct)
    {
        IPAddress[] addresses = await Dns.GetHostAddressesAsync(context.DnsEndPoint.Host, ct);
        // 第一次按 DNS 的顺序；之后奇数次先试 IPv6，偶数次先试 IPv4
        IEnumerable<IPAddress> ordered = attempt == 0 ? addresses
            : addresses.OrderBy(a => (a.AddressFamily == AddressFamily.InterNetworkV6) == (attempt % 2 == 1) ? 0 : 1);
        Exception? last = null;
        foreach (IPAddress address in ordered)
        {
            var tcp = new Socket(address.AddressFamily, SocketType.Stream, ProtocolType.Tcp) { NoDelay = true };
            using CancellationTokenSource limit = CancellationTokenSource.CreateLinkedTokenSource(ct);
            limit.CancelAfter(s_tcpTimeout);
            try
            {
                await tcp.ConnectAsync(new IPEndPoint(address, context.DnsEndPoint.Port), limit.Token);
                return new NetworkStream(tcp, ownsSocket: true);
            }
            catch (Exception ex) when (ex is SocketException or OperationCanceledException && !ct.IsCancellationRequested)
            {
                tcp.Dispose();
                last = ex;
            }
        }

        throw last ?? new SocketException((int)SocketError.HostNotFound);
    }

    /// <summary>当前这条链路是不是应用层加密的（服务器证明了身份）。</summary>
    public bool IsSecure => _secure && IsConnected;

    private async Task<string> RunOnceAsync(CancellationToken ct)
    {
        using var socket = new ClientWebSocket();
        socket.Options.KeepAliveInterval = TimeSpan.FromSeconds(15);
        socket.Options.KeepAliveTimeout = TimeSpan.FromSeconds(20); // 对端 20 秒没有回 Pong 就判定连接已死
        var builder = new UriBuilder(_options.Server) { Scheme = _options.Server.Scheme == "https" ? "wss" : "ws", Path = RpcPath };
        await ConnectAsync(socket, builder.Uri, ct);
        await using var transport = new SecureTransport(new WsTransport(socket, _options.MaxFrameBytes));

        string? failure = await AuthenticateAsync(transport, ct);
        if (failure is not null)
        {
            return failure;
        }

        _secure = transport.Secure;

        var session = new RpcSession<LinkContext>(transport, _router, new LinkContext(this), _time);
        // Keep the active WebSocket receive alive until the planned shutdown marker and Close frame have been sent.
        using var sessionCts = new CancellationTokenSource();
        Task run = session.RunAsync(sessionCts.Token);
        try
        {
            var hello = new HelloParams
            {
                NodeVersion = _options.NodeVersion,
                Capabilities = [.. _options.Capabilities],
                NowUtcMs = _time.GetUtcNow().ToUnixTimeMilliseconds(),
                Meta = _options.HelloMeta?.Invoke(),
            };
            Result<HelloResult> helloResult = await session.RequestAsync(FleetMethods.Hello, hello, FleetRpcContext.Default.HelloParams, FleetRpcContext.Default.HelloResult, ct);
            if (!helloResult.IsSuccess)
            {
                if (helloResult.Error.Code == FleetErrors.VersionRequired)
                {
                    _fixedRetry = VersionRetry; // 我们的版本低于服务端要求的：等自己更新，每 5 秒再试一次
                }

                return "hello failed: " + helloResult.Error.Code + (_fixedRetry is null ? "" : ": " + helloResult.Error.Message);
            }

            string? requiredServer = _options.MinServerVersion?.Invoke();
            if (NodeVersions.IsBelow(helloResult.Value.ServerVersion, requiredServer))
            {
                _fixedRetry = VersionRetry; // 服务端版本低于我们要求的（它可能正在更新）：不发任何东西，5 秒后重新握手
                return $"server version {helloResult.Value.ServerVersion} is below the required {requiredServer}";
            }

            Outbox.ResetSent();
            _session = session;
            _log.Info("link up", ("result", "connected"));
            Task pump = PumpAsync(session, sessionCts.Token);
            Task heartbeat = HeartbeatAsync(session, sessionCts.Token);
            if (OnConnected is not null)
            {
                await OnConnected(session, sessionCts.Token);
            }

            Task cancellation = Task.Delay(Timeout.Infinite, ct);
            Task finished = await Task.WhenAny(run, pump, heartbeat, cancellation);
            string finishedReason = DescribeFinishedTask(finished, run, pump, heartbeat, session.TransportFailure);
            _session = null; // 链路已经结束：上报方不能再往这条会话上写，收尾卡住时也一样
            if (ct.IsCancellationRequested)
            {
                try
                {
                    using var closeTimeout = new CancellationTokenSource(TimeSpan.FromSeconds(1), _time);
                    string reason = _options.ShutdownReason?.Invoke() ?? "stopping";
                    await session.NotifyAsync(FleetMethods.Stopping, new StoppingParams { Reason = reason }, FleetRpcContext.Default.StoppingParams, closeTimeout.Token);
                    await session.CloseAsync(reason, closeTimeout.Token);
                }
                catch (Exception ex) when (ex is OperationCanceledException or WebSocketException or IOException or ObjectDisposedException or InvalidOperationException)
                {
                    // The socket may already be gone; shutdown must still complete.
                }
            }

            await sessionCts.CancelAsync();
            await Bounded.WaitAsync(Task.WhenAll(Quiet(run), Quiet(pump), Quiet(heartbeat)), Bounded.Teardown, _time);
            return finishedReason;
        }
        finally
        {
            _session = null;
            await sessionCts.CancelAsync();
            await Bounded.WaitAsync(Quiet(run), Bounded.Teardown, _time);
            await Bounded.WaitAsync(session.DisposeAsync().AsTask(), Bounded.Teardown, _time);
        }
    }

    /// <summary>挑战 → 签名 → 认证结果。失败返回原因；服务端禁用该节点时不再重试。</summary>
    private async Task<string?> AuthenticateAsync(SecureTransport transport, CancellationToken ct)
    {
        using var timeout = new CancellationTokenSource(TimeSpan.FromSeconds(15), _time);
        using CancellationTokenSource linked = CancellationTokenSource.CreateLinkedTokenSource(ct, timeout.Token);
        RpcMessage? challenge = await ReceiveMessageAsync(transport, linked.Token);
        if (challenge?.Method != FleetMethods.Challenge || challenge.Params is null)
        {
            return "no challenge from the server";
        }

        ChallengeParams nonce = challenge.Params.Value.Deserialize(FleetRpcContext.Default.ChallengeParams)!;

        // 固定了操作员集合、而集合里登记了服务器密钥：服务器必须证明自己，否则不继续，也不交出任何东西
        EphemeralKey? ephemeral = null;
        AuthParams authParams;
        try
        {
            if (_options.ServerVerifier is { Required: true } verifier)
            {
                if (!TryDecodeBase64(nonce.ServerEphemeral, out byte[] serverEphemeral) || !TryDecodeBase64(nonce.ServerSignature, out byte[] serverSignature)
                    || !verifier.Verify(nonce.Nonce, serverEphemeral, serverSignature))
                {
                    return "the server could not prove its identity (it is not the server your operator set authorizes)";
                }

                ephemeral = new EphemeralKey();
                string serverEphemeralText = Convert.ToBase64String(serverEphemeral);
                string nodeEphemeralText = Convert.ToBase64String(ephemeral.PublicKeySpki);
                authParams = new AuthParams
                {
                    NodeId = _options.NodeId.Value,
                    Signature = Convert.ToBase64String(_options.Identity.Sign(SignaturePurpose.AuthSecure, _options.NodeId.Value, nonce.Nonce, serverEphemeralText, nodeEphemeralText)),
                    NodeEphemeral = nodeEphemeralText,
                };
                RpcMessage secureRequest = RpcMessage.Request(1, FleetMethods.Auth, authParams, FleetRpcContext.Default.AuthParams);
                await transport.SendAsync(new RpcFrame(FrameKind.Text, JsonSerializer.SerializeToUtf8Bytes(secureRequest, FleetRpcContext.Default.RpcMessage)), linked.Token);
                transport.Enable(LinkCipher.ForNode(ephemeral, serverEphemeral, nonce.Nonce));
            }
            else
            {
                authParams = new AuthParams { NodeId = _options.NodeId.Value, Signature = Convert.ToBase64String(_options.Identity.Sign(SignaturePurpose.Auth, _options.NodeId.Value, nonce.Nonce)) };
                RpcMessage request = RpcMessage.Request(1, FleetMethods.Auth, authParams, FleetRpcContext.Default.AuthParams);
                await transport.SendAsync(new RpcFrame(FrameKind.Text, JsonSerializer.SerializeToUtf8Bytes(request, FleetRpcContext.Default.RpcMessage)), linked.Token);
            }
        }
        finally
        {
            ephemeral?.Dispose();
        }

        while (true)
        {
            RpcMessage? reply = await ReceiveMessageAsync(transport, linked.Token);
            if (reply is null)
            {
                return "connection closed during authentication";
            }

            if (reply.Method == FleetMethods.Revoked)
            {
                _stopped = true;
                return "revoked";
            }

            if (!reply.IsResponse)
            {
                continue;
            }

            if (reply.Error is { } error)
            {
                if (error.Data?.Code is "fleet_node_disabled")
                {
                    _stopped = true;
                }

                return "authentication failed: " + error.Data?.Code;
            }

            return null;
        }
    }

    private static bool TryDecodeBase64(string? text, out byte[] data)
    {
        data = [];
        if (string.IsNullOrEmpty(text))
        {
            return false;
        }

        try
        {
            data = Convert.FromBase64String(text);
            return true;
        }
        catch (FormatException)
        {
            return false;
        }
    }

    private static async Task<RpcMessage?> ReceiveMessageAsync(SecureTransport transport, CancellationToken ct)
    {
        RpcFrame? frame = await transport.ReceiveAsync(ct);
        return frame is { Kind: FrameKind.Text } f ? JsonSerializer.Deserialize(f.Data.Span, FleetRpcContext.Default.RpcMessage) : null;
    }

    private async Task PumpAsync(RpcSession<LinkContext> session, CancellationToken ct)
    {
        while (!ct.IsCancellationRequested)
        {
            byte[] frame = await Outbox.TakeNextAsync(_options.MaxInflightBytes, ct);
            await session.SendBinaryAsync(frame, ct);
        }
    }

    private async Task HeartbeatAsync(RpcSession<LinkContext> session, CancellationToken ct)
    {
        using var timer = new PeriodicTimer(_options.HeartbeatInterval, _time);
        while (await timer.WaitForNextTickAsync(ct))
        {
            await session.NotifyAsync(FleetMethods.Heartbeat, new HeartbeatParams { Extra = _options.HeartbeatExtra?.Invoke() }, FleetRpcContext.Default.HeartbeatParams, ct);
        }
    }

    private async ValueTask<Result<StateSyncResult>> HandleStateSyncAsync(LinkContext context, StateSyncParams parameters, CancellationToken ct)
    {
        if (!_handlers.TryGetValue(parameters.Type, out IStateHandler? handler))
        {
            return Result<StateSyncResult>.Fail(FleetErrors.Unsupported, $"unknown state type {parameters.Type}");
        }

        return Result<StateSyncResult>.Ok(await handler.ApplyAsync(parameters.Version, parameters.Doc, ct));
    }

    private ValueTask HandleAckAsync(LinkContext context, OutboxAckParams parameters, CancellationToken ct)
    {
        Outbox.Acknowledge(parameters.Ids.Concat(parameters.Duplicates).Select(id => Guid.TryParse(id, out Guid g) ? g : Guid.Empty));
        return ValueTask.CompletedTask;
    }

    private ValueTask HandleRevokedAsync(LinkContext context, RevokedParams parameters, CancellationToken ct)
    {
        _stopped = true;
        _log.Warn("revoked by the server", ("err", parameters.Reason));
        return ValueTask.CompletedTask;
    }

    private static async Task Quiet(Task task)
    {
        try
        {
            await task;
        }
        catch (OperationCanceledException)
        {
            // Session cancellation is expected during reconnect and shutdown.
        }
        catch (Exception ex) when (ex is WebSocketException or IOException or ObjectDisposedException or TimeoutException or InvalidOperationException)
        {
            // 会话结束时的正常异常
        }
    }

    private static string DescribeFinishedTask(Task finished, Task run, Task pump, Task heartbeat, string? transportFailure)
    {
        if (finished.IsFaulted)
        {
            string taskName = finished == run ? "receive" : finished == pump ? "outbox send" : "heartbeat";
            return $"{taskName} failed: {finished.Exception?.GetBaseException().Message ?? "unknown error"}";
        }

        if (finished == run && transportFailure is not null)
        {
            return "transport send failed: " + transportFailure;
        }

        return finished == run ? "closed by server" : "link task stopped";
    }
}
