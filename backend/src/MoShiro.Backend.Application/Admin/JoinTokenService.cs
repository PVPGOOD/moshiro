using Fleet.Core;
using Fleet.Identity;
using MoShiro.Protocol;

namespace MoShiro.Backend.Application;

/// <param name="Role"><c>agent</c>（默认）或 <c>probe</c>：用这个令牌注册出来的是哪种节点。</param>
public sealed record CreateJoinTokenRequest(string? Note, IReadOnlyList<string>? Labels, bool AutoApprove, int MaxUses, int ExpiresInHours, string Role = JoinTokenService.AgentRole, string? CreatedBy = null);

/// <summary>各个系统上的一行安装命令：Linux 用 bash、macOS 用 zsh、Windows 用 PowerShell。命令里只有一次性代码，节点名字默认取主机名；Agent 和 Probe 是同一份脚本，角色由代码决定。</summary>
public sealed record InstallCommands(string Linux, string Macos, string Windows);

public sealed record CreatedJoinToken(JoinTokenInfo Info, string Plaintext, InstallCommands InstallCommands);

/// <summary>安装脚本里要填的四个值。</summary>
public sealed record InstallTarget(string Role, string Server, string Code, string Image);

/// <summary>加入令牌：明文只在创建时返回一次，服务端只保存 SHA-256。</summary>
public sealed class JoinTokenService
{
    public const string AgentRole = "agent";
    public const string ProbeRole = "probe";

    /// <summary>令牌里存的「种类」：空表示 Agent，其余就是角色名。</summary>
    public static string KindOf(string role) => role == ProbeRole ? ProbeRole : "";

    public static string RoleOf(string kind) => kind.Length == 0 ? AgentRole : kind;

    private readonly IJoinTokenStore _store;
    private readonly TrustService _trust;
    private readonly BackendOptions _options;
    private readonly TimeProvider _time;

    public JoinTokenService(IJoinTokenStore store, TrustService trust, BackendOptions options, TimeProvider time)
    {
        _store = store;
        _trust = trust;
        _options = options;
        _time = time;
    }

    public async ValueTask<Result<CreatedJoinToken>> CreateAsync(CreateJoinTokenRequest request, string? requestBaseUrl, CancellationToken ct)
    {
        var errors = new Dictionary<string, string>();
        if (request.Role is not (AgentRole or ProbeRole))
        {
            errors["role"] = "must be agent or probe";
        }

        if (request.MaxUses is < 1 or > 1000)
        {
            errors["max_uses"] = "must be between 1 and 1000";
        }

        if (request.ExpiresInHours is < 1 or > 24 * 365)
        {
            errors["expires_in_hours"] = "must be between 1 and 8760";
        }

        if (request.Labels is { } labels && (labels.Count > 16 || labels.Any(l => l.Length is 0 or > 32)))
        {
            errors["labels"] = "at most 16 labels of 1-32 characters";
        }

        if (request.Note is { Length: > 200 })
        {
            errors["note"] = "must be at most 200 characters";
        }

        if (errors.Count > 0)
        {
            return ValidationError.Fail<CreatedJoinToken>(errors);
        }

        string plaintext = TokenHash.NewToken("jt");
        long now = _time.GetUtcNow().ToUnixTimeMilliseconds();
        JoinTokenInfo info = await _store.CreateAsync(
            Ulid.NewPrefixed("jtk", _time), TokenHash.Sha256(plaintext), request.Note, request.Labels ?? [], request.AutoApprove, KindOf(request.Role),
            request.MaxUses, now + (request.ExpiresInHours * 3_600_000L), now, request.CreatedBy, null, ct);

        string baseUrl = BaseUrl(requestBaseUrl);
        string query = $"{baseUrl}/install?code={plaintext}";
        return Result<CreatedJoinToken>.Ok(new CreatedJoinToken(info, plaintext, new InstallCommands(
            $"curl -fsSL '{query}' | bash",
            $"curl -fsSL '{query}' | zsh",
            $"irm '{baseUrl}/install.ps1?code={plaintext}' | iex")));
    }

