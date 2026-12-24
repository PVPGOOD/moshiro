package metrics

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const (
	RetentionDays = 90
	HourSeconds   = 3600
	MaxWindowSec  = RetentionDays * 86400
)

const schema = `
CREATE TABLE IF NOT EXISTS node_telemetry_hourly (
	node_id INTEGER NOT NULL,
	bucket_ts INTEGER NOT NULL,
	sample_count INTEGER NOT NULL DEFAULT 0,
	cpu_sum REAL NOT NULL DEFAULT 0,
	cpu_min REAL NOT NULL DEFAULT 0,
	cpu_max REAL NOT NULL DEFAULT 0,
	mem_sum REAL NOT NULL DEFAULT 0,
	mem_min REAL NOT NULL DEFAULT 0,
	mem_max REAL NOT NULL DEFAULT 0,
	disk_sum REAL NOT NULL DEFAULT 0,
	disk_min REAL NOT NULL DEFAULT 0,
	disk_max REAL NOT NULL DEFAULT 0,
	proc_sum INTEGER NOT NULL DEFAULT 0,
	proc_max INTEGER NOT NULL DEFAULT 0,
	net_rx_sum REAL NOT NULL DEFAULT 0,
	net_rx_max REAL NOT NULL DEFAULT 0,
	net_tx_sum REAL NOT NULL DEFAULT 0,
	net_tx_max REAL NOT NULL DEFAULT 0,
	PRIMARY KEY (node_id, bucket_ts)
);
CREATE INDEX IF NOT EXISTS idx_telemetry_hourly_ts ON node_telemetry_hourly(bucket_ts);

CREATE TABLE IF NOT EXISTS probe_history (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	attempt_id TEXT NOT NULL,
	task_id INTEGER NOT NULL DEFAULT 0,
	protocol TEXT NOT NULL,
	ip_family TEXT NOT NULL DEFAULT 'ipv4',
	direction TEXT NOT NULL DEFAULT 'a_to_b',
	success INTEGER NOT NULL DEFAULT 0,
	http_status INTEGER NOT NULL DEFAULT 0,
	error_kind TEXT NOT NULL DEFAULT 'ok',
	connect_ms REAL NOT NULL DEFAULT 0,
	tls_ms REAL NOT NULL DEFAULT 0,
	ttfb_ms REAL NOT NULL DEFAULT 0,
	rtt_p50_ms REAL NOT NULL DEFAULT 0,
	rtt_p95_ms REAL NOT NULL DEFAULT 0,
	rtt_p99_ms REAL NOT NULL DEFAULT 0,
	rtt_max_ms REAL NOT NULL DEFAULT 0,
	tail_ratio REAL NOT NULL DEFAULT 0,
	throughput_mbps REAL NOT NULL DEFAULT 0,
	loss_rate REAL NOT NULL DEFAULT 0,
	retransmits INTEGER NOT NULL DEFAULT 0,
	ts INTEGER NOT NULL,
	UNIQUE(attempt_id, protocol, ip_family, direction)
);
CREATE INDEX IF NOT EXISTS idx_probe_history_task_ts ON probe_history(task_id, ts);
CREATE INDEX IF NOT EXISTS idx_probe_history_ts ON probe_history(ts);
`

type TelemetrySample struct {
	NodeID           int64
	TS               int64
	CPUPercent       float64
	MemPercent       float64
	DiskPercent      float64
	ProcessCount     int
	NetRxBytesPerSec uint64
	NetTxBytesPerSec uint64
}

type TelemetryPoint struct {
	TS          int64    `json:"ts"`
	Samples     int      `json:"samples"`
	CPUAvg      *float64 `json:"cpu_avg,omitempty"`
	CPUMin      *float64 `json:"cpu_min,omitempty"`
	CPUMax      *float64 `json:"cpu_max,omitempty"`
	MemAvg      *float64 `json:"mem_avg,omitempty"`
	MemMin      *float64 `json:"mem_min,omitempty"`
	MemMax      *float64 `json:"mem_max,omitempty"`
	DiskAvg     *float64 `json:"disk_avg,omitempty"`
	DiskMin     *float64 `json:"disk_min,omitempty"`
	DiskMax     *float64 `json:"disk_max,omitempty"`
	NetRxAvgBps *float64 `json:"net_rx_avg_bps,omitempty"`
	NetRxMaxBps *float64 `json:"net_rx_max_bps,omitempty"`
	NetTxAvgBps *float64 `json:"net_tx_avg_bps,omitempty"`
	NetTxMaxBps *float64 `json:"net_tx_max_bps,omitempty"`
	ProcessAvg  *float64 `json:"process_avg,omitempty"`
	ProcessMax  *int     `json:"process_max,omitempty"`
}

