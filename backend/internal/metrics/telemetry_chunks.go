package metrics

import (
	"context"
	"sort"
)

// SealMinutelyTelemetry packs hot node_telemetry_minutely rows older than cutoffTS
// into compressed daily BLOB chunks (telemetry_minutely_chunks), preserving 90-day 1-minute resolution.
func (s *Store) SealMinutelyTelemetry(ctx context.Context, cutoffTS int64) (chunksWritten int, rowsSealed int, err error) {
	if s == nil {
		return 0, 0, nil
	}
	type pair struct {
		nodeID int64
		dayTS  int64
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT node_id, bucket_ts, sample_count,
		       cpu_sum, cpu_min, cpu_max,
		       cpu_freq_sum, cpu_freq_min, cpu_freq_max,
		       mem_sum, mem_min, mem_max,
		       disk_sum, disk_min, disk_max,
		       proc_sum, proc_max,
		       net_rx_sum, net_rx_max, net_tx_sum, net_tx_max
		FROM node_telemetry_minutely
		WHERE bucket_ts < ?
		ORDER BY node_id ASC, bucket_ts ASC
	`, cutoffTS)
	if err != nil {
		return 0, 0, err
	}
	grouped := make(map[pair][]MinuteRow)
	for rows.Next() {
		var nodeID, bTS, count, procSum, procMax int64
		var cpuSum, cpuMin, cpuMax, freqSum, freqMin, freqMax float64
		var memSum, memMin, memMax, diskSum, diskMin, diskMax float64
		var rxSum, rxMax, txSum, txMax float64
		if err := rows.Scan(&nodeID, &bTS, &count,
			&cpuSum, &cpuMin, &cpuMax,
			&freqSum, &freqMin, &freqMax,
			&memSum, &memMin, &memMax,
			&diskSum, &diskMin, &diskMax,
			&procSum, &procMax,
			&rxSum, &rxMax, &txSum, &txMax); err != nil {
			rows.Close()
			return 0, 0, err
		}
		if count <= 0 {
			count = 1
		}
		k := pair{nodeID: nodeID, dayTS: truncateDay(bTS)}
		grouped[k] = append(grouped[k], MinuteRow{
			BucketTS:    bTS,
			SampleCount: count,
			CPUAvgX10:   floatToX10(cpuSum / float64(count)),
			CPUMinX10:   floatToX10(cpuMin),
			CPUMaxX10:   floatToX10(cpuMax),
			CPUFreqAvg:  int64(freqSum/float64(count) + 0.5),
			CPUFreqMin:  int64(freqMin + 0.5),
			CPUFreqMax:  int64(freqMax + 0.5),
			MemAvgX10:   floatToX10(memSum / float64(count)),
			MemMinX10:   floatToX10(memMin),
			MemMaxX10:   floatToX10(memMax),
			DiskAvgX10:  floatToX10(diskSum / float64(count)),
			DiskMinX10:  floatToX10(diskMin),
			DiskMaxX10:  floatToX10(diskMax),
			ProcSum:     procSum,
			ProcMax:     procMax,
			NetRxSum:    int64(rxSum + 0.5),
			NetRxMax:    int64(rxMax + 0.5),
			NetTxSum:    int64(txSum + 0.5),
			NetTxMax:    int64(txMax + 0.5),
		})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, 0, err
	}
	rows.Close()

	for k, incoming := range grouped {
		var existingBlob []byte
		_ = s.db.QueryRowContext(ctx, `
			SELECT blob FROM telemetry_minutely_chunks WHERE node_id = ? AND chunk_ts = ?
		`, k.nodeID, k.dayTS).Scan(&existingBlob)

		merged := make(map[int64]MinuteRow, len(incoming))
		if len(existingBlob) > 0 {
			if prev, derr := DecodeTelemetryChunk(existingBlob); derr == nil {
				for _, r := range prev {
					merged[r.BucketTS] = r
				}
			}
		}
		for _, r := range incoming {
			merged[r.BucketTS] = r
		}
		all := make([]MinuteRow, 0, len(merged))
		for _, r := range merged {
			all = append(all, r)
		}
		sort.Slice(all, func(i, j int) bool { return all[i].BucketTS < all[j].BucketTS })

		blob, codec, cerr := EncodeTelemetryChunk(all)
		if cerr != nil {
			return chunksWritten, rowsSealed, cerr
		}

		tx, terr := s.db.BeginTx(ctx, nil)
		if terr != nil {
			return chunksWritten, rowsSealed, terr
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT OR REPLACE INTO telemetry_minutely_chunks (node_id, chunk_ts, count, codec, raw_bytes, blob)
			VALUES (?, ?, ?, ?, ?, ?)
		`, k.nodeID, k.dayTS, len(all), codec, len(blob), blob); err != nil {
			_ = tx.Rollback()
			return chunksWritten, rowsSealed, err
		}
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM node_telemetry_minutely WHERE node_id = ? AND bucket_ts >= ? AND bucket_ts < ? AND bucket_ts < ?
		`, k.nodeID, k.dayTS, k.dayTS+DaySeconds, cutoffTS); err != nil {
			_ = tx.Rollback()
			return chunksWritten, rowsSealed, err
		}
		if err := tx.Commit(); err != nil {
			return chunksWritten, rowsSealed, err
		}
		chunksWritten++
		rowsSealed += len(incoming)
	}
	return chunksWritten, rowsSealed, nil
}

// DeleteTelemetryRange removes telemetry points across raw, hot minutely, chunked minutely, and hourly stores.
func (s *Store) DeleteTelemetryRange(ctx context.Context, nodeID, fromTS, toTS int64, dryRun bool) (int64, error) {
	if s == nil || nodeID <= 0 || toTS < fromTS {
		return 0, nil
	}
	var count, c int64
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM node_telemetry_raw WHERE node_id = ? AND ts >= ? AND ts <= ?`, nodeID, fromTS, toTS).Scan(&c)
	count += c
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM node_telemetry_minutely WHERE node_id = ? AND bucket_ts >= ? AND bucket_ts <= ?`, nodeID, fromTS, toTS).Scan(&c)
	count += c
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM node_telemetry_hourly WHERE node_id = ? AND bucket_ts >= ? AND bucket_ts <= ?`, nodeID, fromTS, toTS).Scan(&c)
	count += c
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM telemetry_minutely_chunks WHERE node_id = ? AND chunk_ts >= ? AND chunk_ts <= ?`, nodeID, truncateDay(fromTS), truncateDay(toTS)).Scan(&c)
	count += c
	if dryRun {
		return count, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	// Read existing chunk blobs before modifying rows inside the transaction, copying each blob defensively.
	type chunkRow struct {
		dayTS int64
		blob  []byte
	}
	cRows, err := tx.QueryContext(ctx, `SELECT chunk_ts, blob FROM telemetry_minutely_chunks WHERE node_id = ? AND chunk_ts >= ? AND chunk_ts <= ?`, nodeID, truncateDay(fromTS), truncateDay(toTS))
	if err != nil {
		_ = tx.Rollback()
		return 0, err
	}
	var existing []chunkRow
	for cRows.Next() {
		var dayTS int64
		var blob []byte
		if err := cRows.Scan(&dayTS, &blob); err != nil {
			cRows.Close()
			_ = tx.Rollback()
			return 0, err
		}
		cp := make([]byte, len(blob))
		copy(cp, blob)
		existing = append(existing, chunkRow{dayTS: dayTS, blob: cp})
	}
	if err := cRows.Err(); err != nil {
		cRows.Close()
		_ = tx.Rollback()
		return 0, err
	}
	cRows.Close()

	type upd struct {
		day  int64
		rows []MinuteRow
	}
	var updates []upd
	var deletes []int64
	for _, cr := range existing {
		decoded, derr := DecodeTelemetryChunk(cr.blob)
		if derr != nil {
			_ = tx.Rollback()
			return 0, derr
		}
		kept := make([]MinuteRow, 0, len(decoded))
		for _, r := range decoded {
			if r.BucketTS < fromTS || r.BucketTS > toTS {
				kept = append(kept, r)
			}
		}
		if len(kept) == 0 {
			deletes = append(deletes, cr.dayTS)
		} else if len(kept) != len(decoded) {
			updates = append(updates, upd{day: cr.dayTS, rows: kept})
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM node_telemetry_raw WHERE node_id = ? AND ts >= ? AND ts <= ?`, nodeID, fromTS, toTS); err != nil {
		_ = tx.Rollback()
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM node_telemetry_minutely WHERE node_id = ? AND bucket_ts >= ? AND bucket_ts <= ?`, nodeID, fromTS, toTS); err != nil {
		_ = tx.Rollback()
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM node_telemetry_hourly WHERE node_id = ? AND bucket_ts >= ? AND bucket_ts <= ?`, nodeID, fromTS, toTS); err != nil {
		_ = tx.Rollback()
		return 0, err
	}
	for _, dayTS := range deletes {
		if _, err := tx.ExecContext(ctx, `DELETE FROM telemetry_minutely_chunks WHERE node_id = ? AND chunk_ts = ?`, nodeID, dayTS); err != nil {
			_ = tx.Rollback()
			return 0, err
		}
	}
	for _, u := range updates {
		blob, codec, cerr := EncodeTelemetryChunk(u.rows)
		if cerr != nil {
			_ = tx.Rollback()
			return 0, cerr
		}
		if _, err := tx.ExecContext(ctx, `UPDATE telemetry_minutely_chunks SET count = ?, codec = ?, raw_bytes = ?, blob = ? WHERE node_id = ? AND chunk_ts = ?`, len(u.rows), codec, len(blob), blob, nodeID, u.day); err != nil {
			_ = tx.Rollback()
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return count, nil
}

// QueryTelemetryMinutely reads 90-day minute-level telemetry by transparently merging
// compressed daily BLOB chunks (telemetry_minutely_chunks) and hot SQLite rows (node_telemetry_minutely).
func (s *Store) QueryTelemetryMinutely(ctx context.Context, nodeID, fromTS, toTS, stepSec int64, includeCPU, includeFreq, includeMem, includeDisk, includeNet, includeProc bool) ([]TelemetryPoint, error) {
	if s == nil || nodeID <= 0 {
		return []TelemetryPoint{}, nil
	}
	if stepSec < MinuteSeconds {
		stepSec = MinuteSeconds
	}
	byTS := make(map[int64]*telemetryAcc)
	mergeAcc := func(bTS int64, count int, cpuSum, cpuMin, cpuMax, freqSum, freqMin, freqMax, memSum, memMin, memMax, diskSum, diskMin, diskMax float64, procSum, procMax int, rxSum, rxMax, txSum, txMax float64) {
		k := bTS - (bTS % stepSec)
		a := byTS[k]
		if a == nil {
			a = &telemetryAcc{ts: k}
			byTS[k] = a
		}
		a.mergeFreq(count, cpuSum, cpuMin, cpuMax, freqSum, freqMin, freqMax, memSum, memMin, memMax, diskSum, diskMin, diskMax, procSum, procMax, rxSum, rxMax, txSum, txMax)
	}

	cRows, err := s.db.QueryContext(ctx, `
		SELECT blob FROM telemetry_minutely_chunks
		WHERE node_id = ? AND chunk_ts >= ? AND chunk_ts <= ?
		ORDER BY chunk_ts ASC
	`, nodeID, truncateDay(fromTS), truncateDay(toTS))
	if err != nil {
		return nil, err
	}
	for cRows.Next() {
		var blob []byte
		if err := cRows.Scan(&blob); err != nil {
			cRows.Close()
			return nil, err
		}
		decoded, derr := DecodeTelemetryChunk(blob)
		if derr != nil {
			continue
		}
		for _, r := range decoded {
			if r.BucketTS < fromTS || r.BucketTS > toTS {
				continue
			}
			c := int(r.SampleCount)
			if c <= 0 {
				c = 1
			}
			fc := float64(c)
			mergeAcc(
				r.BucketTS, c,
				float64(r.CPUAvgX10)/10.0*fc, float64(r.CPUMinX10)/10.0, float64(r.CPUMaxX10)/10.0,
				float64(r.CPUFreqAvg)*fc, float64(r.CPUFreqMin), float64(r.CPUFreqMax),
				float64(r.MemAvgX10)/10.0*fc, float64(r.MemMinX10)/10.0, float64(r.MemMaxX10)/10.0,
				float64(r.DiskAvgX10)/10.0*fc, float64(r.DiskMinX10)/10.0, float64(r.DiskMaxX10)/10.0,
				int(r.ProcSum), int(r.ProcMax),
				float64(r.NetRxSum), float64(r.NetRxMax), float64(r.NetTxSum), float64(r.NetTxMax),
			)
		}
	}
	cRows.Close()

	hRows, err := s.db.QueryContext(ctx, `
		SELECT bucket_ts, sample_count,
		       cpu_sum, cpu_min, cpu_max,
		       cpu_freq_sum, cpu_freq_min, cpu_freq_max,
		       mem_sum, mem_min, mem_max,
		       disk_sum, disk_min, disk_max,
		       proc_sum, proc_max,
		       net_rx_sum, net_rx_max, net_tx_sum, net_tx_max
		FROM node_telemetry_minutely
		WHERE node_id = ? AND bucket_ts >= ? AND bucket_ts <= ?
		ORDER BY bucket_ts ASC
	`, nodeID, truncateMinute(fromTS), toTS)
	if err != nil {
		return nil, err
	}
	for hRows.Next() {
		var ts int64
		var count, procSum, procMax int
		var cpuSum, cpuMin, cpuMax, freqSum, freqMin, freqMax, memSum, memMin, memMax, diskSum, diskMin, diskMax, rxSum, rxMax, txSum, txMax float64
		if err := hRows.Scan(&ts, &count, &cpuSum, &cpuMin, &cpuMax, &freqSum, &freqMin, &freqMax, &memSum, &memMin, &memMax, &diskSum, &diskMin, &diskMax, &procSum, &procMax, &rxSum, &rxMax, &txSum, &txMax); err != nil {
			hRows.Close()
			return nil, err
		}
		mergeAcc(ts, count, cpuSum, cpuMin, cpuMax, freqSum, freqMin, freqMax, memSum, memMin, memMax, diskSum, diskMin, diskMax, procSum, procMax, rxSum, rxMax, txSum, txMax)
	}
	hRows.Close()

	keys := make([]int64, 0, len(byTS))
	for k := range byTS {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	// Allocate a single flat float64/int slab instead of ~12 separate heap pointers per point.
	fSlab := make([]float64, 0, len(keys)*17)
	iSlab := make([]int, 0, len(keys))
	takeF := func(v float64) *float64 {
		idx := len(fSlab)
		fSlab = append(fSlab, v)
		return &fSlab[idx]
	}
	takeI := func(v int) *int {
		idx := len(iSlab)
		iSlab = append(iSlab, v)
		return &iSlab[idx]
	}
	out := make([]TelemetryPoint, 0, len(keys))
	for _, k := range keys {
		a := byTS[k]
		c := a.count
		if c <= 0 {
			c = 1
		}
		pt := TelemetryPoint{TS: a.ts, Samples: c}
		if includeCPU {
			pt.CPUAvg = takeF(round1(a.cpuSum / float64(c)))
			pt.CPUMin = takeF(round1(a.cpuMin))
			pt.CPUMax = takeF(round1(a.cpuMax))
		}
		if includeFreq && (a.freqSum > 0 || a.freqMax > 0) {
			pt.CPUFreqAvgMHz = takeF(round1(a.freqSum / float64(c)))
			pt.CPUFreqMinMHz = takeF(round1(a.freqMin))
			pt.CPUFreqMaxMHz = takeF(round1(a.freqMax))
		}
		if includeMem {
			pt.MemAvg = takeF(round1(a.memSum / float64(c)))
			pt.MemMin = takeF(round1(a.memMin))
			pt.MemMax = takeF(round1(a.memMax))
		}
		if includeDisk {
			pt.DiskAvg = takeF(round1(a.diskSum / float64(c)))
			pt.DiskMin = takeF(round1(a.diskMin))
			pt.DiskMax = takeF(round1(a.diskMax))
		}
		if includeNet {
			pt.NetRxAvgBps = takeF(round1(a.rxSum / float64(c)))
			pt.NetRxMaxBps = takeF(round1(a.rxMax))
			pt.NetTxAvgBps = takeF(round1(a.txSum / float64(c)))
			pt.NetTxMaxBps = takeF(round1(a.txMax))
		}
		if includeProc {
			pt.ProcessAvg = takeF(round1(float64(a.procSum) / float64(c)))
			pt.ProcessMax = takeI(a.procMax)
		}
		out = append(out, pt)
	}
	return out, nil
}
