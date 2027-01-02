package metrics

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
)

const DaySeconds = 86400

func truncateDay(ts int64) int64 {
	if ts <= 0 {
		ts = time.Now().UTC().Unix()
	}
	return ts - (ts % DaySeconds)
}

func (s *Store) allowProcesses(ctx context.Context, id int64) bool {
	return s.ProcessHistoryAllowed == nil || s.ProcessHistoryAllowed(ctx, id)
}

func historyEntries(entries []ProcEntry) []ProcEntry {
	out := append([]ProcEntry(nil), entries[:min(len(entries), 50)]...)
	for i := range out {
		out[i].Cmdline = ""
	}
	return out
}

// RecordProcSnapshot saves a Top-K process snapshot in the hot table.
// Older snapshots are sealed into compressed proc_snapshot_chunks blobs by SealProcSnapshots.
func (s *Store) RecordProcSnapshot(ctx context.Context, nodeID int64, snap ProcSnapshot) error {
	if s == nil || nodeID <= 0 || len(snap.Entries) == 0 || !s.allowProcesses(ctx, nodeID) {
		return nil
	}
	ts := snap.TS
	if ts <= 0 {
		ts = time.Now().UTC().Unix()
	}
	raw, err := json.Marshal(historyEntries(snap.Entries))
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO proc_snapshot_hot (node_id, ts, entries_json)
		VALUES (?, ?, ?)
	`, nodeID, ts, string(raw))
	return err
}

// SealProcSnapshots packs hot process snapshots older than cutoffTS into daily compressed dictionary BLOB chunks.
func (s *Store) SealProcSnapshots(ctx context.Context, cutoffTS int64) (chunksWritten int, rowsSealed int, err error) {
	if s == nil {
		return 0, 0, nil
	}
	return s.sealDays(ctx, cutoffTS, "SELECT node_id,ts FROM proc_snapshot_hot WHERE (node_id,ts) >= (?,?) AND ts < ? ORDER BY node_id,ts LIMIT 1", sealProcDay)
}

func sealProcDay(ctx context.Context, tx *sql.Tx, node, day, until int64) (int, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT node_id, ts, entries_json
		FROM proc_snapshot_hot
		WHERE node_id=? AND ts >= ? AND ts < ?
		ORDER BY ts ASC
	`, node, day, until)
	if err != nil {
		return 0, err
	}
	var incoming []ProcSnapshot
	var size, count int
	for rows.Next() {
		var nodeID, ts int64
		var entriesJSON string
		if err := rows.Scan(&nodeID, &ts, &entriesJSON); err != nil {
			rows.Close()
			return 0, err
		}
		size += len(entriesJSON)
		if size > 64<<20 {
			rows.Close()
			return 0, ErrCorruptChunk
		}
		var entries []ProcEntry
		if err := json.Unmarshal([]byte(entriesJSON), &entries); err != nil {
			rows.Close()
			return 0, err
		}
		count += len(entries)
		if count > maxProcEntries {
			rows.Close()
			return 0, ErrCorruptChunk
		}
		incoming = append(incoming, ProcSnapshot{TS: ts, Entries: entries})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	var existingBlob []byte
	err = tx.QueryRowContext(ctx, `
			SELECT blob FROM proc_snapshot_chunks WHERE node_id = ? AND chunk_ts = ?
		`, node, day).Scan(&existingBlob)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}

	merged := make(map[int64]ProcSnapshot, len(incoming))
	if err == nil {
		if prev, derr := DecodeProcChunk(existingBlob); derr != nil {
			return 0, derr
		} else {
			for _, sn := range prev {
				merged[sn.TS] = sn
			}
		}
	}
	for _, sn := range incoming {
		merged[sn.TS] = sn
	}
	all := make([]ProcSnapshot, 0, len(merged))
	for _, sn := range merged {
		all = append(all, sn)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].TS < all[j].TS })

	blob, codec, cerr := EncodeProcChunk(all)
	if cerr != nil {
		return 0, cerr
	}

	if _, err := tx.ExecContext(ctx, `
			INSERT OR REPLACE INTO proc_snapshot_chunks (node_id, chunk_ts, count, codec, raw_bytes, blob)
			VALUES (?, ?, ?, ?, ?, ?)
		`, node, day, len(all), codec, len(blob), blob); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `
			DELETE FROM proc_snapshot_hot WHERE node_id = ? AND ts >= ? AND ts < ?
		`, node, day, until); err != nil {
		return 0, err
	}
	return len(incoming), nil
}

