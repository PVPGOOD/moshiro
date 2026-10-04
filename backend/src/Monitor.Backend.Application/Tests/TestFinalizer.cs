using Fleet.Core;
using Microsoft.Extensions.Hosting;
using Microsoft.Extensions.Logging;
using Monitor.Backend.Analysis;
using Monitor.Protocol;

namespace Monitor.Backend.Application;

/// <summary>
/// 后台任务：给已成功结束的测试算结果（所有阶段的块到达之后，或结束一分钟后以现有的块为准），
/// 并把长时间没有汇报的测试标记为失败。
/// </summary>
public sealed partial class TestFinalizer : BackgroundService
{
    private static readonly TimeSpan s_poll = TimeSpan.FromSeconds(10);
    private static readonly TimeSpan s_chunkWait = TimeSpan.FromSeconds(60);
    private static readonly TimeSpan s_stale = TimeSpan.FromMinutes(10);

    private readonly ITestStore _tests;
    private readonly IRawStore _raw;
    private readonly LiveHub _live;
    private readonly TimeProvider _time;
    private readonly ILogger<TestFinalizer> _logger;

    public TestFinalizer(ITestStore tests, IRawStore raw, LiveHub live, TimeProvider time, ILogger<TestFinalizer> logger)
    {
        _tests = tests;
        _raw = raw;
        _live = live;
        _time = time;
        _logger = logger;
    }

    protected override async Task ExecuteAsync(CancellationToken stoppingToken)
    {
        while (!stoppingToken.IsCancellationRequested)
        {
            try
            {
                await RunOnceAsync(stoppingToken);
                await Task.Delay(s_poll, _time, stoppingToken);
            }
            catch (OperationCanceledException) when (stoppingToken.IsCancellationRequested)
            {
                return;
            }
            catch (Exception ex)
            {
                // 后台循环不能因为一次失败而退出
                LogFailed(ex);
                await Task.Delay(s_poll, _time, stoppingToken);
            }
        }
    }

    /// <summary>执行一轮（也供测试直接调用）。</summary>
    public async Task RunOnceAsync(CancellationToken ct)
    {
        long now = _time.GetUtcNow().ToUnixTimeMilliseconds();
        await _tests.FailStaleAsync(now - (long)s_stale.TotalMilliseconds, "test_timeout", now, ct);

        foreach (TestRecord test in await _tests.ListNeedingResultAsync(20, ct))
        {
            IReadOnlyList<RawChunkMeta> metas = await _raw.FindAsync(new RawQuery(TestId: test.Id, Limit: 1000), ct);
            int phases = metas.Where(m => m.Phase is not null).Select(m => m.Phase).Distinct().Count();
            bool waited = test.FinishedAtMs is { } finished && now - finished >= (long)s_chunkWait.TotalMilliseconds;
            if (metas.Count == 0 ? !waited : phases < test.PhaseCount && !waited)
            {
                continue;
            }

            var chunks = new List<RawChunk>(metas.Count);
            foreach (RawChunkMeta meta in metas)
            {
                byte[]? bytes = await _raw.ReadAsync(meta, ct);
                if (bytes is not null && RawChunkCodec.Decode(bytes).TryGet(out RawChunk? chunk, out _))
                {
                    chunks.Add(chunk);
                }
            }

            TestResult result = TestEvaluator.Evaluate(test.Plan, chunks);
            if (chunks.Count < test.PhaseCount)
            {
                result.Caveats.Add("partial_data");
            }

            await _tests.SaveResultAsync(TestService.ToRecord(test.Id, result), ct);
            _live.Publish(new TestSignal(test.Id));
        }
    }

    [LoggerMessage(Level = LogLevel.Error, Message = "test finalizer iteration failed")]
    private partial void LogFailed(Exception exception);
}
