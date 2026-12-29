package agent

import (
	"context"
	"sort"
	"strings"

	"moshiro/backend/internal/metrics"
)

const (
	TaskKindMutual     = "mutual"
	TaskKindStandalone = "standalone"
)

type PublicProtocolBrief struct {
	Protocol       string  `json:"protocol"`
	ProtocolLabel  string  `json:"protocol_label"`
	IPFamily       string  `json:"ip_family,omitempty"`
	SuccessRate    float64 `json:"success_rate"`
	RTTP50MS       float64 `json:"rtt_p50_ms"`
	RTTP99MS       float64 `json:"rtt_p99_ms"`
	TailRatio      float64 `json:"tail_ratio"`
	ThroughputMbps float64 `json:"throughput_mbps"`
}

// PublicTask is the strictly sanitized task summary exposed on the visitor page.
// It never exposes node IPs, ports, tokens, or internal IDs beyond the public task ID.
type PublicTask struct {
	ID                int64                 `json:"id"`
	Name              string                `json:"name"`
	Kind              string                `json:"kind"`
	KindLabel         string                `json:"kind_label"`
	SourceName        string                `json:"source_name"`
	SourceRegion      string                `json:"source_region,omitempty"`
	TargetName        string                `json:"target_name"`
	TargetRegion      string                `json:"target_region,omitempty"`
	Protocol          string                `json:"protocol"`
	ProtocolLabel     string                `json:"protocol_label"`
	Protocols         []string              `json:"protocols,omitempty"`
	Bidirectional     bool                  `json:"bidirectional"`
	LightEnabled      bool                  `json:"light_enabled"`
	LightIntervalSec  int                   `json:"light_interval_sec"`
	LightPayloadBytes int                   `json:"light_payload_bytes"`
	BulkEnabled       bool                  `json:"bulk_enabled"`
	IntervalSec       int                   `json:"interval_sec"`
	Status            string                `json:"status"`
	StatusLabel       string                `json:"status_label"`
	StatusTone        string                `json:"status_tone"`
	LastRunAt         string                `json:"last_run_at,omitempty"`
	LatestMetrics     []PublicProtocolBrief `json:"latest_metrics,omitempty"`
}

type PublicTaskSummary struct {
	MutualTotal     int `json:"mutual_total"`
	StandaloneTotal int `json:"standalone_total"`
	Active          int `json:"active"`
}

type PublicTaskListView struct {
	Summary PublicTaskSummary `json:"summary"`
	Items   []PublicTask      `json:"items"`
}

// PublicProbeRun is a strictly sanitized single probe run for visitor detail views
// (never includes remote_ip, raw error messages, or internal host details).
type PublicProbeRun struct {
	ID               int64   `json:"id"`
	Protocol         string  `json:"protocol"`
	ProtocolLabel    string  `json:"protocol_label"`
	IPFamily         string  `json:"ip_family,omitempty"`
	ALPN             string  `json:"alpn,omitempty"`
	TLSVersion       string  `json:"tls_version,omitempty"`
	Direction        string  `json:"direction"`
	Success          bool    `json:"success"`
	HTTPStatus       int     `json:"http_status,omitempty"`
	ErrorKind        string  `json:"error_kind,omitempty"`
	ConnectMS        float64 `json:"connect_ms"`
	TLSMS            float64 `json:"tls_ms,omitempty"`
	TTFBMS           float64 `json:"ttfb_ms,omitempty"`
	RTTMinMS         float64 `json:"rtt_min_ms,omitempty"`
	RTTP50MS         float64 `json:"rtt_p50_ms,omitempty"`
	RTTP95MS         float64 `json:"rtt_p95_ms,omitempty"`
	RTTP99MS         float64 `json:"rtt_p99_ms,omitempty"`
	RTTMaxMS         float64 `json:"rtt_max_ms,omitempty"`
	RTTJitterMS      float64 `json:"rtt_jitter_ms,omitempty"`
	RTTVarMS         float64 `json:"rtt_var_ms,omitempty"`
	TailRatio        float64 `json:"tail_ratio,omitempty"`
	ThroughputMbps   float64 `json:"throughput_mbps"`
	CwndBytes        int64   `json:"cwnd_bytes,omitempty"`
	MaxCwndBytes     int64   `json:"max_cwnd_bytes,omitempty"`
	PMTUBytes        int     `json:"pmtu_bytes,omitempty"`
	CongestionAlgo   string  `json:"congestion_algo,omitempty"`
	DeliveryRateMbps float64 `json:"delivery_rate_mbps,omitempty"`
	PacingRateMbps   float64 `json:"pacing_rate_mbps,omitempty"`
	LossRate         float64 `json:"loss_rate,omitempty"`
	Retransmits      int64   `json:"retransmits,omitempty"`
	CreatedAt        string  `json:"created_at,omitempty"`
}

