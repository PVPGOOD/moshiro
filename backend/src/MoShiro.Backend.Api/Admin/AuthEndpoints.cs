using Fleet.Core;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Http;
using Microsoft.AspNetCore.Routing;
using MoShiro.Backend.Application;
using MoShiro.Protocol;

namespace MoShiro.Backend.Api;

/// <summary>登录、退出、当前身份。登录接口限流，失败一律返回 401，不区分“用户不存在”和“密码错误”。</summary>
public static class AuthEndpoints
{
    private const string Tag = "admin-auth";

    /// <summary>登录不需要认证：挂在没有守卫的分组上。</summary>
    public static void MapLogin(RouteGroupBuilder open)
    {
        open.MapPost("/auth/login", LoginAsync)
            .AllowsAnonymous()
            .Api("auth_login", "Sign in with a username and password", Tag)
            .Returns<LoginResponse>().ProducesProblems(400, 401, 429);
        open.MapPost("/auth/passkey/options", PasskeyLoginOptions)
            .AllowsAnonymous()
            .Api("auth_passkey_options", "A challenge for signing in with a passkey (discoverable credential, no username needed)", Tag)
            .Returns<PasskeyRequestOptionsDto>().ProducesProblems(429);
        open.MapPost("/auth/passkey/login", PasskeyLoginAsync)
            .AllowsAnonymous()
            .Api("auth_passkey_login", "Sign in with a passkey assertion; same response as the password sign-in", Tag)
            .Returns<LoginResponse>().ProducesProblems(400, 401, 429);
    }

    public static void MapSession(RouteGroupBuilder guarded)
    {
        guarded.MapPost("/auth/logout", LogoutAsync)
            .Api("auth_logout", "Sign out and clear the session cookie", Tag)
            .Returns<object>(StatusCodes.Status204NoContent).ProducesProblems(401)
            .Requires(Capability.Authenticated);
        guarded.MapGet("/auth/passkeys", ListPasskeysAsync)
            .Api("auth_passkeys_list", "The signed-in user's passkeys", Tag)
            .Returns<PageDto<PasskeyDto>>().ProducesProblems(401)
            .Requires(Capability.Authenticated);
        guarded.MapPost("/auth/passkeys/options", PasskeyCreationOptionsAsync)
            .Api("auth_passkeys_options", "A challenge for registering a new passkey (the user must be signed in)", Tag)
            .Returns<PasskeyCreationOptionsDto>().ProducesProblems(400, 401, 403)
            .Requires(Capability.Authenticated);
        guarded.MapPost("/auth/passkeys", RegisterPasskeyAsync)
            .Api("auth_passkeys_register", "Register a passkey from a WebAuthn attestation (ES256, user verification required)", Tag)
            .Returns<PasskeyDto>(StatusCodes.Status201Created).ProducesProblems(400, 401, 403, 409)
            .Requires(Capability.Authenticated);
        guarded.MapDelete("/auth/passkeys/{id}", DeletePasskeyAsync)
            .Api("auth_passkeys_delete", "Remove one of your own passkeys", Tag)
            .Returns<object>(StatusCodes.Status204NoContent).ProducesProblems(401, 404)
            .Requires(Capability.Authenticated);
        guarded.MapGet("/auth/elevation", ListElevation)
            .Api("auth_elevation_list", "The elevation windows this session has open (sensitive actions need one)", Tag)
            .Returns<PageDto<ElevationDto>>().ProducesProblems(401)
            .Requires(Capability.Authenticated);
        guarded.MapPost("/auth/elevation/options", ElevationOptionsAsync)
            .Api("auth_elevation_options", "A challenge for opening an elevation window with a passkey touch", Tag)
            .Returns<PasskeyRequestOptionsDto>().ProducesProblems(400, 401, 403, 429)
            .Requires(Capability.Authenticated);
        guarded.MapPost("/auth/elevation", ElevateAsync)
            .Api("auth_elevate", "Open an elevation window from a passkey assertion (enroll 15 min, revoke 5 min, credential one use within 60 s)", Tag)
            .Returns<ElevationDto>().ProducesProblems(400, 401, 403, 429)
            .Requires(Capability.Authenticated);
        guarded.MapDelete("/auth/elevation", EndElevation)
            .Api("auth_elevation_end", "Close all elevation windows of this session", Tag)
            .Returns<object>(StatusCodes.Status204NoContent).ProducesProblems(401)
            .Requires(Capability.Authenticated);
        guarded.MapGet("/auth/me", Me)
            .Api("auth_me", "The current identity", Tag)
            .Returns<MeDto>().ProducesProblems(401)
            .Requires(Capability.Authenticated);
    }

