package metrics

import (
	"context"
	"database/sql"
	"sort"
	"time"
)

// TrafficDelta records ingress/egress bytes consumed by Moshiro itself in one minute bucket.
// NodeID == 0 represents the Backend process; NodeID > 0 represents an Agent node.
type TrafficDelta struct {
	NodeID      int64
	TS          int64
	CtrlRawRx   int64
	CtrlRawTx   int64
	CtrlWireRx  int64
	CtrlWireTx  int64
	ProbeRx     int64
	ProbeTx     int64
	HTTPRx      int64
	HTTPTx      int64
	HostRxDelta int64
	HostTxDelta int64
}

type TrafficFootprintNode struct {
	NodeID       int64   `json:"node_id"`
	CtrlRawRx    int64   `json:"ctrl_raw_rx_bytes"`
	CtrlRawTx    int64   `json:"ctrl_raw_tx_bytes"`
	CtrlWireRx   int64   `json:"ctrl_wire_rx_bytes"`
	CtrlWireTx   int64   `json:"ctrl_wire_tx_bytes"`
	ProbeRx      int64   `json:"probe_rx_bytes"`
	ProbeTx      int64   `json:"probe_tx_bytes"`
	HTTPRx       int64   `json:"http_rx_bytes"`
	HTTPTx       int64   `json:"http_tx_bytes"`
	TotalRx      int64   `json:"total_rx_bytes"`
	TotalTx      int64   `json:"total_tx_bytes"`
	TotalBytes   int64   `json:"total_bytes"`
	HostRxBytes  int64   `json:"host_rx_bytes,omitempty"`
	HostTxBytes  int64   `json:"host_tx_bytes,omitempty"`
	HostSharePct float64 `json:"host_share_pct,omitempty"`
}

type TrafficFootprintSummary struct {
	From  int64                  `json:"from"`
	To    int64                  `json:"to"`
	Total TrafficFootprintNode   `json:"total"`
	Nodes []TrafficFootprintNode `json:"nodes"`
}

type TrafficFootprintPoint struct {
	TS         int64 `json:"ts"`
	CtrlRawRx  int64 `json:"ctrl_raw_rx_bytes"`
	CtrlRawTx  int64 `json:"ctrl_raw_tx_bytes"`
	CtrlWireRx int64 `json:"ctrl_wire_rx_bytes"`
	CtrlWireTx int64 `json:"ctrl_wire_tx_bytes"`
	ProbeRx    int64 `json:"probe_rx_bytes"`
	ProbeTx    int64 `json:"probe_tx_bytes"`
	HTTPRx     int64 `json:"http_rx_bytes"`
	HTTPTx     int64 `json:"http_tx_bytes"`
	TotalRx    int64 `json:"total_rx_bytes"`
	TotalTx    int64 `json:"total_tx_bytes"`
}

type TrafficQuota struct {
	NodeID       int64  `json:"node_id"`
	MaxDailyMB   int64  `json:"max_daily_mb"`
	MaxMonthlyMB int64  `json:"max_monthly_mb"`
	WarnPercent  int    `json:"warn_percent"`
	Action       string `json:"action"` // alert | pause_bulk | throttle_light
	UpdatedAt    string `json:"updated_at,omitempty"`
}

func (s *Store) RecordTrafficDelta(ctx context.Context, d TrafficDelta) error {
	if s == nil {
		return nil
	}
	if d.CtrlRawRx == 0 && d.CtrlRawTx == 0 && d.CtrlWireRx == 0 && d.CtrlWireTx == 0 &&
		d.ProbeRx == 0 && d.ProbeTx == 0 && d.HTTPRx == 0 && d.HTTPTx == 0 &&
		d.HostRxDelta == 0 && d.HostTxDelta == 0 {
		return nil
	}
	ts := d.TS
	if ts <= 0 {
		ts = time.Now().UTC().Unix()
	}
	return writeDelta(ctx, s.db, d, truncateMinute(ts))
}

