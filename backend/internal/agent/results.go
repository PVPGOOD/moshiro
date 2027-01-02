package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"sort"
	"strings"
	"time"

	"moshiro/backend/internal/metrics"
)

const ResultsSchema = `
CREATE TABLE IF NOT EXISTS agent_probe_results (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	attempt_id TEXT NOT NULL,
	task_id INTEGER NOT NULL DEFAULT 0,
	source_agent_id INTEGER NOT NULL DEFAULT 0,
	target_agent_id INTEGER NOT NULL DEFAULT 0,
	agent_id INTEGER NOT NULL DEFAULT 0,
	protocol TEXT NOT NULL,
	ip_family TEXT NOT NULL DEFAULT 'ipv4',
	remote_ip TEXT NOT NULL DEFAULT '',
	alpn TEXT NOT NULL DEFAULT '',
	direction TEXT NOT NULL DEFAULT 'a_to_b',
	success INTEGER NOT NULL DEFAULT 0,
	http_status INTEGER NOT NULL DEFAULT 0,
	error_kind TEXT NOT NULL DEFAULT 'ok',
	error TEXT NOT NULL DEFAULT '',
	connect_ms REAL NOT NULL DEFAULT 0,
	tls_ms REAL NOT NULL DEFAULT 0,
	ttfb_ms REAL NOT NULL DEFAULT 0,
	total_ms REAL NOT NULL DEFAULT 0,
	rtt_ms REAL NOT NULL DEFAULT 0,
	min_rtt_ms REAL NOT NULL DEFAULT 0,
	rtt_p50_ms REAL NOT NULL DEFAULT 0,
	rtt_p95_ms REAL NOT NULL DEFAULT 0,
	rtt_p99_ms REAL NOT NULL DEFAULT 0,
	rtt_max_ms REAL NOT NULL DEFAULT 0,
	rtt_var_ms REAL NOT NULL DEFAULT 0,
	rtt_jitter_ms REAL NOT NULL DEFAULT 0,
	tail_ratio REAL NOT NULL DEFAULT 0,
	rtt_samples_json TEXT NOT NULL DEFAULT '[]',
	throughput_mbps REAL NOT NULL DEFAULT 0,
	bytes_sent INTEGER NOT NULL DEFAULT 0,
	bytes_received INTEGER NOT NULL DEFAULT 0,
	cwnd_bytes INTEGER NOT NULL DEFAULT 0,
	max_cwnd_bytes INTEGER NOT NULL DEFAULT 0,
	in_flight_bytes INTEGER NOT NULL DEFAULT 0,
	loss_rate REAL NOT NULL DEFAULT 0,
	retransmits INTEGER NOT NULL DEFAULT 0,
	transport_meta_json TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
	UNIQUE(attempt_id, protocol, ip_family, direction)
);
CREATE INDEX IF NOT EXISTS idx_probe_results_task ON agent_probe_results(task_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_probe_results_proto_time ON agent_probe_results(task_id, protocol, created_at DESC);
`

// StateTransition mirrors agent/internal/probe.StateTransition.
type StateTransition struct {
	State     string  `json:"state"`
	ElapsedMS float64 `json:"elapsed_ms"`
}