type PublicTaskDetail struct {
	Task    PublicTask       `json:"task"`
	Compare CompareSummary   `json:"compare"`
	Recent  []PublicProbeRun `json:"recent"`
}

type PublicNodeHistory struct {
	Name          string                   `json:"name"`
	From          int64                    `json:"from"`
	To            int64                    `json:"to"`
	RetentionDays int                      `json:"retention_days"`
	StepSec       int                      `json:"step_sec"`
	HealthStepSec int                      `json:"health_step_sec,omitempty"`
	ActiveDays    []string                 `json:"active_days"`
	Fields        DisplayTelemetryFields   `json:"fields"`
	Points        []metrics.TelemetryPoint `json:"points"`
	Health        []metrics.HealthPoint    `json:"health,omitempty"`
}

type PublicTaskHistory struct {
	Task          PublicTask             `json:"task"`
	From          int64                  `json:"from"`
	To            int64                  `json:"to"`
	RetentionDays int                    `json:"retention_days"`
	StepSec       int                    `json:"step_sec"`
	ActiveDays    []string               `json:"active_days"`
	Series        []metrics.ProbeBucket  `json:"series"`
	BulkSeries    []metrics.ProbeBucket  `json:"bulk_series"`
	Scatter       []metrics.ProbeScatter `json:"scatter"`
	Compare       CompareSummary         `json:"compare"`
	Recent        []PublicProbeRun       `json:"recent"`
}

func summarizeBriefs(cmp CompareSummary) []PublicProtocolBrief {
	if len(cmp.Groups) == 0 {
		return nil
	}
	type agg struct {
		runs       int
		ok         int
		p50Sum     float64
		p99Max     float64
		tpSum      float64
		groupCount int
	}
	type key struct{ proto, family string }
	byKey := make(map[key]*agg)
	for _, g := range cmp.Groups {
		fam := g.IPFamily
		if fam == "" {
			fam = "ipv4"
		}
		k := key{proto: g.Protocol, family: fam}
		a := byKey[k]
		if a == nil {
			a = &agg{}
			byKey[k] = a
		}
		a.runs += g.Runs
		a.ok += g.SuccessRuns
		a.p50Sum += g.RTTP50MS
		if g.RTTP99MS > a.p99Max {
			a.p99Max = g.RTTP99MS
		}
		a.tpSum += g.AvgThroughput
		a.groupCount++
	}
	keys := make([]key, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].family != keys[j].family {
			return keys[i].family < keys[j].family
		}
		return keys[i].proto < keys[j].proto
	})
	out := make([]PublicProtocolBrief, 0, len(keys))
	for _, k := range keys {
		a := byKey[k]
		sr := 0.0
		if a.runs > 0 {
			sr = round2(float64(a.ok) * 100.0 / float64(a.runs))
		}
		p50 := round2(a.p50Sum / float64(a.groupCount))
		tail := 0.0
		if p50 > 0 && a.p99Max > 0 {
			tail = round2(a.p99Max / p50)
		}
		out = append(out, PublicProtocolBrief{
			Protocol:       k.proto,
			ProtocolLabel:  protocolLabel(k.proto),
			IPFamily:       k.family,
			SuccessRate:    sr,
			RTTP50MS:       p50,
			RTTP99MS:       round2(a.p99Max),
			TailRatio:      tail,
			ThroughputMbps: round2(a.tpSum / float64(a.groupCount)),
		})
	}
	return out
}

