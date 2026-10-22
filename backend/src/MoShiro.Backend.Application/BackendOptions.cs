namespace MoShiro.Backend.Application;

/// <summary>Backend 的可调参数（保留期等也可以通过 settings 改，这里是默认值与硬上限）。</summary>
public sealed class BackendOptions
{
    /// <summary>数据目录：<c>moshiro.db</c> 与 <c>raw/</c>。</summary>
    public string DataDirectory { get; set; } = "data";

    /// <summary>Backend 更新通道：auto 按镜像的构建 tag 识别 dev/release，Compose 可以显式覆盖。</summary>
    public string UpdateChannel { get; set; } = "auto";

    /// <summary>容器使用的 OCI repository namespace；Compose 默认 moshiro，开发镜像使用 moshiro-dev。</summary>
    public string ImageNamespace { get; set; } = "";

    /// <summary>节点镜像所在的仓库地址（管理端「添加 Agent」生成的容器命令用它拼镜像名）。</summary>
    public string NodeImageRegistry { get; set; } = "registry.oeo.one";

    /// <summary>
    /// 更新方式：<c>restart</c>（环境变量 <c>MOSHIRO_UPDATE=restart</c>，Quadlet 模板里写好了）表示管理员确认之后 Backend 有序退出，外面的服务管理器拉最新镜像再启动，和 Agent 一样；
    /// 留空就不能从管理端更新（别的部署方式退出之后不会重新拉取）。
    /// </summary>
    public string? UpdateMode { get; set; } = Environment.GetEnvironmentVariable("MOSHIRO_UPDATE");

    /// <summary>
    /// 自动更新（环境变量 <c>MoShiro__AutoUpdate=true</c>）：新版本登记之后过了 <see cref="AutoUpdateDelayMinutes"/> 分钟自动确认，和管理员点「更新并重启」是同一条路径
    /// （先备份数据库，备份失败就不更新）。默认关：Backend 重启会让所有节点断一两分钟。同样需要 <see cref="UpdateMode"/> 是 <c>restart</c>。
    /// </summary>
    public bool AutoUpdate { get; set; }

    /// <summary>新版本登记之后等多久再自动更新（分钟）：连着推几次的时候只更新到最后一版，也给 CI 里同时发布的 Agent 版本留出时间。</summary>
    public int AutoUpdateDelayMinutes { get; set; } = 10;

    /// <summary>
    /// 每个 Agent 都必须有属主（passkey）：创建加入码时必须已经建立信任根，并且至少选一把操作员集合里的 passkey 作为属主。
    /// 属主是节点敏感内容（extension 会话、加密数据）绑定的人，装上时固定在节点本地，面板改不了。默认开；没有信任根的老部署才需要关掉。
    /// </summary>
    public bool RequireOwner { get; set; } = true;

    /// <summary>面板的对外地址（用于生成安装命令）。</summary>
    public string? PublicUrl { get; set; }

    public int Pbkdf2Iterations { get; set; } = 600_000;

    /// <summary>WebAuthn 的依赖方域名；缺省取 <see cref="PublicUrl"/> 的主机，没有就取请求的主机。passkey 绑定在这个域名上，改了会让已注册的 passkey 失效。</summary>
    public string? WebAuthnRpId { get; set; }

    /// <summary>允许的来源（逗号分隔，如 <c>https://panel.example.com</c>）；缺省是 <see cref="PublicUrl"/> 的来源，没有就取请求自己的来源。</summary>
    public string? WebAuthnOrigins { get; set; }

    /// <summary>会话 Cookie 带 Secure 标记（只提供 HTTPS）。本机用 HTTP 调试时才关闭。</summary>
    public bool SecureCookies { get; set; } = true;

    /// <summary>
    /// 允许跨域调用 API 的前端来源，逗号分隔（如 <c>http://localhost:5173,https://panel.example.com</c>，或 <c>*</c>）；空 = 不允许，只有同源。
    /// 跨域只支持 Bearer 令牌（不带 Cookie），所以不影响会话的安全。
    /// </summary>
    public string? CorsOrigins { get; set; }

    /// <summary>
    /// 可信的反向代理（逗号分隔的 IP 或 CIDR，如 <c>127.0.0.1,172.16.0.0/12</c>）。只有从这些地址连进来的请求，才采信
    /// <see cref="TrustedProxyHeader"/> 里的客户端地址（用于登录限流、审计和 SSE 限制）；空 = 不信任任何转发头，用套接字地址。
    /// </summary>
    public string? TrustedProxies { get; set; }

    /// <summary>携带客户端地址的头，缺省 <c>X-Forwarded-For</c>（Cloudflare 单独的 <c>CF-Connecting-IP</c> 也可以填这里）。</summary>
    public string? TrustedProxyHeader { get; set; }

    public TimeSpan SessionLifetime { get; set; } = TimeSpan.FromHours(12);

    public int LoginAttemptsPerMinute { get; set; } = 10;

    /// <summary>Agent 至少要是哪个版本才能连上（如 <c>0.4.2-dev.80</c>）；空 = 不要求。低于它的 Agent 握手时被拒绝，5 秒后重试（它可能正在更新）。环境变量 <c>MoShiro__MinAgentVersion</c>。</summary>
    public string? MinAgentVersion { get; set; }

    public int RawRetentionDays { get; set; } = 30;

    public int TestRawRetentionDays { get; set; } = 90;

    public int Metric10sRetentionHours { get; set; } = 48;

    public int Metric1mRetentionDays { get; set; } = 30;

    public int Metric5mRetentionDays { get; set; } = 365;

    public int EventRetentionDays { get; set; } = 365;

    public int HostRetentionDays { get; set; } = 7;

    /// <summary>分钟窗口在结束之后再等一会儿，让迟到的块先到。</summary>
    public TimeSpan WindowGrace { get; set; } = TimeSpan.FromSeconds(60);

    public TimeSpan AnalysisPollInterval { get; set; } = TimeSpan.FromSeconds(5);

    public TimeSpan QueryTimeout { get; set; } = TimeSpan.FromSeconds(10);

    public int MaxSsePerClient { get; set; } = 4;

    public int MaxSseTopics { get; set; } = 32;

    public int MaxPointsPerSeries { get; set; } = 2000;

    public int MaxMetricsPerQuery { get; set; } = 32;

    public int MaxCompareAgents { get; set; } = 20;

    /// <summary>
    /// 测试方案里「固定时长」阶段（没有 <c>duration_s</c> 参数的，例如 connect、hold）的缩放比例，缺省 1。
    /// 只给自动化测试用：端到端测试里把 30 秒的阶段缩短，不用真等。
    /// </summary>
    public double PhaseDurationScale { get; set; } = 1.0;

    /// <summary>
    /// IP 归属查询服务的地址（`GET {地址}/lookup?ip=…`）：Backend 用 拨号方、Agent 的来源地址查一次国家和运营商，
    /// 只留下国家代码和运营商名，IP 不对外。留空 = 不查。服务的使用条款（公益、不能商用、保留署名）由部署的人自己遵守。
    /// </summary>
    public string? GeoLookupUrl { get; set; } = "https://ip.007995.xyz";

    /// <summary>
    /// 首次认领的认领码（可选）：面板里还没有任何用户时，第一个管理员由部署的人自己在页面上填，需要这个码才能创建。
    /// 不设置就在首次启动时随机生成并写进后端的日志。创建完第一个管理员后作废。
    /// </summary>
    public string? ClaimCode { get; set; }

    /// <summary>初始管理员（只在没有任何用户时创建）。</summary>
    public string? InitialAdminUser { get; set; }

    public string? InitialAdminPassword { get; set; }
}
