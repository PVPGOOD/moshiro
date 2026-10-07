namespace MoShiro.Backend.Application;

public enum PrincipalKind
{
    Anonymous,
    Session,
    Token,
}

/// <summary>
/// 已认证的主体：会话或 API key，带着它拥有的能力集合。授权只看 <see cref="Has"/>。
/// </summary>
public sealed record Principal(PrincipalKind Kind, IReadOnlySet<string> Capabilities, string? UserId, string? Username, string? CsrfToken, string? TokenId)
{
    /// <summary>会话是怎么登录的（<see cref="AuthMethods"/>）：登录方式只用于审计和显示；敏感操作靠提权窗口（触碰 passkey）。API key 为空。</summary>
    public string AuthMethod { get; init; } = "";

    /// <summary>会话的标识（令牌哈希的十六进制）：API key 为空。</summary>
    public string? SessionId { get; init; }

    /// <summary>审计和归属里显示的名字：用户名，或者 <c>key:令牌名</c>。</summary>
    public string Label => Kind == PrincipalKind.Token && UserId is null ? "key:" + (Username ?? TokenId) : Username ?? "anonymous";

    public static Principal Anonymous { get; } = new(PrincipalKind.Anonymous, new HashSet<string>(), null, null, null, null);

    public bool Has(string capability) => capability == Capability.Authenticated ? Kind != PrincipalKind.Anonymous : Capabilities.Contains(capability);

    public static IReadOnlySet<string> SetOf(IEnumerable<string> capabilities) => new HashSet<string>(capabilities, StringComparer.Ordinal);
}

public sealed record LoginResult(string SessionToken, string CsrfToken, long ExpiresAtMs, string UserId, string Username);

public sealed record CreatedApiToken(ApiTokenRecord Record, string Plaintext);
