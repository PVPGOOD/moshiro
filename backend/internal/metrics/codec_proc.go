package metrics

import (
	"bytes"
	"io"
	"math"
)

const maxProcEntries = 500000

// ProcEntry is a single process observation inside a Top-K snapshot.
type ProcEntry struct {
	PID        int32   `json:"pid"`
	PPID       int32   `json:"ppid,omitempty"`
	Comm       string  `json:"comm"`
	Cmdline    string  `json:"cmdline,omitempty"`
	State      string  `json:"state,omitempty"`
	Threads    int     `json:"threads,omitempty"`
	CPUPercent float64 `json:"cpu_percent"`
	RSSBytes   uint64  `json:"rss_bytes"`
	IOReadBps  uint64  `json:"io_read_bps,omitempty"`
	IOWriteBps uint64  `json:"io_write_bps,omitempty"`
	NetRxBps   uint64  `json:"net_rx_bps,omitempty"`
	NetTxBps   uint64  `json:"net_tx_bps,omitempty"`
}

// ProcSnapshot captures a host's Top-K processes at a single timestamp.
type ProcSnapshot struct {
	Total   int         `json:"total,omitempty"`
	TS      int64       `json:"ts"`
	Entries []ProcEntry `json:"entries"`
}

func procsAreSteadyEqual(prev, cur []ProcEntry) bool {
	if len(prev) != len(cur) {
		return false
	}
	for i := range cur {
		a, b := prev[i], cur[i]
		if a.PID != b.PID || a.Comm != b.Comm {
			return false
		}
		if math.Abs(a.CPUPercent-b.CPUPercent) > 1.0 {
			return false
		}
		maxRSS := a.RSSBytes
		if b.RSSBytes > maxRSS {
			maxRSS = b.RSSBytes
		}
		if maxRSS > 0 && float64(absDiffU64(a.RSSBytes, b.RSSBytes))/float64(maxRSS) > 0.02 {
			return false
		}
		if absDiffU64(a.IOReadBps, b.IOReadBps) > 4096 || absDiffU64(a.IOWriteBps, b.IOWriteBps) > 4096 {
			return false
		}
		if absDiffU64(a.NetRxBps, b.NetRxBps) > 4096 || absDiffU64(a.NetTxBps, b.NetTxBps) > 4096 {
			return false
		}
	}
	return true
}

func absDiffU64(a, b uint64) uint64 {
	if a >= b {
		return a - b
	}
	return b - a
}

// EncodeProcChunk compresses Top-K process snapshots using string dictionary interning,
// steady-state repeat flags, delta timestamps, and zlib block compression.
func EncodeProcChunk(snaps []ProcSnapshot) ([]byte, uint8, error) {
	if len(snaps) > 200000 {
		return nil, 0, ErrCorruptChunk
	}
	dictMap := make(map[string]uint64)
	dictList := make([]string, 0, 64)
	intern := func(s string) uint64 {
		if id, ok := dictMap[s]; ok {
			return id
		}
		id := uint64(len(dictList))
		dictMap[s] = id
		dictList = append(dictList, s)
		return id
	}
	remaining := maxProcEntries
	for _, sn := range snaps {
		remaining -= len(sn.Entries)
		if remaining < 0 || len(sn.Entries) > 2048 {
			return nil, 0, ErrCorruptChunk
		}
		for _, e := range sn.Entries {
			intern(e.Comm)
			if len(e.Comm) > 4096 || len(dictList) > 100000 {
				return nil, 0, ErrCorruptChunk
			}
		}
	}

	var raw bytes.Buffer
	putUvarint(&raw, uint64(len(dictList)))
	for _, s := range dictList {
		putUvarint(&raw, uint64(len(s)))
		raw.WriteString(s)
	}
	putUvarint(&raw, uint64(len(snaps)))

	var prevTS int64
	var prevEntries []ProcEntry
	for i, sn := range snaps {
		if i == 0 {
			putVarint(&raw, sn.TS)
		} else {
			putVarint(&raw, sn.TS-prevTS)
		}
		prevTS = sn.TS

		if i > 0 && procsAreSteadyEqual(prevEntries, sn.Entries) {
			raw.WriteByte(1)
			continue
		}
		raw.WriteByte(0)
		putUvarint(&raw, uint64(len(sn.Entries)))
		for _, e := range sn.Entries {
			putVarint(&raw, int64(e.PID))
			putVarint(&raw, int64(e.PPID))
			putUvarint(&raw, intern(e.Comm))
			putVarint(&raw, floatToX10(e.CPUPercent))
			putUvarint(&raw, e.RSSBytes/1024)
			putUvarint(&raw, e.IOReadBps)
			putUvarint(&raw, e.IOWriteBps)
			putUvarint(&raw, e.NetRxBps)
			putUvarint(&raw, e.NetTxBps)
		}
		prevEntries = sn.Entries
	}
	return wrapChunk(magicProc, raw.Bytes())
}

