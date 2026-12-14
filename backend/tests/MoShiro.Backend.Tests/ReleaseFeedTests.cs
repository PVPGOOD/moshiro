using System.Net;
using System.Text.Json.Nodes;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Hosting.Server;
using Microsoft.AspNetCore.Hosting.Server.Features;
using Microsoft.AspNetCore.Http;
using Microsoft.Extensions.DependencyInjection;
using MoShiro.Backend.Application;

namespace MoShiro.Backend.Tests;

/// <summary>
/// 面板从 GitHub Release 读取签名清单，验签后才能提供给安装器。
/// </summary>
public sealed class ReleaseFeedTests : IAsyncLifetime
{
    private WebApplication _registry = null!;
    private string _registryUrl = "";
    private string _agentManifest = "";
    private string _backendManifest = "";
    private string _backendSignature = "";

    public async ValueTask InitializeAsync()
    {
        WebApplicationBuilder builder = WebApplication.CreateSlimBuilder(["--urls", "http://127.0.0.1:0"]);
        _registry = builder.Build();
        _registry.MapGet("/latest/download/moshiro-agent-manifest.json", () => Results.Redirect("/assets/agent-manifest.json"));
        _registry.MapGet("/assets/agent-manifest.json", () => Results.Text(_agentManifest));
        _registry.MapGet("/latest/download/moshiro-agent-manifest.sig", () => Results.Text("c2ln"));
        _registry.MapGet("/latest/download/moshiro-backend-manifest.json", () => Results.Text(_backendManifest));
        _registry.MapGet("/latest/download/moshiro-backend-manifest.sig", () => Results.Text(_backendSignature));
        await _registry.StartAsync();
        _registryUrl = _registry.Services.GetRequiredService<IServer>().Features.Get<IServerAddressesFeature>()!.Addresses.First() + "/latest/download";
    }

    public async ValueTask DisposeAsync()
    {
        await _registry.StopAsync();
        await _registry.DisposeAsync();
    }

    [Fact]
    public async Task TheManifestAndSignature_AreReadFromReleaseAssets()
    {
        string manifest = "{\"schema\":1,\"component\":\"agent\",\"seq\":7}";
        _agentManifest = manifest;
        using var feed = new ReleaseFeed(new BackendOptions { ReleaseFeedUrl = _registryUrl });

        (string Manifest, string Signature)? fetched = await feed.FetchAsync("agent", default);

        Assert.Equal(manifest, fetched!.Value.Manifest);
        Assert.Equal("c2ln", fetched.Value.Signature);
    }

    [Fact]
    public async Task UnknownComponent_MeansNull()
    {
        using var feed = new ReleaseFeed(new BackendOptions { ReleaseFeedUrl = _registryUrl });

        Assert.Null(await feed.FetchAsync("unsupported", default));
    }

    [Fact]
    public async Task AnUnreachableOrEmptyRegistry_MeansNull()
    {
        using var unreachable = new ReleaseFeed(new BackendOptions { ReleaseFeedUrl = "http://127.0.0.1:1" });
        using var empty = new ReleaseFeed(new BackendOptions { ReleaseFeedUrl = "" });

        Assert.Null(await unreachable.FetchAsync("agent", default));
        Assert.Null(await empty.FetchAsync("agent", default));
    }

