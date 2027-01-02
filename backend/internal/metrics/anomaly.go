package metrics

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/json"
	"io"
	"time"
)

// AnomalyTick stores a compact 1-second observation inside an anomaly event's replay window.
type AnomalyTick struct {
	TS               int64   `json:"ts"`
	CPUPercent       float64 `json:"cpu"`
	CPUUserPct       float64 `json:"cpu_user,omitempty"`
	CPUSysPct        float64 `json:"cpu_sys,omitempty"`
	CPUSoftIRQPct    float64 `json:"cpu_softirq,omitempty"`
	CPUIOWaitPct     float64 `json:"cpu_iowait,omitempty"`
	CPUStealPct      float64 `json:"cpu_steal,omitempty"`
	CPUFreqMHz       float64 `json:"cpu_freq_mhz,omitempty"`
	MemPercent       float64 `json:"mem"`
	DiskPercent      float64 `json:"disk"`
	ProcessCount     int     `json:"proc,omitempty"`
	NetRxBytesPerSec uint64  `json:"rx"`
	NetTxBytesPerSec uint64  `json:"tx"`
}

// AnomalyEvent persists a spike, sustained high load, or sawtooth oscillation event
// along with CPU breakdown, PSI, Top-K processes, and a zlib-compressed 1s tick slice (90d replay).
type AnomalyEvent struct {
	ID            int64         `json:"id,omitempty"`
	NodeID        int64         `json:"-"`
	TS            int64         `json:"ts"`
	TimeISO       string        `json:"time_iso,omitempty"`
	Kind          string        `json:"kind"`
	KindLabel     string        `json:"kind_label,omitempty"`
	Severity      string        `json:"severity"`
	Reason        string        `json:"reason"`
	PeakValue     float64       `json:"peak_value"`
	CPUPct        float64       `json:"cpu_pct"`
	CPUUserPct    float64       `json:"cpu_user_pct,omitempty"`
	CPUSysPct     float64       `json:"cpu_sys_pct,omitempty"`
	CPUSoftIRQPct float64       `json:"cpu_softirq_pct,omitempty"`
	CPUIOWaitPct  float64       `json:"cpu_iowait_pct,omitempty"`
	CPUStealPct   float64       `json:"cpu_steal_pct,omitempty"`
	MemPct        float64       `json:"mem_pct"`
	DiskPct       float64       `json:"disk_pct"`
	Load1         float64       `json:"load1,omitempty"`
	PSICPUSome10  float64       `json:"psi_cpu_some10,omitempty"`
	PSIMemSome10  float64       `json:"psi_mem_some10,omitempty"`
	PSIIOSome10   float64       `json:"psi_io_some10,omitempty"`
	DiskAwaitMS   float64       `json:"disk_await_ms,omitempty"`
	DiskFsyncMS   float64       `json:"disk_fsync_ms,omitempty"`
	MemLatNS      float64       `json:"mem_lat_ns,omitempty"`
	Processes     []ProcEntry   `json:"processes,omitempty"`
	RawTicks      []AnomalyTick `json:"raw_ticks,omitempty"`
}

func compressTicks(ticks []AnomalyTick) []byte {
	if len(ticks) == 0 {
		return nil
	}
	raw, err := json.Marshal(ticks)
	if err != nil {
		return nil
	}
	var buf bytes.Buffer
	zw, err := zlib.NewWriterLevel(&buf, zlib.BestSpeed)
	if err != nil {
		return nil
	}
	_, _ = zw.Write(raw)
	_ = zw.Close()
	return buf.Bytes()
}

func decompressTicks(blob []byte) []AnomalyTick {
	if len(blob) == 0 {
		return nil
	}
	zr, err := zlib.NewReader(bytes.NewReader(blob))
	if err != nil {
		return nil
	}
	defer zr.Close()
	raw, err := io.ReadAll(io.LimitReader(zr, 512*1024))
	if err != nil {
		return nil
	}
	var out []AnomalyTick
	if json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return out
}

