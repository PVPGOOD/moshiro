using System.Text.Json;
using Fleet.Core;
using Fleet.Server;
using MoShiro.Backend.Analysis;
using MoShiro.Protocol;

namespace MoShiro.Backend.Application;

/// <summary>按需测试（once）：校验与排队、下发给 Agent、状态更新、结果查询。</summary>
public sealed class TestService
{
    private readonly double _phaseScale;
    private readonly ITestStore _tests;
    private readonly IAgentStore _agents;
    private readonly AgentRuntime _runtime;
    private readonly IAgentGateway _gateway;
    private readonly LiveHub _live;
    private readonly TimeProvider _time;

    public TestService(ITestStore tests, IAgentStore agents, AgentRuntime runtime, IAgentGateway gateway, LiveHub live, TimeProvider time, BackendOptions options)
    {
        _phaseScale = options.PhaseDurationScale;
        _tests = tests;
        _agents = agents;
        _runtime = runtime;
        _gateway = gateway;
        _live = live;
        _time = time;
    }

    public ValueTask<Result<TestRecord>> StartAsync(NodeId agentId, NodeId dialerId, StartTestRequest request, string trigger, CancellationToken ct) =>
        StartAsync(agentId, dialerId, request, trigger, IpVersions.V4, ct);

    public async ValueTask<Result<TestRecord>> StartAsync(NodeId agentId, NodeId dialerId, StartTestRequest request, string trigger, string ipVersion, CancellationToken ct)
    {
        if (!IpVersions.IsValid(ipVersion))
        {
            return ValidationError.Fail<TestRecord>("ip_version", "must be ipv4 or ipv6");
        }

        PlanSpec? plan = Plans.Find(request.Plan);
        if (plan is null)
        {
            return Result<TestRecord>.Fail(MoShiroErrors.UnknownPlan, $"unknown plan {request.Plan}");
        }

        AgentRecord? agent = await _agents.GetAsync(agentId, ct);
        if (agent is null)
        {
            return Result<TestRecord>.Fail(MoShiroErrors.AgentNotFound, "agent not found");
        }

        if (agent.Status != NodeStatus.Active)
        {
            return Result<TestRecord>.Fail(MoShiroErrors.AgentNotActive, "agent is not active");
        }

        if (ipVersion == IpVersions.V6 && !agent.Ipv6Supported)
        {
            return Result<TestRecord>.Fail(FleetErrors.Unsupported, "this agent has not enabled IPv6 collection");
        }

        // Agent 在 hello 里声明了它支持的采集方法：方案里有它不支持的就不下发（否则要等到阶段开始才失败）
        string? unsupported = plan.Phases.Select(p => p.Kind).FirstOrDefault(kind => !agent.Kinds.Contains(kind));
        if (unsupported is not null)
        {
            return Result<TestRecord>.Fail(FleetErrors.Unsupported, $"this agent does not support {unsupported}, which the {plan.Id} plan needs");
        }

        Result<List<TestPhase>> phases = BuildPhases(plan, request.Params, agent, _phaseScale);
        if (!phases.TryGet(out List<TestPhase>? phaseList, out FleetError? error))
        {
            return Result<TestRecord>.Fail(error);
        }

        if (!_gateway.IsOnline(agentId))
        {
            return Result<TestRecord>.Fail(MoShiroErrors.AgentOffline, "agent is offline");
        }

        if (!(_runtime.TryGet(agentId, out AgentRuntimeState? state) && state.IsConnected(dialerId.Value, ipVersion)))
        {
            return Result<TestRecord>.Fail(MoShiroErrors.DialerOffline, $"dialer {dialerId.Value} has no session with this node");
        }

        if (await _tests.HasActiveAsync(agentId, dialerId, ct))
        {
            return Result<TestRecord>.Fail(MoShiroErrors.TestBusy, "another test is already running on this line");
        }

        var testId = new TestId(Ulid.NewPrefixed(TestId.Prefix, _time));
        long now = _time.GetUtcNow().ToUnixTimeMilliseconds();
        string paramsJson = request.Params is null ? "{}" : JsonSerializer.Serialize(new Dictionary<string, JsonElement>(request.Params), TestJson.Default.ParamMap);
        var record = new TestRecord(testId, agentId, dialerId, plan.Id, paramsJson, trigger, TestStatuses.Queued, null, null, phaseList.Count, now, null, null, ipVersion);
        await _tests.CreateAsync(record, ct);

        Result<bool> sent = await _gateway.RunTestAsync(agentId, new TestRunParams { TestId = testId, DialerId = dialerId, IpVersion = ipVersion, Plan = plan.Id, Phases = phaseList }, ct);
        if (!sent.TryGet(out _, out FleetError? sendError))
        {
            await _tests.UpdateStatusAsync(testId, TestStatuses.Failed, null, sendError.Code.Value, now, ct);
            return Result<TestRecord>.Fail(sendError);
        }

        return Result<TestRecord>.Ok(record);
    }