// ProbeReport captures rich raw H1/H2/H3/TCP/QUIC handshake, connection state machine,
// RTT distribution, tail latency, bidirectional throughput, and transport telemetry.
type ProbeReport struct {
	ID               int64             `json:"id,omitempty"`
	AttemptID        string            `json:"attempt_id"`
	TaskID           int64             `json:"task_id"`
	SourceAgentID    int64             `json:"source_agent_id,omitempty"`
	TargetAgentID    int64             `json:"target_agent_id,omitempty"`
	AgentID          int64             `json:"agent_id"`
	Protocol         string            `json:"protocol"`
	IPFamily         string            `json:"ip_family,omitempty"`
	RemoteIP         string            `json:"remote_ip,omitempty"`
	ALPN             string            `json:"alpn,omitempty"`
	TLSVersion       string            `json:"tls_version,omitempty"`
	TLSCipher        string            `json:"tls_cipher,omitempty"`
	Direction        string            `json:"direction"`
	Success          bool              `json:"success"`
	HTTPStatus       int               `json:"http_status,omitempty"`
	ErrorKind        string            `json:"error_kind,omitempty"`
	Error            string            `json:"error,omitempty"`
	FinalState       string            `json:"final_state,omitempty"`
	FailedStage      string            `json:"failed_stage,omitempty"`
	TCPState         string            `json:"tcp_state,omitempty"`
	CAState          string            `json:"ca_state,omitempty"`
	StateTrace       []StateTransition `json:"state_trace,omitempty"`
	ConnectMS        float64           `json:"connect_ms"`
	TLSMS            float64           `json:"tls_ms,omitempty"`
	TTFBMS           float64           `json:"ttfb_ms,omitempty"`
	TotalMS          float64           `json:"total_ms,omitempty"`
	RTTMS            float64           `json:"rtt_ms,omitempty"`
	MinRTTMS         float64           `json:"min_rtt_ms,omitempty"`
	RTTP50MS         float64           `json:"rtt_p50_ms,omitempty"`
	RTTP95MS         float64           `json:"rtt_p95_ms,omitempty"`
	RTTP99MS         float64           `json:"rtt_p99_ms,omitempty"`
	RTTMaxMS         float64           `json:"rtt_max_ms,omitempty"`
	RTTVarMS         float64           `json:"rtt_var_ms,omitempty"`
	RTTJitterMS      float64           `json:"rtt_jitter_ms,omitempty"`
	TailRatio        float64           `json:"tail_ratio,omitempty"`
	RTTSamplesMS     []float64         `json:"rtt_samples_ms,omitempty"`
	ThroughputMbps   float64           `json:"throughput_mbps"`
	UploadMbps       float64           `json:"upload_mbps,omitempty"`
	BytesSent        int64             `json:"bytes_sent"`
	BytesReceived    int64             `json:"bytes_received"`
	CwndBytes        int64             `json:"cwnd_bytes,omitempty"`
	MaxCwndBytes     int64             `json:"max_cwnd_bytes,omitempty"`
	InFlightBytes    int64             `json:"in_flight_bytes,omitempty"`
	PMTUBytes        int               `json:"pmtu_bytes,omitempty"`
	CongestionAlgo   string            `json:"congestion_algo,omitempty"`
	DeliveryRateMbps float64           `json:"delivery_rate_mbps,omitempty"`
	PacingRateMbps   float64           `json:"pacing_rate_mbps,omitempty"`
	LossRate         float64           `json:"loss_rate,omitempty"`
	Retransmits      int64             `json:"retransmits,omitempty"`
	TransportMeta    map[string]any    `json:"transport_meta,omitempty"`
	CreatedAt        string            `json:"created_at,omitempty"`
}

type ProbeQuery struct {
	TaskID         int64
	AttemptID      string
	Protocol       string
	Direction      string
	SinceHours     int
	IncludeSamples bool
	Limit          int
}

type ProtocolComparison struct {
	Protocol       string         `json:"protocol"`
	ProtocolLabel  string         `json:"protocol_label"`
	IPFamily       string         `json:"ip_family,omitempty"`
	Direction      string         `json:"direction"`
	Runs           int            `json:"runs"`
	SuccessRuns    int            `json:"success_runs"`
	SuccessRate    float64        `json:"success_rate"`
	AvgConnectMS   float64        `json:"avg_connect_ms"`
	P95ConnectMS   float64        `json:"p95_connect_ms"`
	AvgTLSMS       float64        `json:"avg_tls_ms"`
	AvgTTFBMS      float64        `json:"avg_ttfb_ms"`
	P95TTFBMS      float64        `json:"p95_ttfb_ms"`
	RTTMinMS       float64        `json:"rtt_min_ms"`
	RTTAvgMS       float64        `json:"rtt_avg_ms"`
	RTTP50MS       float64        `json:"rtt_p50_ms"`
	RTTP95MS       float64        `json:"rtt_p95_ms"`
	RTTP99MS       float64        `json:"rtt_p99_ms"`
	RTTMaxMS       float64        `json:"rtt_max_ms"`
	TailRatio      float64        `json:"tail_ratio"`
	AvgJitterMS    float64        `json:"avg_jitter_ms"`
	AvgThroughput  float64        `json:"avg_throughput_mbps"`
	AvgLossRate    float64        `json:"avg_loss_rate"`
	TotalRetrans   int64          `json:"total_retransmits"`
	SampleCount    int            `json:"rtt_sample_count"`
	ErrorBreakdown map[string]int `json:"error_breakdown,omitempty"`
}