func writeDelta(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, d TrafficDelta, bucket int64) error {
	_, err := db.ExecContext(ctx, `
		INSERT INTO node_traffic_minutely (
			node_id, bucket_ts,
			ctrl_raw_rx, ctrl_raw_tx, ctrl_wire_rx, ctrl_wire_tx,
			probe_rx, probe_tx, http_rx, http_tx,
			host_rx_delta, host_tx_delta
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(node_id, bucket_ts) DO UPDATE SET
			ctrl_raw_rx   = ctrl_raw_rx + excluded.ctrl_raw_rx,
			ctrl_raw_tx   = ctrl_raw_tx + excluded.ctrl_raw_tx,
			ctrl_wire_rx  = ctrl_wire_rx + excluded.ctrl_wire_rx,
			ctrl_wire_tx  = ctrl_wire_tx + excluded.ctrl_wire_tx,
			probe_rx      = probe_rx + excluded.probe_rx,
			probe_tx      = probe_tx + excluded.probe_tx,
			http_rx       = http_rx + excluded.http_rx,
			http_tx       = http_tx + excluded.http_tx,
			host_rx_delta = host_rx_delta + excluded.host_rx_delta,
			host_tx_delta = host_tx_delta + excluded.host_tx_delta
	`, d.NodeID, bucket,
		d.CtrlRawRx, d.CtrlRawTx, d.CtrlWireRx, d.CtrlWireTx,
		d.ProbeRx, d.ProbeTx, d.HTTPRx, d.HTTPTx,
		d.HostRxDelta, d.HostTxDelta)
	return err
}

func finalizeFootprint(n *TrafficFootprintNode) {
	ctrlRx := n.CtrlWireRx
	if ctrlRx == 0 {
		ctrlRx = n.CtrlRawRx
	}
	ctrlTx := n.CtrlWireTx
	if ctrlTx == 0 {
		ctrlTx = n.CtrlRawTx
	}
	n.TotalRx = ctrlRx + n.ProbeRx + n.HTTPRx
	n.TotalTx = ctrlTx + n.ProbeTx + n.HTTPTx
	n.TotalBytes = n.TotalRx + n.TotalTx
	hostTot := n.HostRxBytes + n.HostTxBytes
	if hostTot > 0 {
		n.HostSharePct = round2(float64(n.TotalBytes) * 100.0 / float64(hostTot))
	}
}

func (s *Store) QueryTrafficFootprintSummary(ctx context.Context, nodeIDs []int64, fromTS, toTS int64) (TrafficFootprintSummary, error) {
	res := TrafficFootprintSummary{From: fromTS, To: toTS, Nodes: []TrafficFootprintNode{}}
	if s == nil {
		return res, nil
	}
	query := `
		SELECT node_id,
		       SUM(ctrl_raw_rx), SUM(ctrl_raw_tx), SUM(ctrl_wire_rx), SUM(ctrl_wire_tx),
		       SUM(probe_rx), SUM(probe_tx), SUM(http_rx), SUM(http_tx),
		       SUM(host_rx_delta), SUM(host_tx_delta)
		FROM node_traffic_minutely
		WHERE bucket_ts >= ? AND bucket_ts <= ?`
	args := []any{truncateMinute(fromTS), toTS}
	if len(nodeIDs) > 0 {
		query += ` AND node_id IN (`
		for i, id := range nodeIDs {
			if i > 0 {
				query += `,`
			}
			query += `?`
			args = append(args, id)
		}
		query += `)`
	}
	query += ` GROUP BY node_id ORDER BY node_id ASC`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return res, err
	}
	defer rows.Close()

	var total TrafficFootprintNode
	total.NodeID = -1
	for rows.Next() {
		var n TrafficFootprintNode
		if err := rows.Scan(&n.NodeID,
			&n.CtrlRawRx, &n.CtrlRawTx, &n.CtrlWireRx, &n.CtrlWireTx,
			&n.ProbeRx, &n.ProbeTx, &n.HTTPRx, &n.HTTPTx,
			&n.HostRxBytes, &n.HostTxBytes); err != nil {
			return res, err
		}
		finalizeFootprint(&n)
		res.Nodes = append(res.Nodes, n)
		total.CtrlRawRx += n.CtrlRawRx
		total.CtrlRawTx += n.CtrlRawTx
		total.CtrlWireRx += n.CtrlWireRx
		total.CtrlWireTx += n.CtrlWireTx
		total.ProbeRx += n.ProbeRx
		total.ProbeTx += n.ProbeTx
		total.HTTPRx += n.HTTPRx
		total.HTTPTx += n.HTTPTx
		total.HostRxBytes += n.HostRxBytes
		total.HostTxBytes += n.HostTxBytes
	}
	finalizeFootprint(&total)
	res.Total = total
	return res, rows.Err()
}