func (s *Service) ListPublicTasks(ctx context.Context) (PublicTaskListView, error) {
	nodesView, err := s.ListNodes(ctx)
	if err != nil {
		return PublicTaskListView{}, err
	}
	nodeRegion := make(map[int64]string, len(nodesView.Items))
	nodeDisabled := make(map[int64]bool, len(nodesView.Items))
	for _, n := range nodesView.Items {
		nodeRegion[n.ID] = n.Region
		nodeDisabled[n.ID] = n.Disabled
	}

	taskView, err := s.ListTasks(ctx)
	if err != nil {
		return PublicTaskListView{}, err
	}
	var sum PublicTaskSummary
	items := make([]PublicTask, 0, len(taskView.Items))
	for _, t := range taskView.Items {
		if nodeDisabled[t.SourceAgentID] || nodeDisabled[t.TargetAgentID] {
			continue
		}
		sum.MutualTotal++
		if t.Enabled {
			sum.Active++
		}
		cmp, _ := s.CompareProbeResults(ctx, t.ID, 24, "")
		items = append(items, PublicTask{
			ID:                t.ID,
			Name:              t.Name,
			Kind:              TaskKindMutual,
			KindLabel:         "节点互测",
			SourceName:        t.SourceAgentName,
			SourceRegion:      nodeRegion[t.SourceAgentID],
			TargetName:        t.TargetAgentName,
			TargetRegion:      nodeRegion[t.TargetAgentID],
			Protocol:          t.Protocol,
			ProtocolLabel:     t.ProtocolLabel,
			Protocols:         t.Protocols,
			Bidirectional:     t.Bidirectional,
			LightEnabled:      t.LightEnabled,
			LightIntervalSec:  t.LightIntervalSec,
			LightPayloadBytes: t.LightPayloadBytes,
			BulkEnabled:       t.BulkEnabled,
			IntervalSec:       t.IntervalSec,
			Status:            t.Status,
			StatusLabel:       t.StatusLabel,
			StatusTone:        t.StatusTone,
			LastRunAt:         t.LastRunAt,
			LatestMetrics:     summarizeBriefs(cmp),
		})
	}
	return PublicTaskListView{Summary: sum, Items: items}, nil
}

