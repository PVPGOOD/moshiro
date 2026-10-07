using System.Net.WebSockets;
using System.Security.Cryptography;
using System.Text.Json;
using Fleet.Core;
using Fleet.Identity;
using Fleet.Rpc;

namespace Fleet.Server;

/// <summary>认证：挑战、签名校验、拒绝。</summary>
internal sealed partial class NodeConnection
{
    private async Task<bool> AuthenticateAsync(CancellationToken ct)
    {
        string nonce = Convert.ToBase64String(RandomNumberGenerator.GetBytes(32));
        long expiresAtMs = _host.Time.GetUtcNow().Add(_host.Options.ChallengeTtl).ToUnixTimeMilliseconds();

        // 有服务器身份密钥：挑战里带上这次连接的临时公钥和服务器的签名，节点据此确认服务器、协商加密链路
        using var serverEphemeral = _host.ServerIdentity is null ? null : new EphemeralKey();
        var challenge = new ChallengeParams { Nonce = nonce, ExpiresAtMs = expiresAtMs };
        string? serverEphemeralText = null;
        if (_host.ServerIdentity is { } identity && serverEphemeral is not null)
        {
            serverEphemeralText = Convert.ToBase64String(serverEphemeral.PublicKeySpki);
            challenge.ServerEphemeral = serverEphemeralText;
            challenge.ServerSignature = Convert.ToBase64String(identity.Sign(ServerHello.Payload(nonce, serverEphemeral.PublicKeySpki)));
        }

        await SendAsync(RpcMessage.Notification(FleetMethods.Challenge, challenge, FleetRpcContext.Default.ChallengeParams), ct);

        using var timeout = new CancellationTokenSource(s_authTimeout, _host.Time);
        using CancellationTokenSource linked = CancellationTokenSource.CreateLinkedTokenSource(ct, timeout.Token);
        Frame? frame;
        try
        {
            frame = await ReceiveFrameAsync(linked.Token);
        }
        catch (OperationCanceledException) when (!ct.IsCancellationRequested)
        {
            await RejectAsync(null, "auth timeout", ct);
            return false;
        }

        if (frame is not { IsText: true } || !TryParse(frame.Data, out RpcMessage? message) || message.Method != FleetMethods.Auth || message.Id is null)
        {
            await RejectAsync(null, "expected fleet.auth", ct);
            return false;
        }

        AuthParams? auth = null;
        try
        {
            auth = message.Params?.Deserialize(FleetRpcContext.Default.AuthParams);
        }
        catch (JsonException)
        {
            // 按缺失处理
        }

        NodeRecord? node = auth is null ? null : await _host.Store.GetNodeAsync(new NodeId(auth.NodeId), ct);

        // 安全链路：节点的签名覆盖双方的临时公钥（AuthSecure），验过之后这条连接上的所有帧都是加密的
        byte[] nodeEphemeral = [];
        bool secure = auth?.NodeEphemeral is not null && serverEphemeral is not null && serverEphemeralText is not null && TryDecode(auth.NodeEphemeral, out nodeEphemeral);
        bool signatureOk = node is not null
            && _host.Time.GetUtcNow().ToUnixTimeMilliseconds() <= expiresAtMs
            && TryDecode(auth!.Signature, out byte[] signature)
            && (secure
                ? NodeIdentity.Verify(node.PublicKey, signature, SignaturePurpose.AuthSecure, auth.NodeId, nonce, serverEphemeralText!, auth.NodeEphemeral!)
                : auth.NodeEphemeral is null && NodeIdentity.Verify(node.PublicKey, signature, SignaturePurpose.Auth, auth.NodeId, nonce));
        if (signatureOk && secure)
        {
            _cipher = LinkCipher.ForServer(serverEphemeral!, nodeEphemeral, nonce);
        }

        if (!signatureOk)
        {
            // 节点不存在与签名错误返回同样的错误，不泄露节点是否存在。
            await RejectAsync(message.Id, "authentication failed", ct);
            return false;
        }

        _node = node;
        if (node!.Status == NodeStatus.Disabled)
        {
            await SendAsync(RpcMessage.Failure(message.Id, new FleetError(FleetErrors.NodeDisabled, "node is disabled")), ct);
            await RevokeAsync("disabled", ct);
            return false;
        }

        // 二进制：第一次握手成功的这一刻绑定，之后哈希对不上又不在 CI 签名的更新清单里，就不让它继续运行
        if (_host.BinaryAttestor is { } attestor)
        {
            BinaryDecision decision = await attestor.CheckAsync(node, new BinaryEvidence(auth!.Binary, auth.Release, auth.ReleaseSignature), ct);
            if (!decision.Accept)
            {
                await SendAsync(RpcMessage.Failure(message.Id, new FleetError(FleetErrors.BinaryMismatch, decision.Reason)), ct);
                await RejectAsync(null, "binary mismatch: " + decision.Reason, ct);
                return false;
            }
        }

        _session = new NodeSessionInfo(node.Id, _host.Time.GetUtcNow().ToUnixTimeMilliseconds(), node.NodeVersion, [], null);
        await SendAsync(
            RpcMessage.Success(message.Id.Value, new AuthResult { Status = StatusName(node.Status) }, FleetRpcContext.Default.AuthResult),
            ct);
        return true;
    }

    private async Task RejectAsync(long? id, string reason, CancellationToken ct)
    {
        FleetLog.AuthRejected(_host.Logger, reason);
        _closeReason ??= reason;
        if (id is not null)
        {
            await SendAsync(RpcMessage.Failure(id, new FleetError(FleetErrors.Unauthorized, "authentication failed")), ct);
        }

        if (_socket.State == WebSocketState.Open)
        {
            try
            {
                await _socket.CloseOutputAsync(WebSocketCloseStatus.PolicyViolation, "unauthorized", ct);
            }
            catch (WebSocketException)
            {
                // 对端已经断开
            }
        }
    }
}
