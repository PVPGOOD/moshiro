using System.Collections.Concurrent;
using MoShiro.Protocol;

namespace MoShiro.Agent;

/// <summary>
/// 自适应探测频率的状态变化，等着随下一次心跳上报给 Backend（Backend 存成事件，用于事后审计）。
/// 和普通日志分开存：日志环形缓冲几分钟到几小时就会被覆盖，而这里的变化要能在几天后回看。有界，满了丢最旧的。
/// </summary>
public sealed class RateChangeLog
{
    public const int Capacity = 512;

    private readonly ConcurrentQueue<RateChange> _queue = new();

    public void Add(RateChange change)
    {
        _queue.Enqueue(change);
        while (_queue.Count > Capacity && _queue.TryDequeue(out _))
        {
        }
    }

    /// <summary>取走最多 <paramref name="max"/> 条（最旧的在前）；没有返回 null，心跳里就不带这个字段。</summary>
    public List<RateChange>? Take(int max)
    {
        List<RateChange>? taken = null;
        while ((taken?.Count ?? 0) < max)
        {
            if (!_queue.TryDequeue(out RateChange? change))
            {
                break;
            }

            (taken ??= []).Add(change);
        }

        return taken;
    }
}