type CompareSummary struct {
	TaskID     int64                `json:"task_id,omitempty"`
	SinceHours int                  `json:"since_hours"`
	Direction  string               `json:"direction,omitempty"`
	TotalRuns  int                  `json:"total_runs"`
	Groups     []ProtocolComparison `json:"groups"`
}

func normalizeReportProtocol(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case ProtocolTCP, "raw-tcp":
		return ProtocolTCP
	case ProtocolTLS, "tcp+tls", "tcp_tls":
		return ProtocolTLS
	case ProtocolQUIC, "raw-quic":
		return ProtocolQUIC
	default:
		return ProtocolTCP
	}
}

// RecordProbeLightBatch persists a high-frequency small-packet batch to metrics.db.
func (s *Service) RecordProbeLightBatch(ctx context.Context, samples []ProbeLightSample) error {
	if s.metrics == nil || len(samples) == 0 {
		return nil
	}
	out := make([]metrics.ProbeLightSample, 0, len(samples))
	for _, sm := range samples {
		if sm.TaskID <= 0 {
			continue
		}
		proto := strings.ToLower(strings.TrimSpace(sm.Protocol))
		if proto != ProtocolTCP && proto != ProtocolTLS && proto != ProtocolQUIC {
			continue
		}
		out = append(out, metrics.ProbeLightSample{
			TaskID:       sm.TaskID,
			Protocol:     proto,
			IPFamily:     sm.IPFamily,
			Direction:    sm.Direction,
			TS:           sm.TS,
			Seq:          sm.Seq,
			OK:           sm.OK,
			RTTMS:        sm.RTTMS,
			ConnectMS:    sm.ConnectMS,
			RetransDelta: sm.RetransDelta,
		})
	}
	return s.metrics.RecordProbeLightBatch(ctx, out)
}