    /// <summary>
    /// 用操作员 passkey 签的委托创建加入码：码本身（认证串）由浏览器用种子派生，面板只拿到它的哈希，推不出种子，
    /// 所以面板自己没法为这个码签绑定。有效期、角色、次数都以签名的语句为准。
    /// </summary>
    public async ValueTask<Result<JoinTokenInfo>> CreateSignedAsync(SignedStatementDto signedGrant, string? note, IReadOnlyList<string>? labels, bool autoApprove, string? createdBy, CancellationToken ct)
    {
        OperatorSet? set = await _trust.CurrentAsync(ct);
        if (set is null)
        {
            return Result<JoinTokenInfo>.Fail(MoShiroErrors.ValidationFailed, "set up the operator trust root first (System, Trust)");
        }

        Grant? grant = OperatorTrust.ParseGrant(signedGrant.Statement);
        if (grant is null || !OperatorTrust.VerifyOperator(signedGrant.ToSigned(), set))
        {
            return Result<JoinTokenInfo>.Fail(MoShiroErrors.Forbidden, "the grant is not signed by an operator passkey");
        }

        long now = _time.GetUtcNow().ToUnixTimeMilliseconds();
        var errors = new Dictionary<string, string>();
        if (grant.Role is not (AgentRole or ProbeRole))
        {
            errors["role"] = "must be agent or probe";
        }

        if (grant.Uses is < 1 or > 1000)
        {
            errors["uses"] = "must be between 1 and 1000";
        }

        if (grant.NotAfterMs <= now || grant.NotAfterMs - now > 24 * 365 * 3_600_000L || grant.NotBeforeMs > now + 300_000)
        {
            errors["validity"] = "the grant must be valid now and for at most one year";
        }

        if (!System.Text.RegularExpressions.Regex.IsMatch(grant.AuthHash, "^[0-9a-f]{64}$"))
        {
            errors["auth"] = "must be a lowercase sha-256 hex";
        }

        if (labels is { } l && (l.Count > 16 || l.Any(x => x.Length is 0 or > 32)))
        {
            errors["labels"] = "at most 16 labels of 1-32 characters";
        }

        if (note is { Length: > 200 })
        {
            errors["note"] = "must be at most 200 characters";
        }

        if (errors.Count > 0)
        {
            return ValidationError.Fail<JoinTokenInfo>(errors);
        }

        byte[] hash = Convert.FromHexString(grant.AuthHash);
        if (await _store.FindAsync(hash, ct) is not null)
        {
            return Result<JoinTokenInfo>.Fail(MoShiroErrors.NameConflict, "this code already exists");
        }

        return Result<JoinTokenInfo>.Ok(await _store.CreateAsync(
            Ulid.NewPrefixed("jtk", _time), hash, note, labels ?? [], autoApprove, KindOf(grant.Role), grant.Uses, grant.NotAfterMs, now, createdBy, signedGrant, ct));
    }

    private string BaseUrl(string? requestBaseUrl) => (_options.PublicUrl ?? requestBaseUrl ?? "https://panel.example.com").TrimEnd('/');

    /// <summary>
    /// 安装脚本要填的值：由代码找到令牌（不消耗），角色、网关、镜像都在这里决定，Agent 和 Probe 共用同一份脚本。
    /// 代码不存在、已吊销、已过期或用完了返回 null。网关和镜像要是含有会破坏脚本引号的字符也返回 null。
    /// </summary>
    public async ValueTask<InstallTarget?> ResolveInstallAsync(string code, string? requestBaseUrl, CancellationToken ct)
    {
        if (code.Length is 0 or > 200)
        {
            return null;
        }

        JoinTokenInfo? token = await _store.FindAsync(TokenHash.Sha256(code), ct);
        if (token is null || token.RevokedAtMs is not null || token.ExpiresAtMs <= _time.GetUtcNow().ToUnixTimeMilliseconds() || token.Uses >= token.MaxUses)
        {
            return null;
        }

        string role = RoleOf(token.Kind);
        string registry = (_options.NodeImageRegistry ?? "").Trim('/');
        string ns = _options.ImageNamespace.Trim('/');
        string image = $"{(registry.Length > 0 ? registry + "/" : "")}{(ns.Length > 0 ? ns : "moshiro")}/moshiro-{role}:latest";
        string server = BaseUrl(requestBaseUrl);
        return IsSafe(server) && IsSafe(image) && IsSafe(code) ? new InstallTarget(role, server, code, image) : null;
    }

    /// <summary>值会被放进脚本的单引号里：只允许 URL 和镜像名里正常出现的字符。</summary>
    private static bool IsSafe(string value) => value.All(c => char.IsAsciiLetterOrDigit(c) || c is '.' or '-' or '_' or ':' or '/' or '[' or ']' or '~' or '%');

    public ValueTask<IReadOnlyList<JoinTokenInfo>> ListAsync(CancellationToken ct) => _store.ListAsync(ct);

    public ValueTask<bool> RevokeAsync(string id, CancellationToken ct) => _store.RevokeAsync(id, _time.GetUtcNow().ToUnixTimeMilliseconds(), ct);

    /// <summary>彻底删除这条令牌记录（任何状态都可以）；还没用完的令牌删除后立即不能再用。</summary>
    public ValueTask<bool> DeleteAsync(string id, CancellationToken ct) => _store.DeleteAsync(id, ct);
}