// AnomalyKindLabel maps anomaly kind codes to canonical Chinese labels.
func AnomalyKindLabel(kind string) string {
	switch kind {
	case "cpu_high":
		return "CPU 尖峰"
	case "cpu_sustained_high":
		return "CPU 持续高负载"
	case "cpu_oscillation":
		return "CPU 剧烈起伏震荡"
	case "steal_high":
		return "母鸡 Steal 抢占"
	case "iowait_high":
		return "IO 等待飙升"
	case "mem_high":
		return "内存高占用"
	case "disk_slow":
		return "磁盘高延迟"
	default:
		return kind
	}
}

// WindowActivity summarizes self-generated probe/diag tasks that overlapped a troubleshooting window.
type WindowActivity struct {
	Kind     string  `json:"kind"` // probe | diag
	TS       int64   `json:"ts"`
	TimeISO  string  `json:"time_iso"`
	Detail   string  `json:"detail"`
	Duration float64 `json:"duration_ms,omitempty"`
	Success  bool    `json:"success"`
}

// RecordAnomalyEvent inserts one anomaly event (with compressed 1s replay slice) into node_anomaly_events.
func (s *Store) RecordAnomalyEvent(ctx context.Context, ev AnomalyEvent) (int64, error) {
	if s == nil || ev.NodeID <= 0 {
		return 0, nil
	}
	if ev.TS <= 0 {
		ev.TS = time.Now().UTC().Unix()
	}
	procsJSON := "[]"
	if len(ev.Processes) > 0 && s.allowProcesses(ctx, ev.NodeID) {
		if b, err := json.Marshal(historyEntries(ev.Processes)); err == nil {
			procsJSON = string(b)
		}
	}
	ticksBlob := compressTicks(ev.RawTicks)
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO node_anomaly_events (
			node_id, ts, kind, severity, reason, peak_value,
			cpu_pct, cpu_user_pct, cpu_sys_pct, cpu_softirq_pct, cpu_iowait_pct, cpu_steal_pct,
			mem_pct, disk_pct, load1,
			psi_cpu_some10, psi_mem_some10, psi_io_some10,
			disk_await_ms, disk_fsync_ms, mem_lat_ns,
			procs_json, raw_ticks_blob
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		ev.NodeID, ev.TS, ev.Kind, ev.Severity, ev.Reason, ev.PeakValue,
		ev.CPUPct, ev.CPUUserPct, ev.CPUSysPct, ev.CPUSoftIRQPct, ev.CPUIOWaitPct, ev.CPUStealPct,
		ev.MemPct, ev.DiskPct, ev.Load1,
		ev.PSICPUSome10, ev.PSIMemSome10, ev.PSIIOSome10,
		ev.DiskAwaitMS, ev.DiskFsyncMS, ev.MemLatNS,
		procsJSON, ticksBlob,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// QueryAnomalyEvents lists anomaly events in descending timestamp order.
func (s *Store) QueryAnomalyEvents(ctx context.Context, nodeID, fromTS, toTS int64, kind string, limit int) ([]AnomalyEvent, error) {
	if s == nil {
		return []AnomalyEvent{}, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 30
	}
	query := `
		SELECT id, node_id, ts, kind, severity, reason, peak_value,
		       cpu_pct, cpu_user_pct, cpu_sys_pct, cpu_softirq_pct, cpu_iowait_pct, cpu_steal_pct,
		       mem_pct, disk_pct, load1,
		       psi_cpu_some10, psi_mem_some10, psi_io_some10,
		       disk_await_ms, disk_fsync_ms, mem_lat_ns,
		       procs_json, raw_ticks_blob
		FROM node_anomaly_events
		WHERE 1=1`
	var args []any
	if nodeID > 0 {
		query += ` AND node_id = ?`
		args = append(args, nodeID)
	}
	if fromTS > 0 {
		query += ` AND ts >= ?`
		args = append(args, fromTS)
	}
	if toTS > 0 {
		query += ` AND ts <= ?`
		args = append(args, toTS)
	}
	if kind != "" {
		query += ` AND kind = ?`
		args = append(args, kind)
	}
	query += ` ORDER BY ts DESC, id DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []AnomalyEvent
	for rows.Next() {
		var ev AnomalyEvent
		var procsJSON string
		var ticksBlob []byte
		if err := rows.Scan(
			&ev.ID, &ev.NodeID, &ev.TS, &ev.Kind, &ev.Severity, &ev.Reason, &ev.PeakValue,
			&ev.CPUPct, &ev.CPUUserPct, &ev.CPUSysPct, &ev.CPUSoftIRQPct, &ev.CPUIOWaitPct, &ev.CPUStealPct,
			&ev.MemPct, &ev.DiskPct, &ev.Load1,
			&ev.PSICPUSome10, &ev.PSIMemSome10, &ev.PSIIOSome10,
			&ev.DiskAwaitMS, &ev.DiskFsyncMS, &ev.MemLatNS,
			&procsJSON, &ticksBlob,
		); err != nil {
			return nil, err
		}
		ev.KindLabel = AnomalyKindLabel(ev.Kind)
		ev.TimeISO = time.Unix(ev.TS, 0).UTC().Format(time.RFC3339)
		if procsJSON != "" && procsJSON != "[]" && s.allowProcesses(ctx, ev.NodeID) {
			_ = json.Unmarshal([]byte(procsJSON), &ev.Processes)
			ev.Processes = historyEntries(ev.Processes)
		}
		if len(ticksBlob) > 0 {
			ev.RawTicks = decompressTicks(ticksBlob)
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// QueryWindowActivity returns probe_history and diag_history executions overlapping [fromTS, toTS]
// so root-cause analysis can immediately identify self-generated load from Moshiro.
func (s *Store) QueryWindowActivity(ctx context.Context, fromTS, toTS int64, limit int) ([]WindowActivity, error) {
	if s == nil {
		return nil, nil
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	var out []WindowActivity
	pRows, err := s.db.QueryContext(ctx, `
		SELECT ts, protocol, ip_family, direction, success, throughput_mbps, rtt_p50_ms
		FROM probe_history
		WHERE ts >= ? AND ts <= ?
		ORDER BY ts DESC LIMIT ?
	`, fromTS, toTS, limit)
	if err == nil {
		for pRows.Next() {
			var ts int64
			var okInt int
			var proto, fam, dir string
			var tp, rtt float64
			if pRows.Scan(&ts, &proto, &fam, &dir, &okInt, &tp, &rtt) == nil {
				out = append(out, WindowActivity{
					Kind:     "probe",
					TS:       ts,
					TimeISO:  time.Unix(ts, 0).UTC().Format(time.RFC3339),
					Detail:   proto + "/" + fam + " " + dir,
					Duration: rtt,
					Success:  okInt != 0,
				})
			}
		}
		pRows.Close()
	}
	dRows, err := s.db.QueryContext(ctx, `
		SELECT ts, kind, ip_family, success, total_ms
		FROM diag_history
		WHERE ts >= ? AND ts <= ?
		ORDER BY ts DESC LIMIT ?
	`, fromTS, toTS, limit)
	if err == nil {
		for dRows.Next() {
			var ts int64
			var okInt int
			var kind, fam string
			var totalMS float64
			if dRows.Scan(&ts, &kind, &fam, &okInt, &totalMS) == nil {
				out = append(out, WindowActivity{
					Kind:     "diag",
					TS:       ts,
					TimeISO:  time.Unix(ts, 0).UTC().Format(time.RFC3339),
					Detail:   kind + "/" + fam,
					Duration: totalMS,
					Success:  okInt != 0,
				})
			}
		}
		dRows.Close()
	}
	return out, nil
}
