using System.Text;

namespace MoShiro.Backend.Application;

/// <summary>
/// 从 GitHub Release 下载清单和签名。调用方通过发布公钥验证后才登记清单。
/// </summary>
public sealed class ReleaseFeed : IDisposable
{
    private const int MaxBytes = 64 * 1024;

    private readonly BackendOptions _options;
    private readonly HttpClient _http;

    public ReleaseFeed(BackendOptions options)
    {
        _options = options;
        _http = new HttpClient { Timeout = TimeSpan.FromSeconds(10) };
    }

    public void Dispose() => _http.Dispose();

    /// <summary>取不到（仓库不可读、没有这个标签、格式不对）返回 null；不抛异常。</summary>
    public async ValueTask<(string Manifest, string Signature)?> FetchAsync(string component, CancellationToken ct)
    {
        string feed = (_options.ReleaseFeedUrl ?? "").Trim().TrimEnd('/');
        if (feed.Length == 0 || component is not (ReleaseService.AgentComponent or ReleaseService.BackendComponent))
        {
            return null;
        }

        using var timeout = CancellationTokenSource.CreateLinkedTokenSource(ct);
        timeout.CancelAfter(TimeSpan.FromSeconds(10));
        try
        {
            string manifest = await GetAsync($"{feed}/moshiro-{component}-manifest.json", timeout.Token);
            string signature = await GetAsync($"{feed}/moshiro-{component}-manifest.sig", timeout.Token);
            return (manifest, signature);
        }
        catch (Exception ex) when (ex is HttpRequestException or OperationCanceledException or InvalidOperationException or FormatException)
        {
            return null;
        }
    }

    private async Task<string> GetAsync(string url, CancellationToken ct)
    {
        using HttpResponseMessage response = await _http.GetAsync(url, HttpCompletionOption.ResponseHeadersRead, ct);
        response.EnsureSuccessStatusCode();
        if (response.Content.Headers.ContentLength is > MaxBytes)
        {
            throw new InvalidOperationException("the release asset is too large");
        }

        await using Stream stream = await response.Content.ReadAsStreamAsync(ct);
        using var limited = new MemoryStream();
        byte[] buffer = new byte[8192];
        int read;
        while ((read = await stream.ReadAsync(buffer, ct)) > 0)
        {
            limited.Write(buffer, 0, read);
            if (limited.Length > MaxBytes)
            {
                throw new InvalidOperationException("the release asset is too large");
            }
        }

        return Encoding.UTF8.GetString(limited.ToArray());
    }
}