    public async ValueTask<Result<TestRecord>> CancelAsync(TestId id, CancellationToken ct)
    {
        TestRecord? test = await _tests.GetAsync(id, ct);
        if (test is null)
        {
            return Result<TestRecord>.Fail(MoShiroErrors.TestNotFound, "test not found");
        }

        if (IsTerminal(test.Status))
        {
            return Result<TestRecord>.Ok(test);
        }

        await _gateway.CancelTestAsync(test.AgentId, id, ct);
        if (!_gateway.IsOnline(test.AgentId))
        {
            // 节点已经不在线，没有人会再汇报这个测试
            await _tests.UpdateStatusAsync(id, TestStatuses.Aborted, null, null, _time.GetUtcNow().ToUnixTimeMilliseconds(), ct);
            _live.Publish(new TestSignal(id));
        }

        return Result<TestRecord>.Ok(await _tests.GetAsync(id, ct) ?? test);
    }

    /// <summary><c>moshiro.test.status</c>：只接受该测试所属 Agent 的汇报。</summary>
    public async ValueTask OnStatusAsync(NodeId agent, TestStatusParams status, CancellationToken ct)
    {
        TestRecord? test = await _tests.GetAsync(status.TestId, ct);
        if (test is null || test.AgentId != agent || IsTerminal(test.Status))
        {
            return;
        }

        string next = status.Status switch
        {
            TestStatuses.Running or TestStatuses.PhaseDone or TestStatuses.Succeeded or TestStatuses.Failed or TestStatuses.Aborted => status.Status,
            _ => test.Status,
        };
        string stored = next == TestStatuses.PhaseDone ? TestStatuses.Running : next;
        await _tests.UpdateStatusAsync(status.TestId, stored, status.Phase, status.ErrorCode, _time.GetUtcNow().ToUnixTimeMilliseconds(), ct);
        _live.Publish(new TestSignal(status.TestId));
    }

    public async ValueTask<TestDetail?> GetAsync(TestId id, CancellationToken ct)
    {
        TestRecord? test = await _tests.GetAsync(id, ct);
        if (test is null)
        {
            return null;
        }

        PlanSpec? plan = Plans.Find(test.Plan);
        TestResultRecord? stored = await _tests.GetResultAsync(id, ct);
        return new TestDetail(test, plan?.Phases.Select(p => p.Kind).ToList() ?? [], stored is null ? null : ToView(stored));
    }

    public ValueTask<IReadOnlyList<TestRecord>> ListAsync(NodeId? agentId, NodeId? dialerId, int limit, CancellationToken ct) => _tests.ListAsync(agentId, dialerId, limit, ct);

    public ValueTask<IReadOnlyList<TestRecord>> ListAsync(NodeId? agentId, NodeId? dialerId, int limit, string? ipVersion, CancellationToken ct) => _tests.ListAsync(agentId, dialerId, limit, ipVersion, ct);

    public static TestResultView ToView(TestResultRecord stored)
    {
        StoredTestMetrics metrics = JsonSerializer.Deserialize(stored.MetricsJson, TestJson.Default.StoredTestMetrics) ?? new StoredTestMetrics();
        Dictionary<string, double?[]> series = JsonSerializer.Deserialize(stored.SeriesJson, TestJson.Default.SeriesMap) ?? [];
        var view = new MetricView(metrics.Metrics) { MeasuredOnServicePort = !metrics.Caveats.Contains("port_differs_from_service") };
        var scores = new Dictionary<string, ScoreView>();
        foreach ((string id, ModelScore score) in ModelRegistry.ScoreAll(view))
        {
            scores[id] = new ScoreView(score.Score, score.Version, score.Estimated, score.Dimensions, score.Caveats);
        }

        return new TestResultView(metrics.Metrics, scores, series, metrics.Steps, metrics.Caveats);
    }

