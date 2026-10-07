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
        await SendAsync(
            RpcMessage.Notification(FleetMethods.Challenge, new ChallengeParams { Nonce = nonce, ExpiresAtMs = expiresAtMs }, FleetRpcContext.Default.ChallengeParams),
            ct);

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
        bool signatureOk = node is not null
            && _host.Time.GetUtcNow().ToUnixTimeMilliseconds() <= expiresAtMs
            && TryDecode(auth!.Signature, out byte[] signature)
            && NodeIdentity.Verify(node.PublicKey, signature, SignaturePurpose.Auth, auth.NodeId, nonce);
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
