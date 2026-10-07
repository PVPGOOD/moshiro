using Fleet.Core;
using Fleet.Hosting;
using MoShiro.Probe;

TimeProvider time = TimeProvider.System;
INodeLog log = new ConsoleNodeLog(time);

if (PlatformCheck.VerifyCrypto() is { } problem)
{
    log.Error("startup failed", ("err", problem));
    return 1;
}

string configPath = "/etc/moshiro/probe.json";
for (int i = 0; i < args.Length - 1; i++)
{
    if (args[i] == "--config")
    {
        configPath = args[i + 1];
    }
}

ProbeFile file;
RestartController restart;
try
{
    file = NodeConfig.Load(configPath, ProbeConfigContext.Default.ProbeFile);
    restart = new RestartController(RestartSchedule.Resolve(file.RestartAt));
    if (file.ProbeId.Length == 0 || file.PrivateKey.Length == 0 || !Uri.TryCreate(file.Server, UriKind.Absolute, out _))
    {
        throw new InvalidOperationException("probe.json needs probe_id, private_key and server (download it from the panel: Probes → Create)");
    }
}
catch (Exception ex) when (ex is IOException or InvalidDataException or InvalidOperationException or System.Text.Json.JsonException)
{
    log.Error("startup failed", ("err", ex.Message));
    return 1;
}

using var restartScope = restart;
string directory = Path.GetDirectoryName(Path.GetFullPath(configPath))!;
try
{
    using var app = new ProbeApp(file, directory, time, log, restart);
    await ServiceShell.RunAsync(app.RunAsync, log, restart, time);
}
catch (Exception ex) when (ex is FormatException or System.Security.Cryptography.CryptographicException)
{
    log.Error("startup failed", ("err", "private_key is not a valid PKCS#8 key: " + ex.Message));
    return 1;
}

return 0;