func (s *Service) RecordProbeReport(ctx context.Context, agentID int64, r ProbeReport) error {
	attemptID := strings.TrimSpace(r.AttemptID)
	if attemptID == "" {
		return ErrBadInput
	}
	dir := strings.TrimSpace(r.Direction)
	if dir == "" {
		dir = "a_to_b"
	}
	proto := normalizeReportProtocol(r.Protocol)
	ipFamily := strings.ToLower(strings.TrimSpace(r.IPFamily))
	if ipFamily != "ipv4" && ipFamily != "ipv6" {
		if strings.Contains(r.RemoteIP, ":") {
			ipFamily = "ipv6"
		} else {
			ipFamily = "ipv4"
		}
	}
	okInt := 0
	if r.Success {
		okInt = 1
	}
	errKind := strings.TrimSpace(r.ErrorKind)
	if errKind == "" {
		if r.Success {
			errKind = "ok"
		} else {
			errKind = "error"
		}
	}
	samplesJSON := "[]"
	if len(r.RTTSamplesMS) > 0 {
		if len(r.RTTSamplesMS) > 200 {
			r.RTTSamplesMS = r.RTTSamplesMS[:200]
		}
		if b, err := json.Marshal(r.RTTSamplesMS); err == nil {
			samplesJSON = string(b)
		}
	}
	meta := r.TransportMeta
	if meta == nil {
		meta = make(map[string]any)
	}
	if r.UploadMbps > 0 {
		meta["upload_mbps"] = r.UploadMbps
	}
	if r.TLSVersion != "" {
		meta["tls_version"] = r.TLSVersion
	}
	if r.TLSCipher != "" {
		meta["tls_cipher"] = r.TLSCipher
	}
	if r.PMTUBytes > 0 {
		meta["pmtu_bytes"] = r.PMTUBytes
	}
	if r.CongestionAlgo != "" {
		meta["congestion_algo"] = r.CongestionAlgo
	}
	if r.DeliveryRateMbps > 0 {
		meta["delivery_rate_mbps"] = r.DeliveryRateMbps
	}
	if r.PacingRateMbps > 0 {
		meta["pacing_rate_mbps"] = r.PacingRateMbps
	}
	if r.FinalState != "" {
		meta["final_state"] = r.FinalState
	}
	if r.FailedStage != "" {
		meta["failed_stage"] = r.FailedStage
	}
	if r.TCPState != "" {
		meta["tcp_state"] = r.TCPState
	}
	if r.CAState != "" {
		meta["ca_state"] = r.CAState
	}
	if len(r.StateTrace) > 0 {
		meta["state_trace"] = r.StateTrace
	}
	metaJSON := "{}"
	if len(meta) > 0 {
		if b, err := json.Marshal(meta); err == nil {
			metaJSON = string(b)
		}
	}
	tailRatio := r.TailRatio
	if tailRatio == 0 && r.RTTP50MS > 0 && r.RTTP99MS > 0 {
		tailRatio = round2(r.RTTP99MS / r.RTTP50MS)
	}
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	err := s.writes.Do(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO agent_probe_results (
			attempt_id, task_id, source_agent_id, target_agent_id, agent_id,
			protocol, ip_family, remote_ip, alpn, direction, success, http_status, error_kind, error,
			connect_ms, tls_ms, ttfb_ms, total_ms,
			rtt_ms, min_rtt_ms, rtt_p50_ms, rtt_p95_ms, rtt_p99_ms, rtt_max_ms,
			rtt_var_ms, rtt_jitter_ms, tail_ratio, rtt_samples_json,
			throughput_mbps, bytes_sent, bytes_received,
			cwnd_bytes, max_cwnd_bytes, in_flight_bytes, loss_rate, retransmits,
			transport_meta_json, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, attemptID, r.TaskID, r.SourceAgentID, r.TargetAgentID, agentID,
			proto, ipFamily, strings.TrimSpace(r.RemoteIP), strings.TrimSpace(r.ALPN), dir, okInt, r.HTTPStatus, errKind, strings.TrimSpace(r.Error),
			r.ConnectMS, r.TLSMS, r.TTFBMS, r.TotalMS,
			r.RTTMS, r.MinRTTMS, r.RTTP50MS, r.RTTP95MS, r.RTTP99MS, r.RTTMaxMS,
			r.RTTVarMS, r.RTTJitterMS, tailRatio, samplesJSON,
			r.ThroughputMbps, r.BytesSent, r.BytesReceived,
			r.CwndBytes, r.MaxCwndBytes, r.InFlightBytes, r.LossRate, r.Retransmits,
			metaJSON, nowStr)
		return err
	})
	if err == nil && s.metrics != nil {
		err = s.metrics.RecordProbe(ctx, metrics.ProbeSample{
			AttemptID:      attemptID,
			TaskID:         r.TaskID,
			Protocol:       proto,
			IPFamily:       ipFamily,
			Direction:      dir,
			Success:        r.Success,
			HTTPStatus:     r.HTTPStatus,
			ErrorKind:      errKind,
			ConnectMS:      r.ConnectMS,
			TLSMS:          r.TLSMS,
			TTFBMS:         r.TTFBMS,
			RTTP50MS:       r.RTTP50MS,
			RTTP95MS:       r.RTTP95MS,
			RTTP99MS:       r.RTTP99MS,
			RTTMaxMS:       r.RTTMaxMS,
			RTTJitterMS:    r.RTTJitterMS,
			TailRatio:      tailRatio,
			ThroughputMbps: r.ThroughputMbps,
			LossRate:       r.LossRate,
			Retransmits:    r.Retransmits,
			TS:             now.Unix(),
		})
	}
	return err
}

