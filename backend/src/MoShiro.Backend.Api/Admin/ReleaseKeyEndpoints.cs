using Fleet.Core;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Http;
using Microsoft.AspNetCore.Routing;
using MoShiro.Backend.Application;

namespace MoShiro.Backend.Api;

/// <summary>可信资产来源：官方发布密钥（只读）和可选的自有发布公钥（默认没有）。改动写审计。</summary>
public static class ReleaseKeyEndpoints
{
    private const string Tag = "admin-release-key";

    public static void Map(RouteGroupBuilder group)
    {
        group.MapGet("/release-key", GetAsync)
            .Api("release_key_get", "The release keys this panel trusts: the built-in official key and the optional own key", Tag)
            .Returns<ReleaseKeysDto>().ProducesProblems(401, 403)
            .Requires(Capability.UpdateRead);
        group.MapPut("/release-key", SetAsync)
            .Api("release_key_set", "Trust your own release public key (P-256 PEM; never the private key) in addition to the official one", Tag)
            .Returns<ReleaseKeysDto>().ProducesProblems(400, 401, 403)
            .Requires(Capability.UpdateConfirm);
        group.MapDelete("/release-key", ClearAsync)
            .Api("release_key_clear", "Stop trusting your own release key; manifests only it signed are dropped", Tag)
            .Returns<ReleaseKeysDto>().ProducesProblems(401, 403)
            .Requires(Capability.UpdateConfirm);
    }

    private static async Task<IResult> GetAsync(ReleaseKeyService keys, CancellationToken ct) => Json(await keys.GetAsync(ct));

    private static async Task<IResult> SetAsync(HttpContext http, ReleaseKeyService keys, SetReleaseKeyRequest request)
    {
        Result<ReleaseKeys> result = await keys.SetCustomAsync(request.PublicKey, http.RequestAborted);
        if (!result.TryGet(out ReleaseKeys? view, out FleetError? error))
        {
            return Problems.From(http, error);
        }

        http.SetDetail("own release key " + view.Custom!.Fingerprint);
        return Json(view);
    }

    private static async Task<IResult> ClearAsync(HttpContext http, ReleaseKeyService keys, ReleaseService releases)
    {
        await keys.ClearCustomAsync(http.RequestAborted);
        await releases.PurgeUnverifiedAsync(http.RequestAborted);
        http.SetDetail("own release key removed");
        return Json(await keys.GetAsync(http.RequestAborted));
    }

    private static Microsoft.AspNetCore.Http.HttpResults.JsonHttpResult<ReleaseKeysDto> Json(ReleaseKeys keys) =>
        TypedResults.Json(new ReleaseKeysDto(new ReleaseKeyDto(keys.Official.Fingerprint, keys.Official.PublicKey), keys.Custom is null ? null : new ReleaseKeyDto(keys.Custom.Fingerprint, keys.Custom.PublicKey)), ApiJsonContext.Default.ReleaseKeysDto);
}