    public static TestResultRecord ToRecord(TestId id, TestResult result)
    {
        var stored = new StoredTestMetrics { Metrics = result.Metrics, Caveats = result.Caveats, Steps = result.Steps };
        var series = result.Series.ToDictionary(s => s.Key, s => s.Value.Select(v => double.IsNaN(v) || double.IsInfinity(v) ? (double?)null : v).ToArray());
        return new TestResultRecord(
            id,
            JsonSerializer.SerializeToUtf8Bytes(stored, TestJson.Default.StoredTestMetrics),
            JsonSerializer.SerializeToUtf8Bytes(series, TestJson.Default.SeriesMap));
    }

    public static bool IsTerminal(string status) => status is TestStatuses.Succeeded or TestStatuses.Failed or TestStatuses.Aborted;

    private static Result<List<TestPhase>> BuildPhases(PlanSpec plan, IReadOnlyDictionary<string, JsonElement>? overrides, AgentRecord agent, double phaseScale)
    {
        if (overrides is not null)
        {
            var unknown = new Dictionary<string, string>();
            foreach (string key in overrides.Keys)
            {
                if (!plan.Phases.Any(p => Kinds.Find(p.Kind)!.Params.Any(s => s.Name == key)))
                {
                    unknown[$"params.{key}"] = "is not a parameter of any phase of this plan";
                }
            }

            if (unknown.Count > 0)
            {
                return ValidationError.Fail<List<TestPhase>>(unknown);
            }
        }

        double? limitMbps = null;
        if (agent.LocalLimitsJson is { } limitsJson)
        {
            try
            {
                limitMbps = JsonSerializer.Deserialize(limitsJson, LocalLimitsJson.Default.LocalLimits)?.MaxTotalMbps;
            }
            catch (JsonException)
            {
                // 无法解析就当作没有声明
            }
        }

        var phases = new List<TestPhase>();
        var errors = new Dictionary<string, string>();
        foreach (PhaseSpec phase in plan.Phases)
        {
            KindSpec kind = Kinds.Find(phase.Kind)!;
            var merged = new Dictionary<string, JsonElement>(phase.Overrides);
            if (overrides is not null)
            {
                foreach ((string key, JsonElement value) in overrides)
                {
                    if (kind.Params.Any(s => s.Name == key))
                    {
                        merged[key] = value;
                    }
                }
            }

            // 没有指定端口的 UDP 阶段使用 Agent 上报的数据端口（目录里的默认值只是出厂默认，每个 Agent 可以改）
            if (!merged.ContainsKey("port") && kind.Blocks.Transport == "quic_datagram" && kind.Params.Any(s => s.Name == "port") && agent.QuicPorts.Count > 0)
            {
                merged["port"] = JsonSerializer.SerializeToElement(agent.QuicPorts[0], PlanPortJson.Default.Int32);
            }

            ParamResolution resolved = ParamResolver.Resolve(kind.Params, merged);
            if (!resolved.IsValid)
            {
                foreach ((string key, string message) in resolved.Errors)
                {
                    errors[$"params.{key}"] = message;
                }

                continue;
            }

            long bits = kind.BudgetBitsPerSecond(resolved.Values!);
            if (limitMbps is > 0 && bits > limitMbps * 1_000_000)
            {
                return Result<List<TestPhase>>.Fail(MoShiroErrors.BudgetExceeded, $"{phase.Kind} needs {bits / 1_000_000.0:0.#} Mbit/s but the agent allows {limitMbps} Mbit/s");
            }

            int duration = resolved.Values!.Values.TryGetValue("duration_s", out JsonElement d) && d.TryGetInt64(out long seconds) ? (int)seconds : Math.Max(1, (int)Math.Round(phase.DurationSeconds * phaseScale));
            phases.Add(new TestPhase { Kind = phase.Kind, Params = new Dictionary<string, JsonElement>(resolved.Values.Values), DurationSeconds = duration });
        }

        return errors.Count > 0 ? ValidationError.Fail<List<TestPhase>>(errors) : Result<List<TestPhase>>.Ok(phases);
    }
}

[System.Text.Json.Serialization.JsonSerializable(typeof(int))]
internal sealed partial class PlanPortJson : System.Text.Json.Serialization.JsonSerializerContext;
