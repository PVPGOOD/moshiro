package metrics

import "bytes"

// MinuteRow is one rolled-up minute of host telemetry used for compact columnar chunk encoding.
type MinuteRow struct {
	BucketTS    int64
	SampleCount int64
	CPUAvgX10   int64
	CPUMinX10   int64
	CPUMaxX10   int64
	CPUFreqAvg  int64
	CPUFreqMin  int64
	CPUFreqMax  int64
	MemAvgX10   int64
	MemMinX10   int64
	MemMaxX10   int64
	DiskAvgX10  int64
	DiskMinX10  int64
	DiskMaxX10  int64
	ProcSum     int64
	ProcMax     int64
	NetRxSum    int64
	NetRxMax    int64
	NetTxSum    int64
	NetTxMax    int64
}

// EncodeTelemetryChunk encodes sorted MinuteRow entries using columnar Delta-of-Delta timestamps,
// fixed-point delta encoding for metrics, and zlib block compression.
func EncodeTelemetryChunk(rows []MinuteRow) ([]byte, uint8, error) {
	n := len(rows)
	var raw bytes.Buffer
	putUvarint(&raw, uint64(n))
	if n > 0 {
		ts := make([]int64, n)
		cols := make([][]int64, 19)
		for i := range cols {
			cols[i] = make([]int64, n)
		}
		for i, row := range rows {
			ts[i] = row.BucketTS
			cols[0][i] = row.SampleCount
			cols[1][i], cols[2][i], cols[3][i] = row.CPUAvgX10, row.CPUMinX10, row.CPUMaxX10
			cols[4][i], cols[5][i], cols[6][i] = row.CPUFreqAvg, row.CPUFreqMin, row.CPUFreqMax
			cols[7][i], cols[8][i], cols[9][i] = row.MemAvgX10, row.MemMinX10, row.MemMaxX10
			cols[10][i], cols[11][i], cols[12][i] = row.DiskAvgX10, row.DiskMinX10, row.DiskMaxX10
			cols[13][i], cols[14][i] = row.ProcSum, row.ProcMax
			cols[15][i], cols[16][i] = row.NetRxSum, row.NetRxMax
			cols[17][i], cols[18][i] = row.NetTxSum, row.NetTxMax
		}
		encodeDoD(&raw, ts)
		for _, col := range cols {
			encodeDelta(&raw, col)
		}
	}
	return wrapChunk(magicTelemetry, raw.Bytes())
}

// DecodeTelemetryChunk decodes a blob produced by EncodeTelemetryChunk.
func DecodeTelemetryChunk(data []byte) ([]MinuteRow, error) {
	raw, err := unwrapChunk(magicTelemetry, data)
	if err != nil {
		return nil, err
	}
	r := bytes.NewReader(raw)
	countU, err := readUvarint(r)
	if err != nil {
		return nil, err
	}
	n := int(countU)
	if n == 0 {
		return []MinuteRow{}, nil
	}
	if n < 0 || n > 200000 {
		return nil, ErrCorruptChunk
	}
	ts, err := decodeDoD(r, n)
	if err != nil {
		return nil, err
	}
	cols := make([][]int64, 19)
	for i := range cols {
		cols[i], err = decodeDelta(r, n)
		if err != nil {
			return nil, err
		}
	}
	out := make([]MinuteRow, n)
	for i := 0; i < n; i++ {
		out[i] = MinuteRow{
			BucketTS:    ts[i],
			SampleCount: cols[0][i],
			CPUAvgX10:   cols[1][i],
			CPUMinX10:   cols[2][i],
			CPUMaxX10:   cols[3][i],
			CPUFreqAvg:  cols[4][i],
			CPUFreqMin:  cols[5][i],
			CPUFreqMax:  cols[6][i],
			MemAvgX10:   cols[7][i],
			MemMinX10:   cols[8][i],
			MemMaxX10:   cols[9][i],
			DiskAvgX10:  cols[10][i],
			DiskMinX10:  cols[11][i],
			DiskMaxX10:  cols[12][i],
			ProcSum:     cols[13][i],
			ProcMax:     cols[14][i],
			NetRxSum:    cols[15][i],
			NetRxMax:    cols[16][i],
			NetTxSum:    cols[17][i],
			NetTxMax:    cols[18][i],
		}
	}
	return out, nil
}