type ProbeSample struct {
	AttemptID      string
	TaskID         int64
	Protocol       string
	IPFamily       string
	Direction      string
	Success        bool
	HTTPStatus     int
	ErrorKind      string
	ConnectMS      float64
	TLSMS          float64
	TTFBMS         float64
	RTTP50MS       float64
	RTTP95MS       float64
	RTTP99MS       float64
	RTTMaxMS       float64
	TailRatio      float64
	ThroughputMbps float64
	LossRate       float64
	Retransmits    int64
	TS             int64
}

type ProbeBucket struct {
	TS             int64   `json:"ts"`
	Protocol       string  `json:"protocol"`
	Direction      string  `json:"direction"`
	Runs           int     `json:"runs"`
	SuccessRuns    int     `json:"success_runs"`
	SuccessRate    float64 `json:"success_rate"`
	ConnectMS      float64 `json:"connect_ms"`
	TTFBMS         float64 `json:"ttfb_ms"`
	RTTP50MS       float64 `json:"rtt_p50_ms"`
	RTTP95MS       float64 `json:"rtt_p95_ms"`
	RTTP99MS       float64 `json:"rtt_p99_ms"`
	RTTMaxMS       float64 `json:"rtt_max_ms"`
	ThroughputMbps float64 `json:"throughput_mbps"`
	LossRate       float64 `json:"loss_rate"`
	Retransmits    int64   `json:"retransmits"`
}

type ProbeScatter struct {
	TS             int64   `json:"ts"`
	Protocol       string  `json:"protocol"`
	Direction      string  `json:"direction"`
	Success        bool    `json:"success"`
	ErrorKind      string  `json:"error_kind,omitempty"`
	RTTP50MS       float64 `json:"rtt_p50_ms"`
	RTTP99MS       float64 `json:"rtt_p99_ms"`
	ThroughputMbps float64 `json:"throughput_mbps"`
}

// Store manages the independent 90-day time-series SQLite database (data/metrics.db).
type Store struct {
	db     *sql.DB
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func Open(path string) (*Store, error) {
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, err
		}
		_ = f.Close()
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA busy_timeout = 5000; PRAGMA journal_mode = WAL; PRAGMA synchronous = NORMAL;` + schema); err != nil {
		db.Close()
		return nil, err
	}
	for _, col := range []string{"net_rx_sum", "net_rx_max", "net_tx_sum", "net_tx_max"} {
		_, _ = db.Exec(`ALTER TABLE node_telemetry_hourly ADD COLUMN ` + col + ` REAL NOT NULL DEFAULT 0`)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Store{db: db, cancel: cancel}
	s.wg.Add(1)
	go s.pruneLoop(ctx)
	return s, nil
}

func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	if s.cancel != nil {
		s.cancel()
	}
	s.wg.Wait()
	return s.db.Close()
}

func (s *Store) pruneLoop(ctx context.Context) {
	defer s.wg.Done()
	s.Prune(ctx, time.Now().UTC())
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			s.Prune(ctx, now.UTC())
		}
	}
}

func (s *Store) Prune(ctx context.Context, now time.Time) {
	cutoff := now.Unix() - MaxWindowSec
	_, _ = s.db.ExecContext(ctx, `DELETE FROM node_telemetry_hourly WHERE bucket_ts < ?`, cutoff)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM probe_history WHERE ts < ?`, cutoff)
}

func truncateHour(ts int64) int64 {
	if ts <= 0 {
		ts = time.Now().UTC().Unix()
	}
	return ts - (ts % HourSeconds)
}

