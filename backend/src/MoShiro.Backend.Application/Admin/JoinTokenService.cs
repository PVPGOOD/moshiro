using Fleet.Core;

namespace MoShiro.Backend.Application;

/// <param name="Role"><c>agent</c>（默认）或 <c>probe</c>：用这个令牌注册出来的是哪种节点。</param>
public sealed record CreateJoinTokenRequest(string? Note, IReadOnlyList<string>? Labels, bool AutoApprove, int MaxUses, int ExpiresInHours, string Role = JoinTokenService.AgentRole);

/// <summary>各个系统上的安装命令（Linux 和 macOS 都用 install.sh，Windows 用 install.ps1）。</summary>
public sealed record InstallCommands(string Linux, string Macos, string Windows);

public sealed record CreatedJoinToken(JoinTokenInfo Info, string Plaintext, InstallCommands InstallCommands);

/// <summary>加入令牌：明文只在创建时返回一次，服务端只保存 SHA-256。</summary>
public sealed class JoinTokenService
{
    public const string AgentRole = "agent";
    public const string ProbeRole = "probe";

    /// <summary>令牌里存的「种类」：空表示 Agent，其余就是角色名。</summary>
    public static string KindOf(string role) => role == ProbeRole ? ProbeRole : "";

    public static string RoleOf(string kind) => kind.Length == 0 ? AgentRole : kind;

    private readonly IJoinTokenStore _store;
    private readonly BackendOptions _options;
    private readonly TimeProvider _time;

    public JoinTokenService(IJoinTokenStore store, BackendOptions options, TimeProvider time)
    {
        _store = store;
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
            request.MaxUses, now + (request.ExpiresInHours * 3_600_000L), now, ct);

        string baseUrl = (_options.PublicUrl ?? requestBaseUrl ?? "https://panel.example.com").TrimEnd('/');
        // Probe 和 Agent 一样用加入令牌注册；容器节点用部署脚本，Linux 二进制用 install.sh
        string shell = request.Role == ProbeRole
            ? $"sudo sh deploy-node.sh probe --server {baseUrl} --join {plaintext} --name <node-name>"
            : $"curl -fsSL {baseUrl}/install.sh | sh -s -- --join {plaintext} --name <node-name>";
        // PowerShell 6+（pwsh）：在 cmd 或 PowerShell 里都能直接粘贴
        string powershell = request.Role == ProbeRole
            ? $"fleet-enroll --server {baseUrl} --join {plaintext} --name <node-name> --identity-dir <dir>"
            : $"pwsh -NoProfile -ExecutionPolicy Bypass -Command \"& ([scriptblock]::Create((irm {baseUrl}/install.ps1))) -Join {plaintext} -Name <node-name>\"";
        return Result<CreatedJoinToken>.Ok(new CreatedJoinToken(info, plaintext, new InstallCommands(shell, shell, powershell)));
    }

    public ValueTask<IReadOnlyList<JoinTokenInfo>> ListAsync(CancellationToken ct) => _store.ListAsync(ct);

    public ValueTask<bool> RevokeAsync(string id, CancellationToken ct) => _store.RevokeAsync(id, _time.GetUtcNow().ToUnixTimeMilliseconds(), ct);

    /// <summary>彻底删除这条令牌记录（任何状态都可以）；还没用完的令牌删除后立即不能再用。</summary>
    public ValueTask<bool> DeleteAsync(string id, CancellationToken ct) => _store.DeleteAsync(id, ct);
}