func (s *Service) GetPublicTaskDetail(ctx context.Context, id int64, sinceHours int) (PublicTaskDetail, error) {
	if sinceHours <= 0 {
		sinceHours = 24
	}
	t, err := s.GetTask(ctx, id)
	if err != nil {
		return PublicTaskDetail{}, err
	}
	srcNode, _ := s.GetNode(ctx, t.SourceAgentID)
	dstNode, _ := s.GetNode(ctx, t.TargetAgentID)
	if srcNode.Disabled || dstNode.Disabled {
		return PublicTaskDetail{}, ErrTaskNotFound
	}
	cmp, err := s.CompareProbeResults(ctx, t.ID, sinceHours, "")
	if err != nil {
		return PublicTaskDetail{}, err
	}
	rawRuns, err := s.ListProbeResults(ctx, ProbeQuery{
		TaskID:         t.ID,
		SinceHours:     sinceHours,
		IncludeSamples: false,
		Limit:          200,
	})
	if err != nil {
		return PublicTaskDetail{}, err
	}
	recent := make([]PublicProbeRun, 0, len(rawRuns))
	for _, r := range rawRuns {
		recent = append(recent, PublicProbeRun{
			ID:               r.ID,
			Protocol:         r.Protocol,
			ProtocolLabel:    protocolLabel(r.Protocol),
			IPFamily:         r.IPFamily,
			ALPN:             r.ALPN,
			TLSVersion:       r.TLSVersion,
			Direction:        r.Direction,
			Success:          r.Success,
			HTTPStatus:       r.HTTPStatus,
			ErrorKind:        r.ErrorKind,
			ConnectMS:        r.ConnectMS,
			TLSMS:            r.TLSMS,
			TTFBMS:           r.TTFBMS,
			RTTMinMS:         r.MinRTTMS,
			RTTP50MS:         r.RTTP50MS,
			RTTP95MS:         r.RTTP95MS,
			RTTP99MS:         r.RTTP99MS,
			RTTMaxMS:         r.RTTMaxMS,
			RTTJitterMS:      r.RTTJitterMS,
			RTTVarMS:         r.RTTVarMS,
			TailRatio:        r.TailRatio,
			ThroughputMbps:   r.ThroughputMbps,
			CwndBytes:        r.CwndBytes,
			MaxCwndBytes:     r.MaxCwndBytes,
			PMTUBytes:        r.PMTUBytes,
			CongestionAlgo:   r.CongestionAlgo,
			DeliveryRateMbps: r.DeliveryRateMbps,
			PacingRateMbps:   r.PacingRateMbps,
			LossRate:         r.LossRate,
			Retransmits:      r.Retransmits,
			CreatedAt:        r.CreatedAt,
		})
	}
	return PublicTaskDetail{
		Task: PublicTask{
			ID:                t.ID,
			Name:              t.Name,
			Kind:              TaskKindMutual,
			KindLabel:         "节点互测",
			SourceName:        t.SourceAgentName,
			SourceRegion:      srcNode.Region,
			TargetName:        t.TargetAgentName,
			TargetRegion:      dstNode.Region,
			Protocol:          t.Protocol,
			ProtocolLabel:     t.ProtocolLabel,
			Protocols:         t.Protocols,
			Bidirectional:     t.Bidirectional,
			LightEnabled:      t.LightEnabled,
			LightIntervalSec:  t.LightIntervalSec,
			LightPayloadBytes: t.LightPayloadBytes,
			BulkEnabled:       t.BulkEnabled,
			IntervalSec:       t.IntervalSec,
			Status:            t.Status,
			StatusLabel:       t.StatusLabel,
			StatusTone:        t.StatusTone,
			LastRunAt:         t.LastRunAt,
			LatestMetrics:     summarizeBriefs(cmp),
		},
		Compare: cmp,
		Recent:  recent,
	}, nil
}

func (s *Service) ListMetricDays(ctx context.Context) ([]metrics.DaySummary, error) {
	if s.metrics == nil {
		return []metrics.DaySummary{}, nil
	}
	return s.metrics.ListDays(ctx)
}

func (s *Service) DeleteMetricDay(ctx context.Context, day string) (metrics.DeleteDayResult, error) {
	if s.metrics == nil {
		return metrics.DeleteDayResult{Day: strings.TrimSpace(day)}, nil
	}
	return s.metrics.DeleteDay(ctx, day)
}

func (s *Service) GetPublicNodeHistory(ctx context.Context, name string, fromTS, toTS int64, defaultDays int) (PublicNodeHistory, error) {
	node, err := s.GetNodeByName(ctx, name)
	if err != nil {
		return PublicNodeHistory{}, err
	}
	if node.Disabled {
		return PublicNodeHistory{}, ErrNotFound
	}
	fields, _ := s.GetDisplayConfig(ctx)
	if node.DisplayFields != nil {
		fields = *node.DisplayFields
	}
	defaultSec := int64(defaultDays) * 86400
	if defaultSec <= 0 {
		defaultSec = metrics.HourSeconds
	}
	from, to := metrics.ClampExactRange(fromTS, toTS, defaultSec)
	pts, stepSec, err := s.metrics.QueryTelemetryAdaptive(ctx, node.ID, from, to, fields.CPU, fields.Memory, fields.Disk, fields.Network, fields.Process)
	if err != nil {
		return PublicNodeHistory{}, err
	}
	days, _ := s.metrics.ActiveTelemetryDays(ctx, node.ID)
	var healthPts []metrics.HealthPoint
	healthStepSec := 60
	if fields.Health && s.metrics != nil {
		var hStep int64
		healthPts, hStep, _ = s.metrics.QueryHealthHistoryAdaptive(ctx, node.ID, from, to, int64(stepSec))
		if hStep > 0 {
			healthStepSec = int(hStep)
		}
	}
	if pts == nil {
		pts = []metrics.TelemetryPoint{}
	}
	if days == nil {
		days = []string{}
	}
	return PublicNodeHistory{
		Name:          node.Name,
		From:          from,
		To:            to,
		RetentionDays: metrics.RetentionDays,
		StepSec:       stepSec,
		HealthStepSec: healthStepSec,
		ActiveDays:    days,
		Fields:        fields,
		Points:        pts,
		Health:        healthPts,
	}, nil
}