// ClampRange normalizes [from, to] to hour boundaries within the 90-day retention window.
func ClampRange(from, to int64, defaultDays int) (int64, int64) {
	now := time.Now().UTC().Unix()
	nowHour := truncateHour(now) + HourSeconds
	minTS := nowHour - MaxWindowSec
	if defaultDays <= 0 || defaultDays > RetentionDays {
		defaultDays = 30
	}
	if to <= 0 || to > nowHour {
		to = nowHour
	}
	if from <= 0 {
		from = to - int64(defaultDays)*86400
	}
	if from < minTS {
		from = minTS
	}
	if to <= from {
		to = from + 6*HourSeconds
		if to > nowHour {
			to = nowHour
			from = max64(minTS, to-6*HourSeconds)
		}
	}
	from = truncateHour(from)
	if to%HourSeconds != 0 {
		to = truncateHour(to) + HourSeconds
	}
	return from, to
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func (s *Store) RecordTelemetry(ctx context.Context, sample TelemetrySample) error {
	if s == nil || sample.NodeID <= 0 {
		return nil
	}
	bucket := truncateHour(sample.TS)
	rx := float64(sample.NetRxBytesPerSec)
	tx := float64(sample.NetTxBytesPerSec)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO node_telemetry_hourly (
			node_id, bucket_ts, sample_count,
			cpu_sum, cpu_min, cpu_max,
			mem_sum, mem_min, mem_max,
			disk_sum, disk_min, disk_max,
			proc_sum, proc_max,
			net_rx_sum, net_rx_max, net_tx_sum, net_tx_max
		) VALUES (?, ?, 1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(node_id, bucket_ts) DO UPDATE SET
			sample_count = sample_count + 1,
			cpu_sum = cpu_sum + excluded.cpu_sum,
			cpu_min = MIN(cpu_min, excluded.cpu_min),
			cpu_max = MAX(cpu_max, excluded.cpu_max),
			mem_sum = mem_sum + excluded.mem_sum,
			mem_min = MIN(mem_min, excluded.mem_min),
			mem_max = MAX(mem_max, excluded.mem_max),
			disk_sum = disk_sum + excluded.disk_sum,
			disk_min = MIN(disk_min, excluded.disk_min),
			disk_max = MAX(disk_max, excluded.disk_max),
			proc_sum = proc_sum + excluded.proc_sum,
			proc_max = MAX(proc_max, excluded.proc_max),
			net_rx_sum = net_rx_sum + excluded.net_rx_sum,
			net_rx_max = MAX(net_rx_max, excluded.net_rx_max),
			net_tx_sum = net_tx_sum + excluded.net_tx_sum,
			net_tx_max = MAX(net_tx_max, excluded.net_tx_max)
	`, sample.NodeID, bucket,
		sample.CPUPercent, sample.CPUPercent, sample.CPUPercent,
		sample.MemPercent, sample.MemPercent, sample.MemPercent,
		sample.DiskPercent, sample.DiskPercent, sample.DiskPercent,
		sample.ProcessCount, sample.ProcessCount,
		rx, rx, tx, tx)
	return err
}

func (s *Store) QueryTelemetry(ctx context.Context, nodeID, fromTS, toTS int64, includeCPU, includeMem, includeDisk, includeNet, includeProc bool) ([]TelemetryPoint, error) {
	if s == nil {
		return []TelemetryPoint{}, nil
	}
	if !includeCPU && !includeMem && !includeDisk && !includeNet && !includeProc {
		return []TelemetryPoint{}, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT bucket_ts, sample_count,
		       cpu_sum, cpu_min, cpu_max,
		       mem_sum, mem_min, mem_max,
		       disk_sum, disk_min, disk_max,
		       proc_sum, proc_max,
		       net_rx_sum, net_rx_max, net_tx_sum, net_tx_max
		FROM node_telemetry_hourly
		WHERE node_id = ? AND bucket_ts >= ? AND bucket_ts <= ?
		ORDER BY bucket_ts ASC
	`, nodeID, fromTS, toTS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TelemetryPoint{}
	for rows.Next() {
		var ts int64
		var count, procSum, procMax int
		var cpuSum, cpuMin, cpuMax, memSum, memMin, memMax, diskSum, diskMin, diskMax, rxSum, rxMax, txSum, txMax float64
		if err := rows.Scan(&ts, &count, &cpuSum, &cpuMin, &cpuMax, &memSum, &memMin, &memMax, &diskSum, &diskMin, &diskMax, &procSum, &procMax, &rxSum, &rxMax, &txSum, &txMax); err != nil {
			return nil, err
		}
		if count <= 0 {
			count = 1
		}
		pt := TelemetryPoint{TS: ts, Samples: count}
		if includeCPU {
			avg := round1(cpuSum / float64(count))
			lo, hi := round1(cpuMin), round1(cpuMax)
			pt.CPUAvg, pt.CPUMin, pt.CPUMax = &avg, &lo, &hi
		}
		if includeMem {
			avg := round1(memSum / float64(count))
			lo, hi := round1(memMin), round1(memMax)
			pt.MemAvg, pt.MemMin, pt.MemMax = &avg, &lo, &hi
		}
		if includeDisk {
			avg := round1(diskSum / float64(count))
			lo, hi := round1(diskMin), round1(diskMax)
			pt.DiskAvg, pt.DiskMin, pt.DiskMax = &avg, &lo, &hi
		}
		if includeNet {
			ra, rm := round1(rxSum/float64(count)), round1(rxMax)
			ta, tm := round1(txSum/float64(count)), round1(txMax)
			pt.NetRxAvgBps, pt.NetRxMaxBps = &ra, &rm
			pt.NetTxAvgBps, pt.NetTxMaxBps = &ta, &tm
		}
		if includeProc {
			avg := round1(float64(procSum) / float64(count))
			pm := procMax
			pt.ProcessAvg, pt.ProcessMax = &avg, &pm
		}
		out = append(out, pt)
	}
	return out, nil
}

// ActiveTelemetryDays returns distinct UTC dates (YYYY-MM-DD) within the 90-day window that have telemetry data.
func (s *Store) ActiveTelemetryDays(ctx context.Context, nodeID int64) ([]string, error) {
	if s == nil {
		return []string{}, nil
	}
	cutoff := time.Now().UTC().Unix() - MaxWindowSec
	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT strftime('%Y-%m-%d', bucket_ts, 'unixepoch') AS d
		FROM node_telemetry_hourly
		WHERE node_id = ? AND bucket_ts >= ?
		ORDER BY d ASC
	`, nodeID, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err == nil && d != "" {
			out = append(out, d)
		}
	}
	return out, nil
}

// ActiveProbeDays returns distinct UTC dates (YYYY-MM-DD) within the 90-day window that have probe records.
func (s *Store) ActiveProbeDays(ctx context.Context, taskID int64) ([]string, error) {
	if s == nil {
		return []string{}, nil
	}
	cutoff := time.Now().UTC().Unix() - MaxWindowSec
	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT strftime('%Y-%m-%d', ts, 'unixepoch') AS d
		FROM probe_history
		WHERE task_id = ? AND ts >= ?
		ORDER BY d ASC
	`, taskID, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err == nil && d != "" {
			out = append(out, d)
		}
	}
	return out, nil
}

func (s *Store) RecordProbe(ctx context.Context, sample ProbeSample) error {
	if s == nil || strings.TrimSpace(sample.AttemptID) == "" {
		return nil
	}
	ts := sample.TS
	if ts <= 0 {
		ts = time.Now().UTC().Unix()
	}
	okInt := 0
	if sample.Success {
		okInt = 1
	}
	ipFamily := strings.TrimSpace(sample.IPFamily)
	if ipFamily == "" {
		ipFamily = "ipv4"
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO probe_history (
			attempt_id, task_id, protocol, ip_family, direction,
			success, http_status, error_kind,
			connect_ms, tls_ms, ttfb_ms,
			rtt_p50_ms, rtt_p95_ms, rtt_p99_ms, rtt_max_ms, tail_ratio,
			throughput_mbps, loss_rate, retransmits, ts
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, sample.AttemptID, sample.TaskID, sample.Protocol, ipFamily, sample.Direction,
		okInt, sample.HTTPStatus, sample.ErrorKind,
		sample.ConnectMS, sample.TLSMS, sample.TTFBMS,
		sample.RTTP50MS, sample.RTTP95MS, sample.RTTP99MS, sample.RTTMaxMS, sample.TailRatio,
		sample.ThroughputMbps, sample.LossRate, sample.Retransmits, ts)
	return err
}

func (s *Store) QueryProbeSeries(ctx context.Context, taskID, fromTS, toTS int64, direction string) ([]ProbeBucket, []ProbeScatter, error) {
	if s == nil {
		return []ProbeBucket{}, []ProbeScatter{}, nil
	}
	query := `
		SELECT protocol, direction, success, error_kind,
		       connect_ms, ttfb_ms, rtt_p50_ms, rtt_p95_ms, rtt_p99_ms, rtt_max_ms,
		       throughput_mbps, loss_rate, retransmits, ts
		FROM probe_history
		WHERE task_id = ? AND ts >= ? AND ts <= ?`
	args := []any{taskID, fromTS, toTS}
	if d := strings.TrimSpace(direction); d != "" {
		query += ` AND direction = ?`
		args = append(args, d)
	}
	query += ` ORDER BY ts ASC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	type key struct {
		bucket int64
		proto  string
		dir    string
	}
	type acc struct {
		runs       int
		ok         int
		connSum    float64
		ttfbSum    float64
		p50Sum     float64
		p95Sum     float64
		p99Max     float64
		maxRTT     float64
		tpSum      float64
		lossSum    float64
		retransSum int64
	}
	buckets := make(map[key]*acc)
	var scatter []ProbeScatter

	for rows.Next() {
		var proto, dir, errKind string
		var okInt int
		var connMS, ttfbMS, p50, p95, p99, maxR, tp, loss float64
		var retrans, ts int64
		if err := rows.Scan(&proto, &dir, &okInt, &errKind, &connMS, &ttfbMS, &p50, &p95, &p99, &maxR, &tp, &loss, &retrans, &ts); err != nil {
			return nil, nil, err
		}
		ok := okInt != 0
		k := key{bucket: truncateHour(ts), proto: proto, dir: dir}
		a := buckets[k]
		if a == nil {
			a = &acc{}
			buckets[k] = a
		}
		a.runs++
		if ok {
			a.ok++
			a.connSum += connMS
			a.ttfbSum += ttfbMS
			a.p50Sum += p50
			a.p95Sum += p95
			if p99 > a.p99Max {
				a.p99Max = p99
			}
			if maxR > a.maxRTT {
				a.maxRTT = maxR
			}
			a.tpSum += tp
			a.lossSum += loss
			a.retransSum += retrans
		}
		scatter = append(scatter, ProbeScatter{
			TS:             ts,
			Protocol:       proto,
			Direction:      dir,
			Success:        ok,
			ErrorKind:      errKind,
			RTTP50MS:       round2(p50),
			RTTP99MS:       round2(p99),
			ThroughputMbps: round2(tp),
		})
	}

	keys := make([]key, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].bucket != keys[j].bucket {
			return keys[i].bucket < keys[j].bucket
		}
		if keys[i].proto != keys[j].proto {
			return keys[i].proto < keys[j].proto
		}
		return keys[i].dir < keys[j].dir
	})

	series := make([]ProbeBucket, 0, len(keys))
	for _, k := range keys {
		a := buckets[k]
		sr := 0.0
		if a.runs > 0 {
			sr = round2(float64(a.ok) * 100.0 / float64(a.runs))
		}
		denom := float64(a.ok)
		if denom == 0 {
			denom = 1
		}
		series = append(series, ProbeBucket{
			TS:             k.bucket,
			Protocol:       k.proto,
			Direction:      k.dir,
			Runs:           a.runs,
			SuccessRuns:    a.ok,
			SuccessRate:    sr,
			ConnectMS:      round2(a.connSum / denom),
			TTFBMS:         round2(a.ttfbSum / denom),
			RTTP50MS:       round2(a.p50Sum / denom),
			RTTP95MS:       round2(a.p95Sum / denom),
			RTTP99MS:       round2(a.p99Max),
			RTTMaxMS:       round2(a.maxRTT),
			ThroughputMbps: round2(a.tpSum / denom),
			LossRate:       round4(a.lossSum / denom),
			Retransmits:    a.retransSum,
		})
	}

	// Cap raw scatter points to keep payload lightweight while preserving tail spikes & errors.
	if len(scatter) > 480 {
		step := len(scatter) / 480
		if step < 1 {
			step = 1
		}
		trimmed := make([]ProbeScatter, 0, 480)
		for i, pt := range scatter {
			if !pt.Success || i%step == 0 || i == len(scatter)-1 {
				trimmed = append(trimmed, pt)
			}
		}
		scatter = trimmed
	}
	return series, scatter, nil
}

func round1(v float64) float64 { return float64(int64(v*10+0.5)) / 10 }
func round2(v float64) float64 { return float64(int64(v*100+0.5)) / 100 }
func round4(v float64) float64 { return float64(int64(v*10000+0.5)) / 10000 }