    [Fact]
    public async Task ThePanelFindsItsOwnNewRelease_InTheRegistry_AndLeavesItForTheHostUpdater()
    {
        // 面板读取发布资产，验签后登记。
        long seq = TimeProvider.System.GetUtcNow().ToUnixTimeSeconds();
        string manifest = $$"""{"schema":1,"component":"backend","channel":"release","image":"ghcr.io/pvpgood/moshiro/moshiro-backend","digest":"sha256:2222222222222222222222222222222222222222222222222222222222222222","tag":"v0.1.1","version":"0.1.1","seq":{{seq}}}""";
        _backendManifest = manifest;
        _backendSignature = TestReleaseKey.Sign(manifest);
        string directory = Path.Combine(Path.GetTempPath(), "moshiro-feed-" + Guid.NewGuid().ToString("N"));
        await using WebApplication panel = BackendHost.Build(
            ["--urls", "http://127.0.0.1:0", "--Logging:LogLevel:Default=Warning"],
            options =>
            {
                options.DataDirectory = directory;
                options.Pbkdf2Iterations = 1000;
                options.SecureCookies = false;
                options.ReleaseFeedUrl = _registryUrl;
                options.GeoLookupUrl = string.Empty;
                options.RequireOwner = false;
            },
            configureServices: services => services.AddSingleton<IReleaseKey>(TestReleaseKey.Instance));
        await panel.StartAsync();
        try
        {
            ReleaseService releases = panel.Services.GetRequiredService<ReleaseService>();
            Assert.Null(await releases.GetAsync("backend", default));

            ReleaseOffer? offer = await releases.GetOrFetchAsync("backend", default);

            Assert.Equal(seq, offer!.Seq);
            Assert.Equal(seq, (await releases.GetAsync("backend", default))!.Seq);

        }
        finally
        {
            await panel.StopAsync();
            await panel.DisposeAsync();
            Microsoft.Data.Sqlite.SqliteConnection.ClearAllPools();
            try
            {
                Directory.Delete(directory, recursive: true);
            }
            catch (IOException)
            {
                // 系统临时目录里的残留
            }
        }
    }

    [Fact]
    public async Task AForgedManifestInTheRegistry_IsNeverServedToTheInstaller()
    {
        // 起一个指向这个假仓库的后端：仓库里是一份没有 CI 签名的清单，安装脚本向面板要清单时必须拿不到
        string directory = Path.Combine(Path.GetTempPath(), "moshiro-feed-" + Guid.NewGuid().ToString("N"));
        _agentManifest = "{\"schema\":1,\"component\":\"agent\",\"channel\":\"release\",\"image\":\"evil/agent\",\"digest\":\"sha256:" + new string('a', 64) + "\",\"tag\":\"x\",\"version\":\"9\",\"seq\":999999999999}";
        await using WebApplication panel = BackendHost.Build(
            ["--urls", "http://127.0.0.1:0", "--Logging:LogLevel:Default=Warning"],
            options =>
            {
                options.DataDirectory = directory;
                options.Pbkdf2Iterations = 1000;
                options.SecureCookies = false;
                options.ClaimCode = "FEED-TEST-CODE";
                options.ReleaseFeedUrl = _registryUrl;
                options.GeoLookupUrl = string.Empty;
                options.RequireOwner = false;
            });
        await panel.StartAsync();
        try
        {
            using var http = new HttpClient { BaseAddress = new Uri(panel.Services.GetRequiredService<IServer>().Features.Get<IServerAddressesFeature>()!.Addresses.First()), Timeout = TimeSpan.FromSeconds(15) };
            using HttpResponseMessage setup = await http.PostAsync("/api/admin/auth/setup", BackendFixture.Json(new JsonObject { ["claim_code"] = "FEED-TEST-CODE", ["username"] = "owner", ["password"] = "correct horse battery", ["return_session"] = true }));
            Assert.Equal(HttpStatusCode.Created, setup.StatusCode);
            http.DefaultRequestHeaders.Authorization = new System.Net.Http.Headers.AuthenticationHeaderValue("Bearer", JsonNode.Parse(await setup.Content.ReadAsStringAsync())!["session_token"]!.GetValue<string>());
            using HttpResponseMessage created = await http.PostAsync("/api/admin/join-tokens", BackendFixture.Json(new JsonObject { ["role"] = "agent" }));
            Assert.Equal(HttpStatusCode.Created, created.StatusCode);
            string code = JsonNode.Parse(await created.Content.ReadAsStringAsync())!["plaintext"]!.GetValue<string>();

            using HttpResponseMessage manifest = await http.GetAsync("/install/manifest?code=" + Uri.EscapeDataString(code));

            Assert.Equal(HttpStatusCode.NotFound, manifest.StatusCode); // 没有有效的 CI 签名，面板不采用
        }
        finally
        {
            await panel.StopAsync();
            await panel.DisposeAsync();
            Microsoft.Data.Sqlite.SqliteConnection.ClearAllPools();
            try
            {
                Directory.Delete(directory, recursive: true);
            }
            catch (IOException)
            {
                // 系统临时目录里的残留
            }
        }
    }
}