// BackfillMetrics copies existing probe results from moshiro.db into metrics.db idempotently.
func (s *Service) BackfillMetrics(ctx context.Context) {
	if s.metrics == nil {
		return
	}
	items, err := s.ListProbeResults(ctx, ProbeQuery{Limit: 500})
	if err != nil {
		return
	}
	for _, r := range items {
		ts := time.Now().UTC().Unix()
		if parsed, err := time.Parse(time.RFC3339, r.CreatedAt); err == nil {
			ts = parsed.Unix()
		}
		_ = s.metrics.RecordProbe(ctx, metrics.ProbeSample{
			AttemptID:      r.AttemptID,
			TaskID:         r.TaskID,
			Protocol:       r.Protocol,
			IPFamily:       r.IPFamily,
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
			RTTMaxMS:       r.RTTMaxMS,
			RTTJitterMS:    r.RTTJitterMS,
			TailRatio:      r.TailRatio,
			ThroughputMbps: r.ThroughputMbps,
			LossRate:       r.LossRate,
			Retransmits:    r.Retransmits,
			TS:             ts,
		})
	}
}

func (s *Service) ListProbeResults(ctx context.Context, q ProbeQuery) ([]ProbeReport, error) {
	limit := q.Limit
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	query := `
		SELECT id, attempt_id, task_id, source_agent_id, target_agent_id, agent_id,
		       protocol, ip_family, remote_ip, alpn, direction, success, http_status, error_kind, error,
		       connect_ms, tls_ms, ttfb_ms, total_ms,
		       rtt_ms, min_rtt_ms, rtt_p50_ms, rtt_p95_ms, rtt_p99_ms, rtt_max_ms,
		       rtt_var_ms, rtt_jitter_ms, tail_ratio, rtt_samples_json,
		       throughput_mbps, bytes_sent, bytes_received,
		       cwnd_bytes, max_cwnd_bytes, in_flight_bytes, loss_rate, retransmits,
		       transport_meta_json, created_at
		FROM agent_probe_results WHERE protocol IN ('tcp', 'tls', 'quic')`
	var args []any
	if q.TaskID > 0 {
		query += ` AND task_id = ?`
		args = append(args, q.TaskID)
	}
	if aid := strings.TrimSpace(q.AttemptID); aid != "" {
		query += ` AND attempt_id = ?`
		args = append(args, aid)
	}
	if p := strings.ToLower(strings.TrimSpace(q.Protocol)); p != "" && p != ProtocolAll {
		if parsed, ok := ParseTaskProtocolInput(p); ok {
			protos := TaskProtocols(parsed)
			if len(protos) == 1 {
				query += ` AND protocol = ?`
				args = append(args, protos[0])
			} else if len(protos) > 1 && len(protos) < 3 {
				placeholders := make([]string, len(protos))
				for i, pr := range protos {
					placeholders[i] = "?"
					args = append(args, pr)
				}
				query += ` AND protocol IN (` + strings.Join(placeholders, ",") + `)`
			}
		} else {
			query += ` AND protocol = ?`
			args = append(args, normalizeReportProtocol(p))
		}
	}
	if d := strings.TrimSpace(q.Direction); d != "" {
		query += ` AND direction = ?`
		args = append(args, d)
	}
	if q.SinceHours > 0 {
		cutoff := time.Now().UTC().Add(-time.Duration(q.SinceHours) * time.Hour).Format(time.RFC3339)
		query += ` AND created_at >= ?`
		args = append(args, cutoff)
	}
	query += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProbeReport{}
	for rows.Next() {
		var r ProbeReport
		var okInt int
		var samplesRaw, metaRaw string
		if err := rows.Scan(
			&r.ID, &r.AttemptID, &r.TaskID, &r.SourceAgentID, &r.TargetAgentID, &r.AgentID,
			&r.Protocol, &r.IPFamily, &r.RemoteIP, &r.ALPN, &r.Direction, &okInt, &r.HTTPStatus, &r.ErrorKind, &r.Error,
			&r.ConnectMS, &r.TLSMS, &r.TTFBMS, &r.TotalMS,
			&r.RTTMS, &r.MinRTTMS, &r.RTTP50MS, &r.RTTP95MS, &r.RTTP99MS, &r.RTTMaxMS,
			&r.RTTVarMS, &r.RTTJitterMS, &r.TailRatio, &samplesRaw,
			&r.ThroughputMbps, &r.BytesSent, &r.BytesReceived,
			&r.CwndBytes, &r.MaxCwndBytes, &r.InFlightBytes, &r.LossRate, &r.Retransmits,
			&metaRaw, &r.CreatedAt,
		); err != nil {
			return nil, err
		}
		r.Success = okInt != 0
		if q.IncludeSamples && samplesRaw != "" && samplesRaw != "[]" {
			_ = json.Unmarshal([]byte(samplesRaw), &r.RTTSamplesMS)
		}
		if metaRaw != "" && metaRaw != "{}" {
			_ = json.Unmarshal([]byte(metaRaw), &r.TransportMeta)
			if v, ok := r.TransportMeta["upload_mbps"].(float64); ok {
				r.UploadMbps = v
			}
			if v, ok := r.TransportMeta["tls_version"].(string); ok {
				r.TLSVersion = v
			}
			if v, ok := r.TransportMeta["tls_cipher"].(string); ok {
				r.TLSCipher = v
			}
			if v, ok := r.TransportMeta["pmtu_bytes"].(float64); ok {
				r.PMTUBytes = int(v)
			}
			if v, ok := r.TransportMeta["congestion_algo"].(string); ok {
				r.CongestionAlgo = v
			}
			if v, ok := r.TransportMeta["delivery_rate_mbps"].(float64); ok {
				r.DeliveryRateMbps = v
			}
			if v, ok := r.TransportMeta["pacing_rate_mbps"].(float64); ok {
				r.PacingRateMbps = v
			}
			if v, ok := r.TransportMeta["final_state"].(string); ok {
				r.FinalState = v
			}
			if v, ok := r.TransportMeta["failed_stage"].(string); ok {
				r.FailedStage = v
			}
			if v, ok := r.TransportMeta["tcp_state"].(string); ok {
				r.TCPState = v
			}
			if v, ok := r.TransportMeta["ca_state"].(string); ok {
				r.CAState = v
			}
		}
		out = append(out, r)
	}
	return out, nil
}