    private static async Task<IResult> LoginAsync(HttpContext http, LoginRequest request, AuthService auth, AuditService audit, LoginRateLimiter limiter, BackendOptions options)
    {
        string source = http.Connection.RemoteIpAddress?.ToString() ?? "unknown";
        if (!limiter.TryAcquire(source, out int retryAfter))
        {
            return Problems.RetryAfter(http, new FleetError(MoShiroErrors.TooManyRequests, "too many sign-in attempts"), retryAfter);
        }

        Result<LoginResult> result = await auth.LoginAsync(request.Username ?? "", request.Password ?? "", http.RequestAborted);
        string remote = source;
        if (!result.TryGet(out LoginResult? login, out FleetError? error))
        {
            await audit.RecordAsync(null, request.Username ?? "", AuthMethods.Password, "auth.login", null, null, remote, false, http.RequestAborted);
            return Problems.From(http, error);
        }

        await audit.RecordAsync(login.UserId, login.Username, AuthMethods.Password, "auth.login", null, null, remote, true, http.RequestAborted);
        return IssueSession(http, login, request.ReturnSession == true, options);
    }

    /// <summary>发放会话：Cookie（同源前端）或在响应里返回会话令牌（跨域前端的 return_session）。密码登录和 passkey 登录共用。</summary>
    private static Microsoft.AspNetCore.Http.HttpResults.JsonHttpResult<LoginResponse> IssueSession(HttpContext http, LoginResult login, bool returnSession, BackendOptions options)
    {
        if (!returnSession)
        {
            http.Response.Cookies.Append(
                PrincipalResolver.SessionCookie,
                login.SessionToken,
                new CookieOptions
                {
                    HttpOnly = true,
                    Secure = options.SecureCookies,
                    SameSite = SameSiteMode.Strict,
                    Path = "/",
                    Expires = DateTimeOffset.FromUnixTimeMilliseconds(login.ExpiresAtMs),
                });
        }

        http.Response.Headers.CacheControl = "no-store";
        return TypedResults.Json(new LoginResponse(login.UserId, login.Username, login.CsrfToken, Mappers.Time(login.ExpiresAtMs), returnSession ? login.SessionToken : null), ApiJsonContext.Default.LoginResponse);
    }

    /// <summary>这次请求的 WebAuthn 依赖方：配置优先，其次面板对外地址，最后是请求自己的主机。</summary>
    private static PasskeyContext PasskeyContextOf(HttpContext http, BackendOptions options)
    {
        string own = $"{http.Request.Scheme}://{http.Request.Host}";
        Uri? configured = Uri.TryCreate(options.PublicUrl, UriKind.Absolute, out Uri? uri) ? uri : null;
        string rpId = !string.IsNullOrWhiteSpace(options.WebAuthnRpId) ? options.WebAuthnRpId.Trim() : configured?.Host ?? http.Request.Host.Host;
        IEnumerable<string> origins = !string.IsNullOrWhiteSpace(options.WebAuthnOrigins)
            ? options.WebAuthnOrigins.Split(',', StringSplitOptions.RemoveEmptyEntries | StringSplitOptions.TrimEntries).Select(o => o.TrimEnd('/'))
            : [configured is null ? own : configured.GetLeftPart(UriPartial.Authority)];
        return new PasskeyContext(rpId, new HashSet<string>(origins, StringComparer.Ordinal));
    }

    /// <summary>限流。<paramref name="scope"/> 把「取挑战」和「提交登录」分成两个桶：页面加载取挑战不该占用登录失败的额度。</summary>
    private static IResult Limited(HttpContext http, LoginRateLimiter limiter, out bool ok, string scope = "", int? limit = null)
    {
        string source = scope + (http.Connection.RemoteIpAddress?.ToString() ?? "unknown");
        ok = limiter.TryAcquire(source, out int retryAfter, limit);
        return ok ? TypedResults.NoContent() : Problems.RetryAfter(http, new FleetError(MoShiroErrors.TooManyRequests, "too many sign-in attempts"), retryAfter);
    }

    /// <summary>取挑战只是页面加载和点按钮，不是猜密码：额度比登录失败宽松，挑战总量另有上限（淘汰最旧的）。</summary>
    private const int PasskeyOptionsPerMinute = 60;

    private static IResult PasskeyLoginOptions(HttpContext http, PasskeyService passkeys, LoginRateLimiter limiter, BackendOptions options)
    {
        IResult limit = Limited(http, limiter, out bool ok, "passkey-options:", limit: PasskeyOptionsPerMinute);
        if (!ok)
        {
            return limit;
        }

        RequestOptions o = passkeys.BeginLogin(PasskeyContextOf(http, options));
        http.Response.Headers.CacheControl = "no-store";
        return TypedResults.Json(new PasskeyRequestOptionsDto(o.Challenge, o.RpId, o.TimeoutMs), ApiJsonContext.Default.PasskeyRequestOptionsDto);
    }

