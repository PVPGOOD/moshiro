using MoShiro.Backend;

WebApplication app = BackendHost.Build(args);
// 启动时打一行构建信息：版本、tag、提交、构建时间（和 Agent、Probe 启动时打的是同一组）
if (app.Logger.IsEnabled(LogLevel.Information))
{
    app.Logger.LogInformation("moshiro backend starting: version {BuildInfo}", MoShiro.Protocol.BuildInfo.Summary);
}

await app.RunAsync();