func (s *Store) QueryTrafficFootprintSeries(ctx context.Context, nodeID int64, filterNode bool, fromTS, toTS, stepSec int64) ([]TrafficFootprintPoint, error) {
	if s == nil {
		return []TrafficFootprintPoint{}, nil
	}
	if stepSec < MinuteSeconds {
		stepSec = MinuteSeconds
	}
	query := `
		SELECT bucket_ts,
		       ctrl_raw_rx, ctrl_raw_tx, ctrl_wire_rx, ctrl_wire_tx,
		       probe_rx, probe_tx, http_rx, http_tx
		FROM node_traffic_minutely
		WHERE bucket_ts >= ? AND bucket_ts <= ?`
	args := []any{truncateMinute(fromTS), toTS}
	if filterNode {
		query += ` AND node_id = ?`
		args = append(args, nodeID)
	}
	query += ` ORDER BY bucket_ts ASC`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	byTS := make(map[int64]*TrafficFootprintPoint)
	for rows.Next() {
		var ts, crx, ctx_, cwrx, cwtx, prx, ptx, hrx, htx int64
		if err := rows.Scan(&ts, &crx, &ctx_, &cwrx, &cwtx, &prx, &ptx, &hrx, &htx); err != nil {
			return nil, err
		}
		bk := ts - (ts % stepSec)
		p := byTS[bk]
		if p == nil {
			p = &TrafficFootprintPoint{TS: bk}
			byTS[bk] = p
		}
		p.CtrlRawRx += crx
		p.CtrlRawTx += ctx_
		p.CtrlWireRx += cwrx
		p.CtrlWireTx += cwtx
		p.ProbeRx += prx
		p.ProbeTx += ptx
		p.HTTPRx += hrx
		p.HTTPTx += htx
		erx := cwrx
		if erx == 0 {
			erx = crx
		}
		etx := cwtx
		if etx == 0 {
			etx = ctx_
		}
		p.TotalRx += erx + prx + hrx
		p.TotalTx += etx + ptx + htx
	}
	keys := make([]int64, 0, len(byTS))
	for k := range byTS {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	out := make([]TrafficFootprintPoint, 0, len(keys))
	for _, k := range keys {
		out = append(out, *byTS[k])
	}
	return out, rows.Err()
}

func (s *Store) ResetTrafficFootprint(ctx context.Context, nodeID int64, filterNode bool, fromTS, toTS int64, dryRun bool) (int64, error) {
	if s == nil {
		return 0, nil
	}
	where := `WHERE bucket_ts >= ? AND bucket_ts <= ?`
	args := []any{fromTS, toTS}
	if filterNode {
		where += ` AND node_id = ?`
		args = append(args, nodeID)
	}
	var cnt int64
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM node_traffic_minutely `+where, args...).Scan(&cnt)
	if dryRun {
		return cnt, nil
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM node_traffic_minutely `+where, args...)
	return cnt, err
}

func (s *Store) ListTrafficQuotas(ctx context.Context) ([]TrafficQuota, error) {
	if s == nil {
		return []TrafficQuota{}, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT node_id, max_daily_mb, max_monthly_mb, warn_percent, action, updated_at
		FROM traffic_quota ORDER BY node_id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TrafficQuota{}
	for rows.Next() {
		var q TrafficQuota
		if err := rows.Scan(&q.NodeID, &q.MaxDailyMB, &q.MaxMonthlyMB, &q.WarnPercent, &q.Action, &q.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

func (s *Store) SetTrafficQuota(ctx context.Context, q TrafficQuota) (TrafficQuota, error) {
	if q.WarnPercent <= 0 || q.WarnPercent > 100 {
		q.WarnPercent = 80
	}
	switch q.Action {
	case "pause_bulk", "throttle_light":
	default:
		q.Action = "alert"
	}
	q.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if s == nil {
		return q, nil
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO traffic_quota (node_id, max_daily_mb, max_monthly_mb, warn_percent, action, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(node_id) DO UPDATE SET
			max_daily_mb   = excluded.max_daily_mb,
			max_monthly_mb = excluded.max_monthly_mb,
			warn_percent   = excluded.warn_percent,
			action         = excluded.action,
			updated_at     = excluded.updated_at
	`, q.NodeID, q.MaxDailyMB, q.MaxMonthlyMB, q.WarnPercent, q.Action, q.UpdatedAt)
	return q, err
}
