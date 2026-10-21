namespace MoShiro.Backend.Application;

/// <summary>某一时刻的「线路」开关：自动连接的总开关，加上每一对（拨号方，监听方）的手动设置。</summary>
public sealed class LinkSnapshot
{
    private readonly Dictionary<(string Dialer, string Listener), bool> _overrides;

    public LinkSnapshot(bool auto, Dictionary<(string Dialer, string Listener), bool> overrides)
    {
        Auto = auto;
        _overrides = overrides;
    }

    /// <summary>自动连接：开着时，每一对节点自动连成一条线路；关着时，只有手动开启的才连。</summary>
    public bool Auto { get; }

    /// <summary>手动设置：<c>true</c> 强制连、<c>false</c> 强制不连、<c>null</c> 没设置（跟随自动连接）。只看这一个方向。</summary>
    public bool? OverrideOf(string dialerId, string listenerId) => _overrides.TryGetValue((dialerId, listenerId), out bool value) ? value : null;

    /// <summary>这一对节点（不分方向）的手动设置：当前方向有设置就用它，否则看反方向。</summary>
    public bool? PairOverride(string dialerId, string listenerId) => OverrideOf(dialerId, listenerId) ?? OverrideOf(listenerId, dialerId);

    /// <summary>
    /// 自动连接时这一对由谁拨：只有一方监听，就由不监听的一方拨；两方都监听，由 id 较小的一方拨。
    /// 一对节点只有一条线路、一个连接、一份 RTT；上下行都在这条连接上测，不再各拨一次。
    /// </summary>
    public static bool IsDefaultDialer(AgentRecord dialer, AgentRecord listener) =>
        listener.Listens && (!dialer.Listens || string.CompareOrdinal(dialer.Id.Value, listener.Id.Value) < 0);

    /// <summary>
    /// 这一对最终连不连、是不是由这个方向拨：手动设置优先（<c>true</c> 的方向就是拨号方，两个方向都设了 <c>true</c> 时按默认方向），
    /// 对端不监听时反方向拨不了；有 <c>false</c> 就整对不连；没有设置就看自动连接和默认方向。
    /// </summary>
    public bool IsLinked(AgentRecord dialer, AgentRecord listener)
    {
        if (dialer.Id == listener.Id || !listener.Listens)
        {
            return false;
        }

        bool? forward = OverrideOf(dialer.Id.Value, listener.Id.Value);
        bool? reverse = OverrideOf(listener.Id.Value, dialer.Id.Value);
        if (forward == true)
        {
            return reverse != true || !dialer.Listens || IsDefaultDialer(dialer, listener);
        }

        if (reverse == true && dialer.Listens)
        {
            return false;
        }

        if (forward == false || reverse == false)
        {
            return false;
        }

        return Auto && IsDefaultDialer(dialer, listener);
    }
}

/// <summary>
/// 哪些（拨号方，监听方）要连成线路。由面板决定、拨号方主动拨出：每一对节点只有一条线路，自动连接开着时都连（谁拨见 <see cref="LinkSnapshot.IsDefaultDialer"/>），
/// 关着时只连手动选中的；每一对还可以手动强制开或关，并且用 <c>true</c> 选定由哪一方拨。手动设置存在设置表里（<c>link.&lt;拨号方&gt;.&lt;监听方&gt;</c>，值 1 或 0，空表示没设置），一对节点最多保留一条。
/// 判断结果分别用在拨号方的拨号目标、监听方允许的拨号方（<c>peers</c>）和线路目录里；改动之后要调用 <see cref="AgentService.AfterAgentSetChangedAsync"/> 重新下发。
/// </summary>
public sealed class LinkService
{
    private const string Prefix = "link.";

    private readonly ISettingsStore _settings;

    public LinkService(ISettingsStore settings)
    {
        _settings = settings;
    }

    public async ValueTask<LinkSnapshot> SnapshotAsync(CancellationToken ct)
    {
        IReadOnlyDictionary<string, string> all = await _settings.GetAllAsync(ct);
        var overrides = new Dictionary<(string, string), bool>();
        foreach ((string key, string value) in all)
        {
            string[] parts = key.Split('.');
            if (parts.Length == 3 && parts[0] + "." == Prefix && value is "1" or "0")
            {
                overrides[(parts[1], parts[2])] = value == "1";
            }
        }

        return new LinkSnapshot(all.GetValueOrDefault(SettingsService.AutoLink) != "false", overrides);
    }

    /// <summary>手动设置一对线路：<c>true</c> 强制连并由 <paramref name="dialerId"/> 拨、<c>false</c> 强制不连、<c>null</c> 取消手动设置。反方向的旧设置同时清掉。</summary>
    public async ValueTask SetAsync(string dialerId, string listenerId, bool? enabled, CancellationToken ct)
    {
        await _settings.SetAsync($"{Prefix}{listenerId}.{dialerId}", "", ct);
        await _settings.SetAsync($"{Prefix}{dialerId}.{listenerId}", enabled is null ? "" : enabled.Value ? "1" : "0", ct);
    }

    /// <summary>节点被删除：清掉所有涉及它的手动设置。</summary>
    public async ValueTask ForgetNodeAsync(string nodeId, CancellationToken ct)
    {
        foreach (string key in (await _settings.GetAllAsync(ct)).Keys.Where(k => k.StartsWith(Prefix, StringComparison.Ordinal) && k.Split('.').Skip(1).Contains(nodeId)))
        {
            await _settings.SetAsync(key, "", ct);
        }
    }
}
