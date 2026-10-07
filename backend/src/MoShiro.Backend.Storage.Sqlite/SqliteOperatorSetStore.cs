using Fleet.Core;
using MoShiro.Backend.Application;

namespace MoShiro.Backend.Storage.Sqlite;

public sealed class SqliteOperatorSetStore : IOperatorSetStore
{
    private readonly SqliteDatabase _db;

    public SqliteOperatorSetStore(SqliteDatabase db)
    {
        _db = db;
    }

    public ValueTask<IReadOnlyList<SignedStatementDto>> ListAsync(CancellationToken ct) =>
        _db.ReadAsync<IReadOnlyList<SignedStatementDto>>(
            c => c.Query(
                "SELECT statement, credential_id, authenticator_data, client_data_json, signature FROM operator_sets ORDER BY version",
                r => new SignedStatementDto { Statement = r.GetString(0), CredentialId = r.GetString(1), AuthenticatorData = r.GetString(2), ClientDataJson = r.GetString(3), Signature = r.GetString(4) }),
            ct);

    public ValueTask<bool> AddAsync(int version, SignedStatementDto signed, long nowMs, CancellationToken ct) =>
        _db.WriteAsync(
            c => c.Exec(
                "INSERT OR IGNORE INTO operator_sets (version, statement, credential_id, authenticator_data, client_data_json, signature, created_at) VALUES (@v, @s, @c, @a, @d, @g, @at)",
                ("@v", version), ("@s", signed.Statement), ("@c", signed.CredentialId), ("@a", signed.AuthenticatorData), ("@d", signed.ClientDataJson), ("@g", signed.Signature), ("@at", nowMs)) == 1,
            ct);
}