    private static async Task<IResult> PasskeyLoginAsync(HttpContext http, PasskeyLoginRequest request, PasskeyService passkeys, AuditService audit, LoginRateLimiter limiter, BackendOptions options)
    {
        IResult limit = Limited(http, limiter, out bool ok);
        if (!ok)
        {
            return limit;
        }

        Result<LoginResult> result = await passkeys.LoginAsync(
            new PasskeyAssertion(request.CredentialId ?? "", request.AuthenticatorData ?? "", request.ClientDataJson ?? "", request.Signature ?? ""), PasskeyContextOf(http, options), http.RequestAborted);
        string? remote = http.Connection.RemoteIpAddress?.ToString();
        if (!result.TryGet(out LoginResult? login, out FleetError? error))
        {
            await audit.RecordAsync(null, "?", AuthMethods.Passkey, "auth.login", null, null, remote, false, http.RequestAborted);
            return Problems.From(http, error);
        }

        await audit.RecordAsync(login.UserId, login.Username, AuthMethods.Passkey, "auth.login", null, null, remote, true, http.RequestAborted);
        return IssueSession(http, login, request.ReturnSession == true, options);
    }

    private static async Task<IResult> ListPasskeysAsync(HttpContext http, PasskeyService passkeys)
    {
        string userId = http.GetPrincipal().UserId ?? "";
        IReadOnlyList<PasskeyRecord> list = userId.Length == 0 ? [] : await passkeys.ListAsync(userId, http.RequestAborted);
        return TypedResults.Json(new PageDto<PasskeyDto>([.. list.Select(Mappers.ToDto)], null), ApiJsonContext.Default.PageDtoPasskeyDto);
    }

    /// <summary>已经有 passkey 的用户再加一个，要先用已有的触碰一次；第一个 passkey（还没有可触碰的）不要求。</summary>
    private static async Task<IResult?> CredentialGateAsync(HttpContext http, PasskeyService passkeys, bool consume)
    {
        string? userId = http.GetPrincipal().UserId;
        return userId is null || (await passkeys.ListAsync(userId, http.RequestAborted)).Count == 0 ? null : ElevationGate.Require(http, ElevationClass.Credential, consume);
    }

    private static async Task<IResult> PasskeyCreationOptionsAsync(HttpContext http, PasskeyService passkeys, BackendOptions options)
    {
        if (await CredentialGateAsync(http, passkeys, consume: false) is { } needed)
        {
            return needed;
        }

        Result<CreationOptions> result = await passkeys.BeginRegistrationAsync(http.GetPrincipal(), PasskeyContextOf(http, options), http.RequestAborted);
        if (!result.TryGet(out CreationOptions? o, out FleetError? error))
        {
            return Problems.From(http, error);
        }

        http.Response.Headers.CacheControl = "no-store";
        return TypedResults.Json(new PasskeyCreationOptionsDto(o.Challenge, o.RpId, o.RpName, o.UserId, o.UserName, o.ExcludeCredentials, o.TimeoutMs), ApiJsonContext.Default.PasskeyCreationOptionsDto);
    }

    private static async Task<IResult> RegisterPasskeyAsync(HttpContext http, RegisterPasskeyRequest request, PasskeyService passkeys, BackendOptions options)
    {
        if (await CredentialGateAsync(http, passkeys, consume: true) is { } needed)
        {
            return needed;
        }

        Result<PasskeyRecord> result = await passkeys.RegisterAsync(
            http.GetPrincipal(), new PasskeyRegistration(request.Name ?? "", request.CredentialId ?? "", request.AttestationObject ?? "", request.ClientDataJson ?? "", request.Transports), PasskeyContextOf(http, options), http.RequestAborted);
        return result.TryGet(out PasskeyRecord? record, out FleetError? error)
            ? TypedResults.Json(Mappers.ToDto(record), ApiJsonContext.Default.PasskeyDto, statusCode: StatusCodes.Status201Created)
            : Problems.From(http, error);
    }

    private static async Task<IResult> DeletePasskeyAsync(HttpContext http, PasskeyService passkeys, string id)
    {
        if (ElevationGate.Require(http, ElevationClass.Credential, consume: true) is { } needed)
        {
            return needed;
        }

        return http.GetPrincipal().UserId is { } userId && await passkeys.DeleteAsync(userId, id, http.RequestAborted)
            ? TypedResults.NoContent()
            : Problems.Create(http, MoShiroErrors.NotFound, "no such passkey");
    }

