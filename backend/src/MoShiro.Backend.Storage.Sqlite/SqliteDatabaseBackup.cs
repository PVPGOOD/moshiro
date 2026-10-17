using Microsoft.Data.Sqlite;
using MoShiro.Backend.Application;

namespace MoShiro.Backend.Storage.Sqlite;

/// <summary>用 <c>VACUUM INTO</c> 写一份一致的数据库副本：不停服务，WAL 里还没合并的写入也在里面。</summary>
public sealed class SqliteDatabaseBackup : IDatabaseBackup
{
    private readonly SqliteDatabase _database;

    public SqliteDatabaseBackup(SqliteDatabase database)
    {
        _database = database;
    }

    public ValueTask<string> BackupAsync(string directory, string name, CancellationToken ct)
    {
        Directory.CreateDirectory(directory);
        string path = Path.Combine(directory, name);
        try
        {
            _database.Read(connection =>
            {
                using SqliteCommand command = connection.CreateCommand();
                command.CommandText = "VACUUM INTO $path";
                command.Parameters.AddWithValue("$path", path);
                return command.ExecuteNonQuery();
            });
        }
        catch (SqliteException ex)
        {
            throw new IOException("the database backup failed: " + ex.Message, ex);
        }

        return ValueTask.FromResult(path);
    }
}
