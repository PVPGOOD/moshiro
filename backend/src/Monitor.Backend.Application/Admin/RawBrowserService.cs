using Fleet.Core;
using Monitor.Protocol;

namespace Monitor.Backend.Application;

/// <summary>原始数据的检索与下载（管理员）。块过了保留期返回 raw_expired，从来不存在返回 chunk_not_found。</summary>
public sealed class RawBrowserService
{
    private readonly IRawStore _raw;
    private readonly SettingsService _settings;
    private readonly TimeProvider _time;

    public RawBrowserService(IRawStore raw, SettingsService settings, TimeProvider time)
    {
        _raw = raw;
        _settings = settings;
        _time = time;
    }

    public ValueTask<IReadOnlyList<RawChunkMeta>> ListAsync(RawQuery query, CancellationToken ct) => _raw.FindAsync(query, ct);

    public async ValueTask<Result<(RawChunkMeta Meta, byte[] Bytes)>> GetAsync(ChunkId id, CancellationToken ct)
    {
        RawChunkMeta? meta = await _raw.GetMetaAsync(id, ct);
        if (meta is not null)
        {
            byte[]? bytes = await _raw.ReadAsync(meta, ct);
            return bytes is null
                ? Result<(RawChunkMeta, byte[])>.Fail(MonitorErrors.RawExpired, "the raw data has expired")
                : Result<(RawChunkMeta, byte[])>.Ok((meta, bytes));
        }

        // 索引已经随保留期清理：ID 里的时间戳（UUIDv7）早于保留期就是 expired
        int days = await _settings.GetIntAsync(SettingsService.TestRawDays, ct);
        long cutoff = _time.GetUtcNow().ToUnixTimeMilliseconds() - (days * 86_400_000L);
        return ChunkTimestampMs(id.Value) is { } created && created < cutoff
            ? Result<(RawChunkMeta, byte[])>.Fail(MonitorErrors.RawExpired, "the raw data has expired")
            : Result<(RawChunkMeta, byte[])>.Fail(MonitorErrors.ChunkNotFound, "chunk not found");
    }

    /// <summary>UUIDv7 的前 48 位是毫秒时间戳。</summary>
    public static long? ChunkTimestampMs(Guid id)
    {
        if (id.Version != 7)
        {
            return null;
        }

        Span<byte> bytes = stackalloc byte[16];
        id.TryWriteBytes(bytes, bigEndian: true, out _);
        long ms = 0;
        for (int i = 0; i < 6; i++)
        {
            ms = (ms << 8) | bytes[i];
        }

        return ms;
    }
}
