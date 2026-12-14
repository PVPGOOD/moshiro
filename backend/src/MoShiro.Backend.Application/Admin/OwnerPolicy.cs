using Fleet.Core;
using Fleet.Identity;

namespace MoShiro.Backend.Application;

/// <summary>
/// 节点的属主：创建加入码时选定的 passkey 凭证 id，写进安装命令，节点注册时固定在本地。
/// 属主必须是当前账户已加入操作员集合的凭证。未指定时默认选择该账户的所有可用凭证；
/// <see cref="BackendOptions.RequireOwner"/> 打开时（默认）至少要选一把。
/// </summary>
public static class OwnerPolicy
{
    public static Result<string[]> Resolve(bool required, OperatorSet? set, IReadOnlyList<string> owned, IReadOnlyList<string>? requested)
    {
        if (set is null)
        {
            return required || requested is { Count: > 0 }
                ? ValidationError.Fail<string[]>("controllers", "set up the trust root first (System, Trust): every node needs an owner passkey")
                : Result<string[]>.Ok([]);
        }

        string[] eligible = [.. set.Keys.Select(k => k.CredentialId).Intersect(owned, StringComparer.Ordinal)];
        string[] chosen = requested is null ? eligible : [.. requested.Distinct(StringComparer.Ordinal)];
        if (chosen.Any(c => !eligible.Contains(c, StringComparer.Ordinal)))
        {
            return ValidationError.Fail<string[]>("controllers", "must be passkeys of your account in the operator set");
        }

        return required && chosen.Length == 0
            ? ValidationError.Fail<string[]>("controllers", "pick at least one owner passkey of your account in the operator set")
            : Result<string[]>.Ok(chosen);
    }
}
