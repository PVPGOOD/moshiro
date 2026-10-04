using System.Collections.Concurrent;
using Fleet.Core;
using Monitor.Backend.Application;
using Monitor.Protocol;

namespace Monitor.Backend.Api;

internal enum LiveTopicKind
{
    Nodes,
    Hosts,
    Overview,
    Series,
    Test,
}

/// <summary>
/// 订阅主题：<c>nodes</c>、<c>hosts</c>（Agent 主机资源占用的实时推送）、<c>overview:{range}:{preset}</c>、<c>series:{line_id}:{step}:{preset}</c>（步长 ≤ 1m）、<c>test:{test_id}</c>。
/// preset 可以是逗号分隔的多个分组，所以不含冒号的片段会并入前一个主题的 preset。
/// </summary>
internal sealed record LiveTopic(LiveTopicKind Kind, string Raw, string? Range, long StepMs, string? Preset, string? Line, TestId? Test)
{
    public static Result<IReadOnlyList<LiveTopic>> ParseAll(IEnumerable<string> values, int maxTopics)
    {
        var tokens = new List<string>();
        foreach (string value in values)
        {
            foreach (string token in value.Split(',', StringSplitOptions.RemoveEmptyEntries | StringSplitOptions.TrimEntries))
            {
                if (!token.Contains(':', StringComparison.Ordinal) && token is not ("nodes" or "hosts") && tokens.Count > 0
                    && (tokens[^1].StartsWith("overview:", StringComparison.Ordinal) || tokens[^1].StartsWith("series:", StringComparison.Ordinal)))
                {
                    tokens[^1] += "," + token;
                }
                else
                {
                    tokens.Add(token);
                }
            }
        }

        if (tokens.Count == 0)
        {
            return ValidationError.Fail<IReadOnlyList<LiveTopic>>("topics", "at least one topic is required");
        }

        if (tokens.Count > maxTopics)
        {
            return Result<IReadOnlyList<LiveTopic>>.Fail(MonitorErrors.TooManyStreams, $"at most {maxTopics} topics per connection");
        }

        var topics = new List<LiveTopic>();
        foreach (string token in tokens.Distinct(StringComparer.Ordinal))
        {
            Result<LiveTopic> parsed = Parse(token);
            if (!parsed.TryGet(out LiveTopic? topic, out FleetError? error))
            {
                return Result<IReadOnlyList<LiveTopic>>.Fail(error);
            }

            topics.Add(topic);
        }

        return Result<IReadOnlyList<LiveTopic>>.Ok(topics);
    }

    private static Result<LiveTopic> Parse(string token)
    {
        string[] parts = token.Split(':', 4);
        switch (parts[0])
        {
            case "hosts" when parts.Length == 1:
                return Result<LiveTopic>.Ok(new LiveTopic(LiveTopicKind.Hosts, token, null, 0, null, null, null));
            case "nodes" when parts.Length == 1:
                return Result<LiveTopic>.Ok(new LiveTopic(LiveTopicKind.Nodes, token, null, 0, null, null, null));
            case "overview" when parts.Length == 3:
                if (!RangeResolver.TryParseSpan(parts[1], out _))
                {
                    return ValidationError.Fail<LiveTopic>("topics", $"{token}: range must look like 5m, 6h or 7d");
                }

                return Result<LiveTopic>.Ok(new LiveTopic(LiveTopicKind.Overview, token, parts[1], 0, parts[2], null, null));
            case "series" when parts.Length == 4:
                if (!Steps.TryParse(parts[2], out long step) || step > Steps.Minute)
                {
                    return Result<LiveTopic>.Fail(MonitorErrors.InvalidStep, $"{token}: series topics support steps up to 1m; refetch coarser steps over REST");
                }

                return Result<LiveTopic>.Ok(new LiveTopic(LiveTopicKind.Series, token, null, step, parts[3], parts[1], null));
            case "test" when parts.Length == 2:
                return Result<LiveTopic>.Ok(new LiveTopic(LiveTopicKind.Test, token, null, 0, null, null, new TestId(parts[1])));
            default:
                return ValidationError.Fail<LiveTopic>("topics", $"unknown topic {token}");
        }
    }
}

/// <summary>每个客户端最多同时 4 个 SSE 连接。</summary>
public sealed class SseLimiter
{
    private readonly ConcurrentDictionary<string, int> _open = new();
    private readonly BackendOptions _options;

    public SseLimiter(BackendOptions options)
    {
        _options = options;
    }

    public bool TryAcquire(string client)
    {
        while (true)
        {
            int current = _open.GetOrAdd(client, 0);
            if (current >= _options.MaxSsePerClient)
            {
                return false;
            }

            if (_open.TryUpdate(client, current + 1, current))
            {
                return true;
            }
        }
    }

    public void Release(string client)
    {
        while (_open.TryGetValue(client, out int current))
        {
            if (current <= 1 ? _open.TryRemove(new KeyValuePair<string, int>(client, current)) : _open.TryUpdate(client, current - 1, current))
            {
                return;
            }
        }
    }
}
