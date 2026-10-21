using System.Collections.Concurrent;
using Fleet.Core;
using MoShiro.Protocol;

namespace MoShiro.Backend.Application;

public sealed record NodeRuntimeLog(long Id, long AtUtcMs, string Level, string Message, IReadOnlyDictionary<string, string> Fields);

public sealed record NodeRuntimeLogSnapshot(IReadOnlyList<NodeRuntimeLog> Items, long Dropped);

/// <summary>
/// 节点日志：心跳只带各级别的计数（不带文本），文本由这里按需向节点拉取。管理端打开日志页时拉最新的；
/// 节点报告了错误，也会自动拉一次警告以上的日志留着，供事后查看（Backend 内存里每个节点保留最近 <see cref="CapacityPerNode"/> 条）。
/// </summary>
public sealed class NodeRuntimeLogService(TimeProvider time, IAgentGateway gateway)
{
    private const int CapacityPerNode = 512;
    private const int PullLimit = 200;
    private static readonly TimeSpan s_autoPullEvery = TimeSpan.FromMinutes(1);

    private readonly ConcurrentDictionary<NodeId, LogBuffer> _nodes = new();

    /// <summary>心跳里的日志计数：有新的错误就在后台自动拉一次警告以上的日志。</summary>
    public void Observe(NodeId node, LogSummaryDto? summary)
    {
        if (summary is null || summary.Error <= 0)
        {
            return;
        }

        LogBuffer buffer = _nodes.GetOrAdd(node, static _ => new LogBuffer());
        long now = time.GetUtcNow().ToUnixTimeMilliseconds();
        lock (buffer.Gate)
        {
            if (buffer.Pulling || now - buffer.LastAutoPullMs < s_autoPullEvery.TotalMilliseconds)
            {
                return;
            }

            buffer.LastAutoPullMs = now;
        }

        _ = Task.Run(async () =>
        {
            try
            {
                await PullAsync(node, PullLimit, "warn", CancellationToken.None);
            }
            catch (Exception ex) when (ex is not OutOfMemoryException)
            {
                // 拉取是尽力而为：节点刚好断开或超时，下次有新错误再拉
            }
        });
    }

    /// <summary>向节点拉取上次之后的新日志；节点离线或超时返回 false，已有的日志照常可看。</summary>
    public async ValueTask<bool> PullAsync(NodeId node, int limit, string? minLevel, CancellationToken ct)
    {
        LogBuffer buffer = _nodes.GetOrAdd(node, static _ => new LogBuffer());
        long after;
        lock (buffer.Gate)
        {
            if (buffer.Pulling)
            {
                return true; // 已经有一次拉取在进行，它的结果同样会进缓冲区
            }

            buffer.Pulling = true;
            after = buffer.LastFetchedId;
        }

        try
        {
            using var timeout = CancellationTokenSource.CreateLinkedTokenSource(ct);
            timeout.CancelAfter(TimeSpan.FromSeconds(5));
            Result<LogsFetchResult> result = await gateway.FetchLogsAsync(node, new LogsFetchParams { AfterId = after, Limit = Math.Clamp(limit, 1, PullLimit), MinLevel = minLevel }, timeout.Token);
            if (!result.TryGet(out LogsFetchResult? page, out _))
            {
                return false;
            }

            Append(buffer, after, page);
            return true;
        }
        catch (OperationCanceledException) when (!ct.IsCancellationRequested)
        {
            return false;
        }
        finally
        {
            lock (buffer.Gate)
            {
                buffer.Pulling = false;
            }
        }
    }

    public NodeRuntimeLogSnapshot List(NodeId node, int limit)
    {
        if (!_nodes.TryGetValue(node, out LogBuffer? buffer))
        {
            return new NodeRuntimeLogSnapshot([], 0);
        }

        lock (buffer.Gate)
        {
            return new NodeRuntimeLogSnapshot([.. buffer.Items.Reverse().Take(Math.Clamp(limit, 1, 200))], buffer.Dropped);
        }
    }

    private void Append(LogBuffer buffer, long after, LogsFetchResult page)
    {
        long now = time.GetUtcNow().ToUnixTimeMilliseconds();
        lock (buffer.Gate)
        {
            if (page.LastId < after)
            {
                // 节点重启过，编号从头开始：旧的编号不再有意义
                buffer.LastFetchedId = 0;
                after = 0;
            }

            long expected = after + 1;
            foreach (LogEntryDto entry in page.Items)
            {
                if (entry.Id <= buffer.LastFetchedId)
                {
                    continue;
                }

                if (entry.Id > expected && buffer.LastFetchedId > 0)
                {
                    buffer.Dropped += entry.Id - expected; // 中间的几条在节点上已经被环挤掉了
                }

                expected = entry.Id + 1;
                long at = entry.AtUtcMs < now - 86_400_000 || entry.AtUtcMs > now + 86_400_000 ? now : entry.AtUtcMs;
                if (buffer.Items.Count == CapacityPerNode)
                {
                    buffer.Items.Dequeue();
                    buffer.Dropped++;
                }

                buffer.Items.Enqueue(new NodeRuntimeLog(
                    entry.Id,
                    at,
                    entry.Level is "info" or "warn" or "error" ? entry.Level : "info",
                    Truncate(entry.Message, 384),
                    SafeFields(entry.Fields)));
                buffer.LastFetchedId = entry.Id;
            }

            if (page.Items.Count == 0 && page.LastId > buffer.LastFetchedId)
            {
                buffer.LastFetchedId = page.LastId; // 没有符合级别的新日志：下次从这里接着拉，不用重复扫
            }
        }
    }

    private static string Truncate(string value, int maxLength) => value.Length <= maxLength ? value : value[..maxLength];

    private static Dictionary<string, string> SafeFields(IReadOnlyDictionary<string, string>? fields)
    {
        var safe = new Dictionary<string, string>(StringComparer.Ordinal);
        if (fields is null)
        {
            return safe;
        }

        foreach ((string key, string value) in fields.Take(20))
        {
            string lower = key.ToLowerInvariant();
            bool sensitive = lower.Contains("token", StringComparison.Ordinal) || lower.Contains("secret", StringComparison.Ordinal) || lower.Contains("password", StringComparison.Ordinal)
                || lower.Contains("private", StringComparison.Ordinal) || lower.Contains("signature", StringComparison.Ordinal) || lower.Contains("authorization", StringComparison.Ordinal)
                || lower.Contains("cookie", StringComparison.Ordinal) || lower == "mac";
            safe[Truncate(key, 64)] = sensitive ? "[redacted]" : Truncate(value, 128);
        }

        return safe;
    }

    private sealed class LogBuffer
    {
        public object Gate { get; } = new();

        public Queue<NodeRuntimeLog> Items { get; } = new();

        public long LastFetchedId { get; set; }

        public long Dropped { get; set; }

        public long LastAutoPullMs { get; set; }

        public bool Pulling { get; set; }
    }
}