func (s *Service) GetPublicTaskHistory(ctx context.Context, id int64, fromTS, toTS int64, defaultDays int, direction, ipFamily string) (PublicTaskHistory, error) {
	defaultSec := int64(defaultDays) * 86400
	if defaultSec <= 0 {
		defaultSec = 15 * metrics.MinuteSeconds
	}
	from, to := metrics.ClampExactRange(fromTS, toTS, defaultSec)
	hours := int((to - from + 3599) / 3600)
	if hours <= 0 {
		hours = 1
	}
	detail, err := s.GetPublicTaskDetail(ctx, id, hours)
	if err != nil {
		return PublicTaskHistory{}, err
	}
	lightSeries, lightScatter, lightStep, err := s.metrics.QueryProbeLightAdaptive(ctx, id, from, to, direction, ipFamily)
	if err != nil {
		return PublicTaskHistory{}, err
	}
	bulkSeries, bulkScatter, bulkStep, err := s.metrics.QueryProbeSeriesAdaptive(ctx, id, from, to, direction, ipFamily)
	if err != nil {
		return PublicTaskHistory{}, err
	}
	series := lightSeries
	scatter := lightScatter
	stepSec := lightStep
	if len(series) == 0 && len(bulkSeries) > 0 {
		series = bulkSeries
		scatter = bulkScatter
		stepSec = bulkStep
	}
	if ipFamily == "ipv4" || ipFamily == "ipv6" {
		filteredGroups := make([]ProtocolComparison, 0, len(detail.Compare.Groups))
		for _, g := range detail.Compare.Groups {
			if g.IPFamily == ipFamily {
				filteredGroups = append(filteredGroups, g)
			}
		}
		detail.Compare.Groups = filteredGroups
		filteredRecent := make([]PublicProbeRun, 0, len(detail.Recent))
		for _, r := range detail.Recent {
			if r.IPFamily == ipFamily {
				filteredRecent = append(filteredRecent, r)
			}
		}
		detail.Recent = filteredRecent
	}
	if len(lightSeries) > 0 {
		detail.Compare = mergeLightIntoCompare(detail.Compare, lightSeries, id, hours, direction)
	}
	days, _ := s.metrics.ActiveProbeDays(ctx, id)
	if series == nil {
		series = []metrics.ProbeBucket{}
	}
	if bulkSeries == nil {
		bulkSeries = []metrics.ProbeBucket{}
	}
	if scatter == nil {
		scatter = []metrics.ProbeScatter{}
	}
	if days == nil {
		days = []string{}
	}
	if detail.Recent == nil {
		detail.Recent = []PublicProbeRun{}
	}
	return PublicTaskHistory{
		Task:          detail.Task,
		From:          from,
		To:            to,
		RetentionDays: metrics.RetentionDays,
		StepSec:       stepSec,
		ActiveDays:    days,
		Series:        series,
		BulkSeries:    bulkSeries,
		Scatter:       scatter,
		Compare:       detail.Compare,
		Recent:        detail.Recent,
	}, nil
}

