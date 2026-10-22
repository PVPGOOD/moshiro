using Microsoft.Extensions.Hosting;
using Microsoft.Extensions.Logging;
using MoShiro.Protocol;

namespace MoShiro.Backend.Application;

/// <summary>
/// 自动更新（<see cref="BackendOptions.AutoUpdate"/>，默认关）：每分钟看一眼面板上登记的 Backend 新版本，登记满 <see cref="BackendOptions.AutoUpdateDelayMinutes"/> 分钟之后
/// 替管理员确认。确认走 <see cref="BackendUpdates.ConfirmAsync"/>，所以数据库备份、清单签名、「只更新到登记时的那一版」都和手动更新一样；
/// 更新是有序退出，由 Quadlet 单元（<c>Pull=always</c>、<c>Restart=always</c>）拉起新镜像。
/// </summary>
public sealed partial class BackendAutoUpdater : BackgroundService
{
    private static readonly TimeSpan s_startupDelay = TimeSpan.FromMinutes(2);
    private static readonly TimeSpan s_interval = TimeSpan.FromMinutes(1);

    private readonly BackendUpdates _updates;
    private readonly BackendOptions _options;
    private readonly TimeProvider _time;
    private readonly ILogger<BackendAutoUpdater> _log;

    public BackendAutoUpdater(BackendUpdates updates, BackendOptions options, TimeProvider time, ILogger<BackendAutoUpdater> log)
    {
        _updates = updates;
        _options = options;
        _time = time;
        _log = log;
    }

    protected override async Task ExecuteAsync(CancellationToken stoppingToken)
    {
        if (!_options.AutoUpdate)
        {
            return;
        }

        try
        {
            await Task.Delay(s_startupDelay, _time, stoppingToken);
            using var timer = new PeriodicTimer(s_interval, _time);
            do
            {
                try
                {
                    await RunOnceAsync(stoppingToken);
                }
                catch (Exception ex) when (ex is not OperationCanceledException)
                {
                    Failed(ex);
                }
            }
            while (await timer.WaitForNextTickAsync(stoppingToken));
        }
        catch (OperationCanceledException)
        {
            // 后端正在停止
        }
    }

    /// <summary>检查一次；确认了更新（Backend 即将有序退出）返回 true。</summary>
    public async ValueTask<bool> RunOnceAsync(CancellationToken ct)
    {
        if (!_options.AutoUpdate || !_updates.Enabled)
        {
            return false;
        }

        BackendUpdateView view = await _updates.GetAsync(ct);
        if (view.State != "available" || view.Available is not { } offer)
        {
            return false;
        }

        // 清单的 seq 是发布时间（秒）
        TimeSpan age = _time.GetUtcNow() - DateTimeOffset.FromUnixTimeSeconds(offer.Seq);
        if (age < TimeSpan.FromMinutes(Math.Max(0, _options.AutoUpdateDelayMinutes)))
        {
            return false;
        }

        Fleet.Core.Result<bool> result = await _updates.ConfirmAsync(offer.Seq, ct);
        if (!result.IsSuccess)
        {
            Refused(offer.Tag, result.Error.Message);
            return false;
        }

        AutoConfirmed(offer.Tag, (int)age.TotalMinutes);
        return true;
    }

    [LoggerMessage(Level = LogLevel.Information, Message = "auto update: {Tag} was offered {Minutes} minutes ago, confirming it")]
    private partial void AutoConfirmed(string tag, int minutes);

    [LoggerMessage(Level = LogLevel.Warning, Message = "auto update to {Tag} was not started: {Reason}")]
    private partial void Refused(string tag, string reason);

    [LoggerMessage(Level = LogLevel.Warning, Message = "the auto update check failed")]
    private partial void Failed(Exception exception);
}