// ProcQueryOptions configures filtering and sorting when reading historical Top-K process snapshots.
type ProcQueryOptions struct {
	NodeID   int64
	FromTS   int64
	ToTS     int64
	PID      int32
	Name     string
	SortBy   string // cpu | mem | io | net
	Limit    int
	MaxSnaps int
}

// QueryProcHistory streams daily compressed chunks and hot rows, filtering PID/Name/Limit
// during decode so multi-month queries stay low-memory.
func (s *Store) QueryProcHistory(ctx context.Context, opt ProcQueryOptions) ([]ProcSnapshot, error) {
	if s == nil || opt.NodeID <= 0 || !s.allowProcesses(ctx, opt.NodeID) {
		return []ProcSnapshot{}, nil
	}
	nameFilter := strings.ToLower(strings.TrimSpace(opt.Name))
	if opt.Limit <= 0 || opt.Limit > 100 {
		opt.Limit = 20
	}
	if opt.MaxSnaps <= 0 || opt.MaxSnaps > 1440 {
		opt.MaxSnaps = 120
	}
	sortBy := strings.ToLower(strings.TrimSpace(opt.SortBy))
	filterAndLimit := func(entries []ProcEntry) []ProcEntry {
		if len(entries) == 0 {
			return nil
		}
		var filtered []ProcEntry
		for _, e := range entries {
			if opt.PID > 0 && e.PID != opt.PID {
				continue
			}
			if nameFilter != "" && !strings.Contains(strings.ToLower(e.Comm), nameFilter) {
				continue
			}
			e.Cmdline = ""
			filtered = append(filtered, e)
		}
		if len(filtered) == 0 {
			return nil
		}
		if len(filtered) > 1 {
			sort.Slice(filtered, func(i, j int) bool {
				switch sortBy {
				case "mem", "rss":
					return filtered[i].RSSBytes > filtered[j].RSSBytes
				case "io":
					return (filtered[i].IOReadBps + filtered[i].IOWriteBps) > (filtered[j].IOReadBps + filtered[j].IOWriteBps)
				case "net":
					return (filtered[i].NetRxBps + filtered[i].NetTxBps) > (filtered[j].NetRxBps + filtered[j].NetTxBps)
				default:
					return filtered[i].CPUPercent > filtered[j].CPUPercent
				}
			})
		}
		if len(filtered) > opt.Limit {
			filtered = filtered[:opt.Limit]
		}
		out := make([]ProcEntry, len(filtered))
		copy(out, filtered)
		return out
	}

	// Estimate approximate stride from total expected span so steady-state 60d queries stay bounded.
	byTS := make(map[int64]ProcSnapshot)
	dayStart := truncateDay(opt.FromTS)
	dayEnd := truncateDay(opt.ToTS)

	cRows, err := s.db.QueryContext(ctx, `
		SELECT blob FROM proc_snapshot_chunks
		WHERE node_id = ? AND chunk_ts >= ? AND chunk_ts <= ?
		ORDER BY chunk_ts ASC
	`, opt.NodeID, dayStart, dayEnd)
	if err != nil {
		return nil, err
	}
	var blobs [][]byte
	var estTotal int
	for cRows.Next() {
		var blob []byte
		if err := cRows.Scan(&blob); err != nil {
			cRows.Close()
			return nil, err
		}
		bCopy := make([]byte, len(blob))
		copy(bCopy, blob)
		blobs = append(blobs, bCopy)
	}
	cRows.Close()

	// Process one compressed chunk at a time, downsampling eagerly if window spans many days.
	spanMin := (opt.ToTS - opt.FromTS) / 60
	eagerStride := int64(1)
	if spanMin > int64(opt.MaxSnaps*2) && opt.PID == 0 && nameFilter == "" {
		eagerStride = spanMin / int64(opt.MaxSnaps*2)
		if eagerStride < 1 {
			eagerStride = 1
		}
	}
	seenIdx := int64(0)
	for _, blob := range blobs {
		snaps, derr := DecodeProcChunk(blob)
		if derr != nil {
			continue
		}
		for _, sn := range snaps {
			if sn.TS < opt.FromTS || sn.TS > opt.ToTS {
				continue
			}
			estTotal++
			if eagerStride > 1 && seenIdx%eagerStride != 0 && sn.TS != opt.ToTS {
				seenIdx++
				continue
			}
			seenIdx++
			if entries := filterAndLimit(sn.Entries); len(entries) > 0 {
				byTS[sn.TS] = ProcSnapshot{TS: sn.TS, Entries: entries}
			}
		}
	}
	_ = estTotal

	hRows, err := s.db.QueryContext(ctx, `
		SELECT ts, entries_json FROM proc_snapshot_hot
		WHERE node_id = ? AND ts >= ? AND ts <= ?
		ORDER BY ts ASC
	`, opt.NodeID, opt.FromTS, opt.ToTS)
	if err != nil {
		return nil, err
	}
	for hRows.Next() {
		var ts int64
		var entriesJSON string
		if err := hRows.Scan(&ts, &entriesJSON); err != nil {
			hRows.Close()
			return nil, err
		}
		var entries []ProcEntry
		if json.Unmarshal([]byte(entriesJSON), &entries) == nil {
			if filtered := filterAndLimit(entries); len(filtered) > 0 {
				byTS[ts] = ProcSnapshot{TS: ts, Entries: filtered}
			}
		}
	}
	hRows.Close()

	keys := make([]int64, 0, len(byTS))
	for ts := range byTS {
		keys = append(keys, ts)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })

	out := make([]ProcSnapshot, 0, len(keys))
	for _, ts := range keys {
		out = append(out, byTS[ts])
	}
	if len(out) > opt.MaxSnaps {
		stride := float64(len(out)-1) / float64(opt.MaxSnaps-1)
		sampled := make([]ProcSnapshot, 0, opt.MaxSnaps)
		for i := 0; i < opt.MaxSnaps; i++ {
			idx := int(float64(i)*stride + 0.5)
			if idx >= len(out) {
				idx = len(out) - 1
			}
			sampled = append(sampled, out[idx])
		}
		out = sampled
	}
	return out, nil
}