func mergeLightIntoCompare(base CompareSummary, light []metrics.ProbeBucket, taskID int64, hours int, direction string) CompareSummary {
	type gk struct{ proto, fam, dir string }
	type acc struct {
		runs      int
		ok        int
		p50Sum    float64
		p95Max    float64
		p99Max    float64
		maxRTT    float64
		minRTT    float64
		jitterSum float64
		connSum   float64
		connCnt   int
		retrans   int64
	}
	byKey := make(map[gk]*acc)
	for _, b := range light {
		k := gk{b.Protocol, b.IPFamily, b.Direction}
		a := byKey[k]
		if a == nil {
			a = &acc{minRTT: -1}
			byKey[k] = a
		}
		a.runs += b.Runs
		a.ok += b.SuccessRuns
		if b.SuccessRuns > 0 {
			a.p50Sum += b.RTTP50MS * float64(b.SuccessRuns)
			a.jitterSum += b.RTTJitterMS * float64(b.SuccessRuns)
			if b.RTTP95MS > a.p95Max {
				a.p95Max = b.RTTP95MS
			}
			if b.RTTP99MS > a.p99Max {
				a.p99Max = b.RTTP99MS
			}
			if b.RTTMaxMS > a.maxRTT {
				a.maxRTT = b.RTTMaxMS
			}
			if a.minRTT < 0 || (b.RTTP50MS > 0 && b.RTTP50MS < a.minRTT) {
				a.minRTT = b.RTTP50MS
			}
		}
		if b.ConnectMS > 0 {
			a.connSum += b.ConnectMS
			a.connCnt++
		}
		a.retrans += b.Retransmits
	}
	existing := make(map[gk]int, len(base.Groups))
	for i, g := range base.Groups {
		existing[gk{g.Protocol, g.IPFamily, g.Direction}] = i
	}
	for k, a := range byKey {
		if a.runs == 0 {
			continue
		}
		sr := round2(float64(a.ok) * 100.0 / float64(a.runs))
		loss := round4(float64(a.runs-a.ok) / float64(a.runs))
		denom := float64(a.ok)
		if denom == 0 {
			denom = 1
		}
		p50 := round2(a.p50Sum / denom)
		jitter := round2(a.jitterSum / denom)
		tail := 0.0
		if p50 > 0 && a.p99Max > 0 {
			tail = round2(a.p99Max / p50)
		}
		connAvg := 0.0
		if a.connCnt > 0 {
			connAvg = round2(a.connSum / float64(a.connCnt))
		}
		minV := a.minRTT
		if minV < 0 {
			minV = 0
		}
		if idx, ok := existing[k]; ok {
			g := &base.Groups[idx]
			g.Runs = a.runs
			g.SuccessRuns = a.ok
			g.SuccessRate = sr
			g.RTTMinMS = round2(minV)
			g.RTTAvgMS = p50
			g.RTTP50MS = p50
			g.RTTP95MS = round2(a.p95Max)
			g.RTTP99MS = round2(a.p99Max)
			g.RTTMaxMS = round2(a.maxRTT)
			g.TailRatio = tail
			g.AvgJitterMS = jitter
			g.AvgLossRate = loss
			if a.retrans > g.TotalRetrans {
				g.TotalRetrans = a.retrans
			}
			if g.AvgConnectMS == 0 && connAvg > 0 {
				g.AvgConnectMS = connAvg
			}
		} else {
			base.Groups = append(base.Groups, ProtocolComparison{
				Protocol:      k.proto,
				ProtocolLabel: protocolLabel(k.proto),
				IPFamily:      k.fam,
				Direction:     k.dir,
				Runs:          a.runs,
				SuccessRuns:   a.ok,
				SuccessRate:   sr,
				AvgConnectMS:  connAvg,
				RTTMinMS:      round2(minV),
				RTTAvgMS:      p50,
				RTTP50MS:      p50,
				RTTP95MS:      round2(a.p95Max),
				RTTP99MS:      round2(a.p99Max),
				RTTMaxMS:      round2(a.maxRTT),
				TailRatio:     tail,
				AvgJitterMS:   jitter,
				AvgLossRate:   loss,
				TotalRetrans:  a.retrans,
			})
		}
	}
	base.TaskID = taskID
	base.SinceHours = hours
	base.Direction = direction
	sort.Slice(base.Groups, func(i, j int) bool {
		if base.Groups[i].Direction != base.Groups[j].Direction {
			return base.Groups[i].Direction < base.Groups[j].Direction
		}
		if base.Groups[i].IPFamily != base.Groups[j].IPFamily {
			return base.Groups[i].IPFamily < base.Groups[j].IPFamily
		}
		return base.Groups[i].Protocol < base.Groups[j].Protocol
	})
	return base
}