// CompareProbeResults aggregates raw probe records by (protocol, direction) so external MCP agents
// and the admin console can compare H1 / H2 / H3 handshake, RTT percentiles, tail latency, and loss.
func (s *Service) CompareProbeResults(ctx context.Context, taskID int64, sinceHours int, direction string) (CompareSummary, error) {
	if sinceHours <= 0 {
		sinceHours = 24
	}
	items, err := s.ListProbeResults(ctx, ProbeQuery{
		TaskID:         taskID,
		Direction:      direction,
		SinceHours:     sinceHours,
		IncludeSamples: true,
		Limit:          500,
	})
	if err != nil {
		return CompareSummary{}, err
	}
	type bucketKey struct{ proto, family, dir string }
	type acc struct {
		runs     int
		ok       int
		connects []float64
		tlss     []float64
		ttfbs    []float64
		rtts     []float64
		jitters  []float64
		throughs []float64
		losses   []float64
		retrans  int64
		errKinds map[string]int
	}
	buckets := make(map[bucketKey]*acc)
	for _, it := range items {
		k := bucketKey{proto: it.Protocol, family: it.IPFamily, dir: it.Direction}
		a := buckets[k]
		if a == nil {
			a = &acc{errKinds: make(map[string]int)}
			buckets[k] = a
		}
		a.runs++
		if it.Success {
			a.ok++
			if it.ConnectMS > 0 {
				a.connects = append(a.connects, it.ConnectMS)
			}
			if it.TLSMS > 0 {
				a.tlss = append(a.tlss, it.TLSMS)
			}
			if it.TTFBMS > 0 {
				a.ttfbs = append(a.ttfbs, it.TTFBMS)
			}
			if len(it.RTTSamplesMS) > 0 {
				a.rtts = append(a.rtts, it.RTTSamplesMS...)
			} else if it.RTTMS > 0 {
				a.rtts = append(a.rtts, it.RTTMS)
			}
			if it.RTTJitterMS > 0 {
				a.jitters = append(a.jitters, it.RTTJitterMS)
			}
			if it.ThroughputMbps > 0 {
				a.throughs = append(a.throughs, it.ThroughputMbps)
			}
			a.losses = append(a.losses, it.LossRate)
			a.retrans += it.Retransmits
		} else {
			ek := it.ErrorKind
			if ek == "" {
				ek = "error"
			}
			a.errKinds[ek]++
		}
	}

	keys := make([]bucketKey, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].dir != keys[j].dir {
			return keys[i].dir < keys[j].dir
		}
		if keys[i].family != keys[j].family {
			return keys[i].family < keys[j].family
		}
		return keys[i].proto < keys[j].proto
	})

	groups := make([]ProtocolComparison, 0, len(keys))
	for _, k := range keys {
		a := buckets[k]
		p50 := percentile(a.rtts, 50)
		p95 := percentile(a.rtts, 95)
		p99 := percentile(a.rtts, 99)
		tail := 0.0
		if p50 > 0 && p99 > 0 {
			tail = round2(p99 / p50)
		}
		minV, maxV := minMax(a.rtts)
		sr := 0.0
		if a.runs > 0 {
			sr = round2(float64(a.ok) * 100.0 / float64(a.runs))
		}
		var errs map[string]int
		if len(a.errKinds) > 0 {
			errs = a.errKinds
		}
		groups = append(groups, ProtocolComparison{
			Protocol:       k.proto,
			ProtocolLabel:  protocolLabel(k.proto),
			IPFamily:       k.family,
			Direction:      k.dir,
			Runs:           a.runs,
			SuccessRuns:    a.ok,
			SuccessRate:    sr,
			AvgConnectMS:   round2(avg(a.connects)),
			P95ConnectMS:   round2(percentile(a.connects, 95)),
			AvgTLSMS:       round2(avg(a.tlss)),
			AvgTTFBMS:      round2(avg(a.ttfbs)),
			P95TTFBMS:      round2(percentile(a.ttfbs, 95)),
			RTTMinMS:       round2(minV),
			RTTAvgMS:       round2(avg(a.rtts)),
			RTTP50MS:       round2(p50),
			RTTP95MS:       round2(p95),
			RTTP99MS:       round2(p99),
			RTTMaxMS:       round2(maxV),
			TailRatio:      tail,
			AvgJitterMS:    round2(avg(a.jitters)),
			AvgThroughput:  round2(avg(a.throughs)),
			AvgLossRate:    round4(avg(a.losses)),
			TotalRetrans:   a.retrans,
			SampleCount:    len(a.rtts),
			ErrorBreakdown: errs,
		})
	}
	return CompareSummary{
		TaskID:     taskID,
		SinceHours: sinceHours,
		Direction:  direction,
		TotalRuns:  len(items),
		Groups:     groups,
	}, nil
}

func avg(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	var sum float64
	for _, v := range vals {
		sum += v
	}
	return sum / float64(len(vals))
}

func minMax(vals []float64) (float64, float64) {
	if len(vals) == 0 {
		return 0, 0
	}
	lo, hi := vals[0], vals[0]
	for _, v := range vals[1:] {
		if v < lo {
			lo = v
		}
		if v > hi {
			hi = v
		}
	}
	return lo, hi
}

func percentile(vals []float64, p float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := append([]float64(nil), vals...)
	sort.Float64s(cp)
	if len(cp) == 1 {
		return cp[0]
	}
	idx := (p / 100.0) * float64(len(cp)-1)
	lo := int(math.Floor(idx))
	hi := int(math.Ceil(idx))
	if lo == hi {
		return cp[lo]
	}
	frac := idx - float64(lo)
	return cp[lo]*(1-frac) + cp[hi]*frac
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func round4(v float64) float64 {
	return math.Round(v*10000) / 10000
}
