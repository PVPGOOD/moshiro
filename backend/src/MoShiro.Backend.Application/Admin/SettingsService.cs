using System.Globalization;
using System.Text.Json;
using Fleet.Core;

namespace MoShiro.Backend.Application;

public sealed record SettingSpec(string Key, string Type, string Default, long Min, long Max, string Description);

public sealed record SettingView(string Key, string Type, string Value, string Default, string Description);

/// <summary>站点设置与保留期：键是固定的一组，值经过类型和范围校验。</summary>
public sealed class SettingsService
{
    public const string SitePublic = "site.public";
    public const string SiteShowBuild = "site.show_build";
    public const string AutoLink = "fleet.auto_link";
    public const string RestartEnabled = "fleet.restart_enabled";
    public const string RestartHour = "fleet.restart_hour";
    public const string RestartMinute = "fleet.restart_minute";
    public const string RestartOffsetMinutes = "fleet.restart_utc_offset_minutes";
    public const string RawDays = "retention.raw_days";
    public const string TestRawDays = "retention.test_raw_days";
    public const string Metric10sHours = "retention.metric_10s_hours";
    public const string Metric1mDays = "retention.metric_1m_days";
    public const string Metric5mDays = "retention.metric_5m_days";
    public const string EventDays = "retention.events_days";
    public const string HostDays = "retention.host_days";

    private static readonly TimeSpan s_cacheTtl = TimeSpan.FromSeconds(5);

    private readonly ISettingsStore _store;
    private readonly BackendOptions _options;
    private readonly TimeProvider _time;
    private long _sitePublicAtMs;
    private bool _sitePublic;

    public SettingsService(ISettingsStore store, BackendOptions options, TimeProvider time)
    {
        _store = store;
        _options = options;
        _time = time;
    }

    public IReadOnlyList<SettingSpec> Specs => Known(_options);

    private static IReadOnlyList<SettingSpec> Known(BackendOptions o) =>
    [
        new(SitePublic, "bool", "false", 0, 1, "Whether anonymous visitors can read the public API."),
        new(SiteShowBuild, "bool", "false", 0, 1, "Whether the public pages show the versions, tags and build times of the backend and the agents."),
        new(AutoLink, "bool", "true", 0, 1, "Whether every node that does not listen connects to every listening node automatically; when off, only the links chosen by hand are connected. Links between listening nodes are always manual."),
        new(RestartEnabled, "bool", "true", 0, 1, "Whether agents restart themselves once a day (they exit in order and the service manager starts them again); a local restart_at on the node wins."),
        new(RestartHour, "int", "4", 0, 23, "Hour of the daily restart, in the time zone below."),
        new(RestartMinute, "int", "30", 0, 59, "Minute of the daily restart."),
        new(RestartOffsetMinutes, "int", "480", -840, 840, "Time zone of the daily restart as minutes east of UTC (480 = Beijing)."),
        new(RawDays, "int", o.RawRetentionDays.ToString(CultureInfo.InvariantCulture), 1, 365, "Days to keep raw chunks of continuous tasks."),
        new(TestRawDays, "int", o.TestRawRetentionDays.ToString(CultureInfo.InvariantCulture), 1, 365, "Days to keep raw chunks of on-demand tests."),
        new(Metric10sHours, "int", o.Metric10sRetentionHours.ToString(CultureInfo.InvariantCulture), 1, 720, "Hours to keep the 10 s metric layer."),
        new(Metric1mDays, "int", o.Metric1mRetentionDays.ToString(CultureInfo.InvariantCulture), 1, 365, "Days to keep the 1 min metric layer."),
        new(Metric5mDays, "int", o.Metric5mRetentionDays.ToString(CultureInfo.InvariantCulture), 1, 3650, "Days to keep the 5 min metric layer."),
        new(EventDays, "int", o.EventRetentionDays.ToString(CultureInfo.InvariantCulture), 1, 3650, "Days to keep events."),
        new(HostDays, "int", o.HostRetentionDays.ToString(CultureInfo.InvariantCulture), 1, 365, "Days to keep the per-minute host resource samples."),
    ];

    public async ValueTask<IReadOnlyList<SettingView>> ListAsync(CancellationToken ct)
    {
        IReadOnlyDictionary<string, string> stored = await _store.GetAllAsync(ct);
        return [.. Specs.Select(s => new SettingView(s.Key, s.Type, stored.GetValueOrDefault(s.Key) ?? s.Default, s.Default, s.Description))];
    }

    public async ValueTask<Result<IReadOnlyList<SettingView>>> PatchAsync(IReadOnlyDictionary<string, JsonElement> changes, CancellationToken ct)
    {
        var errors = new Dictionary<string, string>();
        var accepted = new Dictionary<string, string>();
        foreach ((string key, JsonElement value) in changes)
        {
            SettingSpec? spec = Specs.FirstOrDefault(s => s.Key == key);
            if (spec is null)
            {
                errors[key] = "is not a known setting";
            }
            else if (spec.Type == "bool")
            {
                if (value.ValueKind is JsonValueKind.True or JsonValueKind.False)
                {
                    accepted[key] = value.GetBoolean() ? "true" : "false";
                }
                else
                {
                    errors[key] = "must be a boolean";
                }
            }
            else if (value.ValueKind == JsonValueKind.Number && value.TryGetInt64(out long n) && n >= spec.Min && n <= spec.Max)
            {
                accepted[key] = n.ToString(CultureInfo.InvariantCulture);
            }
            else
            {
                errors[key] = $"must be an integer between {spec.Min} and {spec.Max}";
            }
        }

        if (errors.Count > 0)
        {
            return ValidationError.Fail<IReadOnlyList<SettingView>>(errors);
        }

        foreach ((string key, string value) in accepted)
        {
            await _store.SetAsync(key, value, ct);
        }

        Interlocked.Exchange(ref _sitePublicAtMs, 0);
        return Result<IReadOnlyList<SettingView>>.Ok(await ListAsync(ct));
    }

    public async ValueTask<bool> IsSitePublicAsync(CancellationToken ct)
    {
        long now = _time.GetUtcNow().ToUnixTimeMilliseconds();
        if (now - Interlocked.Read(ref _sitePublicAtMs) < (long)s_cacheTtl.TotalMilliseconds)
        {
            return _sitePublic;
        }

        _sitePublic = await _store.GetAsync(SitePublic, ct) == "true";
        Interlocked.Exchange(ref _sitePublicAtMs, now);
        return _sitePublic;
    }

    /// <summary>访客能不能看到版本、tag 和构建时间（站点公开之后的另一道开关，默认关）。</summary>
    public async ValueTask<bool> IsShowBuildAsync(CancellationToken ct) => await _store.GetAsync(SiteShowBuild, ct) == "true";

    public async ValueTask<bool> GetBoolAsync(string key, CancellationToken ct)
    {
        SettingSpec spec = Specs.First(s => s.Key == key);
        return (await _store.GetAsync(key, ct) ?? spec.Default) == "true";
    }

    public async ValueTask<int> GetIntAsync(string key, CancellationToken ct)
    {
        SettingSpec spec = Specs.First(s => s.Key == key);
        string? stored = await _store.GetAsync(key, ct);
        return int.TryParse(stored, NumberStyles.None, CultureInfo.InvariantCulture, out int value) ? value : int.Parse(spec.Default, CultureInfo.InvariantCulture);
    }
}
