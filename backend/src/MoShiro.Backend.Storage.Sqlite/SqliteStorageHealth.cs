using Microsoft.Data.Sqlite;
using MoShiro.Backend.Application;

namespace MoShiro.Backend.Storage.Sqlite;

public sealed class SqliteStorageHealth : IStorageHealth
{
    private readonly SqliteDatabase _db;

    public SqliteStorageHealth(SqliteDatabase db)
    {
        _db = db;
    }

    public async ValueTask<StorageHealth> CheckAsync(CancellationToken ct)
    {
        bool database;
        try
        {
            // 走单写入者：写得进去才算健康
            database = await _db.WriteAsync(c => c.Scalar<long>("SELECT 1") == 1, ct);
        }
        catch (SqliteException)
        {
            database = false;
        }

        bool raw;
        try
        {
            string probe = Path.Combine(_db.RawDirectory, ".healthz");
            await File.WriteAllTextAsync(probe, "ok", ct);
            File.Delete(probe);
            raw = true;
        }
        catch (IOException)
        {
            raw = false;
        }
        catch (UnauthorizedAccessException)
        {
            raw = false;
        }

        return new StorageHealth(database, raw);
    }
}
