using Fleet.Core;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Http;
using Microsoft.AspNetCore.Routing;
using MoShiro.Backend.Application;
using MoShiro.Protocol;

namespace MoShiro.Backend.Api;

/// <summary>
/// 信任根（docs/access.md 第 7 节）：操作员集合由 passkey 签名，节点从安装命令里固定的创世指纹出发验证它；
/// 带操作员委托的加入码也在这里创建——委托是 passkey 对「这个码」签的，面板自己签不出来。
/// </summary>
public static class TrustEndpoints
{
    private const string Tag = "admin-trust";

    public static void Map(RouteGroupBuilder guarded)
    {
        guarded.MapGet("/trust", StateAsync)
            .Api("trust_get", "The operator trust root: genesis fingerprint, version, whether it matches the registered passkeys, and the next version to sign", Tag)
            .Returns<TrustStateDto>().ProducesProblems(401, 403)
            .Requires(Capability.FleetRead);
        guarded.MapPost("/trust", CommitAsync)
            .Api("trust_commit", "Store the next operator set, signed with a passkey (the first one sets the genesis and needs a credential window)", Tag)
            .Returns<TrustStateDto>(StatusCodes.Status201Created).ProducesProblems(400, 401, 403, 409)
            .Requires(Capability.AccountsManage)
            .ElevationExempt();
        guarded.MapPost("/join-tokens/signed", CreateSignedTokenAsync)
            .Api("join_tokens_create_signed", "Create a join code from a grant the operator signed with a passkey; the browser derives the code from a seed the panel never sees", Tag)
            .Returns<JoinTokenDto>(StatusCodes.Status201Created).ProducesProblems(400, 401, 403, 409)
            .Requires(Capability.FleetEnroll)
            .ElevationExempt();
    }

    private static async Task<IResult> StateAsync(HttpContext http, TrustService trust, BackendOptions options)
    {
        TrustState state = await trust.StateAsync(AuthEndpoints.PasskeyContextOf(http, options), http.RequestAborted);
        http.Response.Headers.CacheControl = "no-store";
        return TypedResults.Json(Mappers.ToDto(state), ApiJsonContext.Default.TrustStateDto);
    }

    private static async Task<IResult> CommitAsync(HttpContext http, SignedStatementDto signed, TrustService trust, AgentService agents, BackendOptions options)
    {
        PasskeyContext context = AuthEndpoints.PasskeyContextOf(http, options);
        // 第一次（创世）是整个信任根的起点：除了 passkey 签名，还要凭证窗口，避免只拿到一个密码会话的人抢先立根
        if ((await trust.StateAsync(context, http.RequestAborted)).Initialized is false && ElevationGate.Require(http, ElevationClass.Credential, consume: true) is { } needed)
        {
            return needed;
        }

        Result<TrustState> result = await trust.CommitAsync(signed, context, http.RequestAborted);
        if (!result.TryGet(out TrustState? state, out FleetError? error))
        {
            return Problems.From(http, error);
        }

        await agents.AfterAgentSetChangedAsync(http.RequestAborted); // 新的操作员集合要随名册下发给节点
        http.SetDetail($"operator set v{state.Version}");
        return TypedResults.Json(Mappers.ToDto(state), ApiJsonContext.Default.TrustStateDto, statusCode: StatusCodes.Status201Created);
    }

    private static async Task<IResult> CreateSignedTokenAsync(HttpContext http, CreateSignedJoinTokenRequest request, JoinTokenService tokens)
    {
        Result<JoinTokenInfo> result = await tokens.CreateSignedAsync(request.Grant, request.Note, request.Labels, request.AutoApprove ?? true, http.GetPrincipal().Label, http.RequestAborted);
        if (!result.TryGet(out JoinTokenInfo? info, out FleetError? error))
        {
            return Problems.From(http, error);
        }

        http.SetDetail($"{JoinTokenService.RoleOf(info.Kind)}: {request.Note}");
        http.Response.Headers.CacheControl = "no-store";
        return TypedResults.Json(Mappers.ToDto(info), ApiJsonContext.Default.JoinTokenDto, statusCode: StatusCodes.Status201Created);
    }
}
