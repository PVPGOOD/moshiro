namespace MoShiro.Backend.Application;

/// <summary>进程内计数器，用于 <c>/metrics</c>（Prometheus 格式）。</summary>
public sealed class BackendCounters
{
    private long _chunksIngested;
    private long _chunksDuplicate;
    private long _chunksDiscarded;
    private long _bytesIngested;
    private long _sseConnections;
    private long _windowsAnalyzed;

    public long ChunksIngested => Interlocked.Read(ref _chunksIngested);

    public long ChunksDuplicate => Interlocked.Read(ref _chunksDuplicate);

    public long ChunksDiscarded => Interlocked.Read(ref _chunksDiscarded);

    public long BytesIngested => Interlocked.Read(ref _bytesIngested);

    public long SseConnections => Interlocked.Read(ref _sseConnections);

    public long WindowsAnalyzed => Interlocked.Read(ref _windowsAnalyzed);

    public void CountIngested(long bytes)
    {
        Interlocked.Increment(ref _chunksIngested);
        Interlocked.Add(ref _bytesIngested, bytes);
    }

    public void CountDuplicate() => Interlocked.Increment(ref _chunksDuplicate);

    public void CountDiscarded() => Interlocked.Increment(ref _chunksDiscarded);

    public void CountWindowAnalyzed() => Interlocked.Increment(ref _windowsAnalyzed);

    public void SseOpened() => Interlocked.Increment(ref _sseConnections);

    public void SseClosed() => Interlocked.Decrement(ref _sseConnections);
}