// DecodeProcChunk decodes a blob produced by EncodeProcChunk.
func DecodeProcChunk(data []byte) ([]ProcSnapshot, error) {
	raw, err := unwrapChunk(magicProc, data)
	if err != nil {
		return nil, err
	}
	r := bytes.NewReader(raw)
	dictLenU, err := readUvarint(r)
	if err != nil || dictLenU > 100000 {
		return nil, ErrCorruptChunk
	}
	dict := make([]string, int(dictLenU))
	for i := range dict {
		slen, err := readUvarint(r)
		if err != nil || slen > 4096 {
			return nil, ErrCorruptChunk
		}
		buf := make([]byte, int(slen))
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, ErrCorruptChunk
		}
		dict[i] = string(buf)
	}
	snapCountU, err := readUvarint(r)
	if err != nil || snapCountU > 200000 {
		return nil, ErrCorruptChunk
	}
	remaining := maxProcEntries
	snaps := make([]ProcSnapshot, int(snapCountU))
	var prevTS int64
	var prevEntries []ProcEntry
	for i := 0; i < len(snaps); i++ {
		dt, err := readVarint(r)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			snaps[i].TS = dt
		} else {
			snaps[i].TS = prevTS + dt
		}
		prevTS = snaps[i].TS
		flag, err := r.ReadByte()
		if err != nil {
			return nil, ErrCorruptChunk
		}
		if flag == 1 {
			remaining -= len(prevEntries)
			if remaining < 0 || i == 0 {
				return nil, ErrCorruptChunk
			}
			copied := make([]ProcEntry, len(prevEntries))
			copy(copied, prevEntries)
			snaps[i].Entries = copied
			continue
		}
		ec, err := readUvarint(r)
		if err != nil || flag != 0 || ec > 2048 || ec > uint64(remaining) {
			return nil, ErrCorruptChunk
		}
		remaining -= int(ec)
		entries := make([]ProcEntry, int(ec))
		for j := range entries {
			pid, err := readVarint(r)
			if err != nil {
				return nil, err
			}
			ppid, err := readVarint(r)
			if err != nil {
				return nil, err
			}
			cid, err := readUvarint(r)
			if err != nil || cid >= uint64(len(dict)) {
				return nil, ErrCorruptChunk
			}
			cpux10, err := readVarint(r)
			if err != nil {
				return nil, err
			}
			rssKiB, err := readUvarint(r)
			if err != nil {
				return nil, err
			}
			ior, err := readUvarint(r)
			if err != nil {
				return nil, err
			}
			iow, err := readUvarint(r)
			if err != nil {
				return nil, err
			}
			nrx, err := readUvarint(r)
			if err != nil {
				return nil, err
			}
			ntx, err := readUvarint(r)
			if err != nil {
				return nil, err
			}
			entries[j] = ProcEntry{
				PID:        int32(pid),
				PPID:       int32(ppid),
				Comm:       dict[cid],
				CPUPercent: float64(cpux10) / 10.0,
				RSSBytes:   rssKiB * 1024,
				IOReadBps:  ior,
				IOWriteBps: iow,
				NetRxBps:   nrx,
				NetTxBps:   ntx,
			}
		}
		snaps[i].Entries = entries
		prevEntries = entries
	}
	return snaps, nil
}