    private static Microsoft.AspNetCore.Http.HttpResults.JsonHttpResult<PageDto<ElevationDto>> ListElevation(HttpContext http, ElevationService elevation)
    {
        IReadOnlyList<ElevationWindow> open = http.GetPrincipal().SessionId is { } session ? elevation.Active(session) : [];
        return TypedResults.Json(new PageDto<ElevationDto>([.. open.Select(Mappers.ToDto)], null), ApiJsonContext.Default.PageDtoElevationDto);
    }

    private static async Task<IResult> ElevationOptionsAsync(HttpContext http, ElevationRequest request, PasskeyService passkeys, LoginRateLimiter limiter, BackendOptions options)
    {
        IResult limit = Limited(http, limiter, out bool ok, "elevation-options:", limit: PasskeyOptionsPerMinute);
        if (!ok)
        {
            return limit;
        }

        if (!Elevation.TryParse(request.Class, out ElevationClass elevation))
        {
            return Problems.From(http, ValidationError.Single("class", "must be enroll, revoke or credential"));
        }

        Result<RequestOptions> result = await passkeys.BeginElevationAsync(http.GetPrincipal(), elevation, PasskeyContextOf(http, options), http.RequestAborted);
        if (!result.TryGet(out RequestOptions? o, out FleetError? error))
        {
            return Problems.From(http, error);
        }

        http.Response.Headers.CacheControl = "no-store";
        return TypedResults.Json(new PasskeyRequestOptionsDto(o.Challenge, o.RpId, o.TimeoutMs, o.AllowCredentials), ApiJsonContext.Default.PasskeyRequestOptionsDto);
    }

    private static async Task<IResult> ElevateAsync(HttpContext http, ElevationAssertionRequest request, PasskeyService passkeys, AuditService audit, LoginRateLimiter limiter, BackendOptions options)
    {
        IResult limit = Limited(http, limiter, out bool ok, "elevation:");
        if (!ok)
        {
            return limit;
        }

        if (!Elevation.TryParse(request.Class, out ElevationClass elevation))
        {
            return Problems.From(http, ValidationError.Single("class", "must be enroll, revoke or credential"));
        }

        Principal principal = http.GetPrincipal();
        Result<ElevationWindow> result = await passkeys.ElevateAsync(
            principal, elevation, new PasskeyAssertion(request.CredentialId ?? "", request.AuthenticatorData ?? "", request.ClientDataJson ?? "", request.Signature ?? ""), PasskeyContextOf(http, options), http.RequestAborted);
        if (!result.TryGet(out ElevationWindow? window, out FleetError? error))
        {
            await audit.RecordAsync(principal, "auth.elevate", null, Elevation.IdOf(elevation), http.Connection.RemoteIpAddress?.ToString(), false, http.RequestAborted);
            return Problems.From(http, error);
        }

        http.SetDetail(Elevation.IdOf(elevation));
        http.Response.Headers.CacheControl = "no-store";
        return TypedResults.Json(Mappers.ToDto(window), ApiJsonContext.Default.ElevationDto);
    }

    private static Microsoft.AspNetCore.Http.HttpResults.NoContent EndElevation(HttpContext http, ElevationService elevation)
    {
        if (http.GetPrincipal().SessionId is { } session)
        {
            elevation.End(session);
        }

        return TypedResults.NoContent();
    }

    private static async Task<IResult> LogoutAsync(HttpContext http, AuthService auth, ElevationService elevation)
    {
        if (http.GetPrincipal().SessionId is { } own)
        {
            elevation.End(own);
        }

        string? bearer = PrincipalResolver.BearerOf(http);
        if (bearer is not null)
        {
            await auth.LogoutAsync(bearer, http.RequestAborted); // 登录时 return_session 拿到的会话令牌；API 令牌不是会话，这里什么也不会发生
        }
        else if (http.Request.Cookies.TryGetValue(PrincipalResolver.SessionCookie, out string? session))
        {
            await auth.LogoutAsync(session, http.RequestAborted);
        }

        http.Response.Cookies.Delete(PrincipalResolver.SessionCookie, new CookieOptions { Path = "/" });
        return TypedResults.NoContent();
    }

    private static Microsoft.AspNetCore.Http.HttpResults.JsonHttpResult<MeDto> Me(HttpContext http)
    {
        Principal principal = http.GetPrincipal();
        return TypedResults.Json(
            new MeDto(principal.Kind.ToString().ToLowerInvariant(), [.. principal.Capabilities.Order(StringComparer.Ordinal)], principal.UserId, principal.Username, principal.CsrfToken),
            ApiJsonContext.Default.MeDto);
    }
}
