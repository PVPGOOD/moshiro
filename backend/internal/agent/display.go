package agent

import (
	"context"
	"sort"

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
	ID            int64                 `json:"id"`
	Name          string                `json:"name"`
	Kind          string                `json:"kind"`
	KindLabel     string                `json:"kind_label"`
	SourceName    string                `json:"source_name"`
	SourceRegion  string                `json:"source_region,omitempty"`
	TargetName    string                `json:"target_name"`
	TargetRegion  string                `json:"target_region,omitempty"`
	Protocol      string                `json:"protocol"`
	ProtocolLabel string                `json:"protocol_label"`
	Bidirectional bool                  `json:"bidirectional"`
	IntervalSec   int                   `json:"interval_sec"`
	Status        string                `json:"status"`
	StatusLabel   string                `json:"status_label"`
	StatusTone    string                `json:"status_tone"`
	LastRunAt     string                `json:"last_run_at,omitempty"`
	LatestMetrics []PublicProtocolBrief `json:"latest_metrics,omitempty"`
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
	ID             int64   `json:"id"`
	Protocol       string  `json:"protocol"`
	ProtocolLabel  string  `json:"protocol_label"`
	IPFamily       string  `json:"ip_family,omitempty"`
	ALPN           string  `json:"alpn,omitempty"`
	Direction      string  `json:"direction"`
	Success        bool    `json:"success"`
	HTTPStatus     int     `json:"http_status,omitempty"`
	ErrorKind      string  `json:"error_kind,omitempty"`
	ConnectMS      float64 `json:"connect_ms"`
	TLSMS          float64 `json:"tls_ms,omitempty"`
	TTFBMS         float64 `json:"ttfb_ms,omitempty"`
	RTTP50MS       float64 `json:"rtt_p50_ms,omitempty"`
	RTTP95MS       float64 `json:"rtt_p95_ms,omitempty"`
	RTTP99MS       float64 `json:"rtt_p99_ms,omitempty"`
	TailRatio      float64 `json:"tail_ratio,omitempty"`
	ThroughputMbps float64 `json:"throughput_mbps"`
	LossRate       float64 `json:"loss_rate,omitempty"`
	Retransmits    int64   `json:"retransmits,omitempty"`
	CreatedAt      string  `json:"created_at,omitempty"`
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
	ActiveDays    []string                 `json:"active_days"`
	Fields        DisplayTelemetryFields   `json:"fields"`
	Points        []metrics.TelemetryPoint `json:"points"`
}

type PublicTaskHistory struct {
	Task          PublicTask             `json:"task"`
	From          int64                  `json:"from"`
	To            int64                  `json:"to"`
	RetentionDays int                    `json:"retention_days"`
	StepSec       int                    `json:"step_sec"`
	ActiveDays    []string               `json:"active_days"`
	Series        []metrics.ProbeBucket  `json:"series"`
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
			ID:            t.ID,
			Name:          t.Name,
			Kind:          TaskKindMutual,
			KindLabel:     "节点互测",
			SourceName:    t.SourceAgentName,
			SourceRegion:  nodeRegion[t.SourceAgentID],
			TargetName:    t.TargetAgentName,
			TargetRegion:  nodeRegion[t.TargetAgentID],
			Protocol:      t.Protocol,
			ProtocolLabel: t.ProtocolLabel,
			Bidirectional: t.Bidirectional,
			IntervalSec:   t.IntervalSec,
			Status:        t.Status,
			StatusLabel:   t.StatusLabel,
			StatusTone:    t.StatusTone,
			LastRunAt:     t.LastRunAt,
			LatestMetrics: summarizeBriefs(cmp),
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
		Limit:          24,
	})
	if err != nil {
		return PublicTaskDetail{}, err
	}
	recent := make([]PublicProbeRun, 0, len(rawRuns))
	for _, r := range rawRuns {
		recent = append(recent, PublicProbeRun{
			ID:             r.ID,
			Protocol:       r.Protocol,
			ProtocolLabel:  protocolLabel(r.Protocol),
			IPFamily:       r.IPFamily,
			ALPN:           r.ALPN,
			Direction:      r.Direction,
			Success:        r.Success,
			HTTPStatus:     r.HTTPStatus,
			ErrorKind:      r.ErrorKind,
			ConnectMS:      r.ConnectMS,
			TLSMS:          r.TLSMS,
			TTFBMS:         r.TTFBMS,
			RTTP50MS:       r.RTTP50MS,
			RTTP95MS:       r.RTTP95MS,
			RTTP99MS:       r.RTTP99MS,
			TailRatio:      r.TailRatio,
			ThroughputMbps: r.ThroughputMbps,
			LossRate:       r.LossRate,
			Retransmits:    r.Retransmits,
			CreatedAt:      r.CreatedAt,
		})
	}
	return PublicTaskDetail{
		Task: PublicTask{
			ID:            t.ID,
			Name:          t.Name,
			Kind:          TaskKindMutual,
			KindLabel:     "节点互测",
			SourceName:    t.SourceAgentName,
			SourceRegion:  srcNode.Region,
			TargetName:    t.TargetAgentName,
			TargetRegion:  dstNode.Region,
			Protocol:      t.Protocol,
			ProtocolLabel: t.ProtocolLabel,
			Bidirectional: t.Bidirectional,
			IntervalSec:   t.IntervalSec,
			Status:        t.Status,
			StatusLabel:   t.StatusLabel,
			StatusTone:    t.StatusTone,
			LastRunAt:     t.LastRunAt,
			LatestMetrics: summarizeBriefs(cmp),
		},
		Compare: cmp,
		Recent:  recent,
	}, nil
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
	from, to := metrics.ClampRange(fromTS, toTS, defaultDays)
	pts, err := s.metrics.QueryTelemetry(ctx, node.ID, from, to, fields.CPU, fields.Memory, fields.Disk, fields.Network, fields.Process)
	if err != nil {
		return PublicNodeHistory{}, err
	}
	days, _ := s.metrics.ActiveTelemetryDays(ctx, node.ID)
	return PublicNodeHistory{
		Name:          node.Name,
		From:          from,
		To:            to,
		RetentionDays: metrics.RetentionDays,
		StepSec:       metrics.HourSeconds,
		ActiveDays:    days,
		Fields:        fields,
		Points:        pts,
	}, nil
}

func (s *Service) GetPublicTaskHistory(ctx context.Context, id int64, fromTS, toTS int64, defaultDays int, direction, ipFamily string) (PublicTaskHistory, error) {
	from, to := metrics.ClampRange(fromTS, toTS, defaultDays)
	hours := int((to - from + 3599) / 3600)
	if hours <= 0 {
		hours = 24
	}
	detail, err := s.GetPublicTaskDetail(ctx, id, hours)
	if err != nil {
		return PublicTaskHistory{}, err
	}
	series, scatter, err := s.metrics.QueryProbeSeries(ctx, id, from, to, direction, ipFamily)
	if err != nil {
		return PublicTaskHistory{}, err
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
	days, _ := s.metrics.ActiveProbeDays(ctx, id)
	return PublicTaskHistory{
		Task:          detail.Task,
		From:          from,
		To:            to,
		RetentionDays: metrics.RetentionDays,
		StepSec:       metrics.HourSeconds,
		ActiveDays:    days,
		Series:        series,
		Scatter:       scatter,
		Compare:       detail.Compare,
		Recent:        detail.Recent,
	}, nil
}