// PruneProcHistory removes hot snapshots and compressed chunks older than cutoffTS (or scoped to one node).
func (s *Store) PruneProcHistory(ctx context.Context, nodeID int64, cutoffTS int64, dryRun bool) (hotRows, chunkRows int64, err error) {
	if s == nil {
		return 0, 0, nil
	}
	if nodeID > 0 {
		_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM proc_snapshot_hot WHERE node_id = ? AND ts < ?`, nodeID, cutoffTS).Scan(&hotRows)
		_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM proc_snapshot_chunks WHERE node_id = ? AND chunk_ts < ?`, nodeID, truncateDay(cutoffTS)).Scan(&chunkRows)
		if dryRun {
			return hotRows, chunkRows, nil
		}
		_, err = s.db.ExecContext(ctx, `DELETE FROM proc_snapshot_hot WHERE node_id = ? AND ts < ?`, nodeID, cutoffTS)
		if err != nil {
			return hotRows, chunkRows, err
		}
		_, err = s.db.ExecContext(ctx, `DELETE FROM proc_snapshot_chunks WHERE node_id = ? AND chunk_ts < ?`, nodeID, truncateDay(cutoffTS))
		return hotRows, chunkRows, err
	}
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM proc_snapshot_hot WHERE ts < ?`, cutoffTS).Scan(&hotRows)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM proc_snapshot_chunks WHERE chunk_ts < ?`, truncateDay(cutoffTS)).Scan(&chunkRows)
	if dryRun {
		return hotRows, chunkRows, nil
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM proc_snapshot_hot WHERE ts < ?`, cutoffTS)
	if err != nil {
		return hotRows, chunkRows, err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM proc_snapshot_chunks WHERE chunk_ts < ?`, truncateDay(cutoffTS))
	return hotRows, chunkRows, err
}
