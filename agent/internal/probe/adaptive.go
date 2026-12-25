package probe

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	probeChunkSize       = 64 * 1024
	adaptiveStallTimeout = 1500 * time.Millisecond
	adaptiveDegradedMbps = 0.8
)

var (
	sharedPayloadOnce sync.Once
	sharedPayloadBuf  []byte

	readBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, probeChunkSize)
			return &b
		},
	}
)

// sharedProbePayload returns a read-only 64 KiB pseudo-random incompressible buffer
// allocated once and reused across all probe servers and clients.
func sharedProbePayload() []byte {
	sharedPayloadOnce.Do(func() {
		buf := make([]byte, probeChunkSize)
		var state uint64 = 0x9e3779b97f4a7c15
		for i := range buf {
			state ^= state << 13
			state ^= state >> 7
			state ^= state << 17
			buf[i] = byte(state)
		}
		sharedPayloadBuf = buf
	})
	return sharedPayloadBuf
}

// AdaptiveOutcome summarizes an adaptive transfer window and why it stopped.
type AdaptiveOutcome struct {
	Bytes           int64   `json:"bytes"`
	PlannedBytes    int64   `json:"planned_bytes"`
	SavedBytes      int64   `json:"saved_bytes"`
	ElapsedMS       float64 `json:"elapsed_ms"`
	Mbps            float64 `json:"mbps"`
	EarlyStopReason string  `json:"early_stop_reason,omitempty"` // completed / converged / degraded_rate / stalled / budget_reached
	Windows         int     `json:"windows"`
}

// adaptiveRawDown performs chunked adaptive DOWN over a TCP / TLS / QUIC stream.
func adaptiveRawDown(ctx context.Context, rw io.Writer, br *bufio.Reader, plannedBytes int64, budget time.Duration, maxBandwidthMB int) AdaptiveOutcome {
	start := time.Now()
	var totalBytes int64
	var sliceRates []float64
	reason := "completed"
	bufPtr := readBufPool.Get().(*[]byte)
	defer readBufPool.Put(bufPtr)
	buf := *bufPtr

	var bps float64
	if maxBandwidthMB > 0 {
		bps = float64(maxBandwidthMB) * 1024 * 1024
	}

	sliceSizes := []int64{256 * 1024, 512 * 1024}
	sliceIdx := 0
	for totalBytes < plannedBytes {
		if ctx.Err() != nil {
			reason = "budget_reached"
			break
		}
		if budget > 0 && time.Since(start) >= budget {
			reason = "budget_reached"
			break
		}
		chunkLen := sliceSizes[sliceIdx]
		if sliceIdx+1 < len(sliceSizes) {
			sliceIdx++
		}
		if rem := plannedBytes - totalBytes; chunkLen > rem {
			chunkLen = rem
		}
		if chunkLen < 64*1024 {
			chunkLen = remOrMin(plannedBytes-totalBytes, 64*1024)
		}

		sStart := time.Now()
		if _, err := fmt.Fprintf(rw, "DOWN %d\n", chunkLen); err != nil {
			reason = "stalled"
			break
		}
		hdr, err := br.ReadString('\n')
		if err != nil || !strings.HasPrefix(hdr, "OK ") {
			reason = "stalled"
			break
		}
		want, _ := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(hdr, "OK ")), 10, 64)
		if want <= 0 {
			break
		}
		n, cerr := copyExactWithPacing(ctx, br, want, buf, bps)
		sElapsed := time.Since(sStart)
		totalBytes += n
		if cerr != nil || n < want {
			reason = "stalled"
			break
		}

		sMbps := calcMbps(n, sElapsed)
		sliceRates = append(sliceRates, sMbps)

		if sElapsed >= adaptiveStallTimeout || sMbps < adaptiveDegradedMbps {
			reason = "degraded_rate"
			break
		}
		if totalBytes >= 768*1024 && len(sliceRates) >= 2 && isPairConverged(sliceRates[len(sliceRates)-2], sliceRates[len(sliceRates)-1]) {
			reason = "converged"
			break
		}
	}

	elapsed := time.Since(start)
	saved := plannedBytes - totalBytes
	if saved < 0 {
		saved = 0
	}
	return AdaptiveOutcome{
		Bytes:           totalBytes,
		PlannedBytes:    plannedBytes,
		SavedBytes:      saved,
		ElapsedMS:       ms(elapsed),
		Mbps:            calcMbps(totalBytes, elapsed),
		EarlyStopReason: reason,
		Windows:         len(sliceRates),
	}
}

// adaptiveRawUp performs chunked adaptive UP over a TCP / TLS / QUIC stream.
func adaptiveRawUp(ctx context.Context, rw io.Writer, br *bufio.Reader, plannedBytes int64, budget time.Duration, maxBandwidthMB int) AdaptiveOutcome {
	start := time.Now()
	var totalBytes int64
	var sliceRates []float64
	reason := "completed"
	payload := sharedProbePayload()

	var bps float64
	if maxBandwidthMB > 0 {
		bps = float64(maxBandwidthMB) * 1024 * 1024
	}

	sliceSizes := []int64{256 * 1024, 512 * 1024}
	sliceIdx := 0
	for totalBytes < plannedBytes {
		if ctx.Err() != nil {
			reason = "budget_reached"
			break
		}
		if budget > 0 && time.Since(start) >= budget {
			reason = "budget_reached"
			break
		}
		chunkLen := sliceSizes[sliceIdx]
		if sliceIdx+1 < len(sliceSizes) {
			sliceIdx++
		}
		if rem := plannedBytes - totalBytes; chunkLen > rem {
			chunkLen = rem
		}
		if chunkLen <= 0 {
			break
		}

		sStart := time.Now()
		if _, err := fmt.Fprintf(rw, "UP %d\n", chunkLen); err != nil {
			reason = "stalled"
			break
		}
		sent, werr := writeExactWithPacing(ctx, rw, chunkLen, payload, bps)
		if werr != nil {
			reason = "stalled"
			break
		}
		ack, aerr := br.ReadString('\n')
		sElapsed := time.Since(sStart)
		if aerr != nil || !strings.HasPrefix(ack, "OK ") {
			reason = "stalled"
			break
		}
		totalBytes += sent
		sMbps := calcMbps(sent, sElapsed)
		sliceRates = append(sliceRates, sMbps)

		if sElapsed >= adaptiveStallTimeout || sMbps < adaptiveDegradedMbps {
			reason = "degraded_rate"
			break
		}
		if totalBytes >= 768*1024 && len(sliceRates) >= 2 && isPairConverged(sliceRates[len(sliceRates)-2], sliceRates[len(sliceRates)-1]) {
			reason = "converged"
			break
		}
	}

	elapsed := time.Since(start)
	saved := plannedBytes - totalBytes
	if saved < 0 {
		saved = 0
	}
	return AdaptiveOutcome{
		Bytes:           totalBytes,
		PlannedBytes:    plannedBytes,
		SavedBytes:      saved,
		ElapsedMS:       ms(elapsed),
		Mbps:            calcMbps(totalBytes, elapsed),
		EarlyStopReason: reason,
		Windows:         len(sliceRates),
	}
}

func copyExactWithPacing(ctx context.Context, r io.Reader, want int64, buf []byte, bps float64) (int64, error) {
	start := time.Now()
	var got int64
	for got < want {
		if ctx.Err() != nil {
			return got, ctx.Err()
		}
		nWant := int64(len(buf))
		if rem := want - got; rem < nWant {
			nWant = rem
		}
		n, err := r.Read(buf[:nWant])
		got += int64(n)
		if err != nil {
			return got, err
		}
		if bps > 0 {
			wantElapsed := time.Duration(float64(got) / bps * float64(time.Second))
			if wait := wantElapsed - time.Since(start); wait > 2*time.Millisecond {
				if wait > 50*time.Millisecond {
					wait = 50 * time.Millisecond
				}
				time.Sleep(wait)
			}
		}
	}
	return got, nil
}

func writeExactWithPacing(ctx context.Context, w io.Writer, want int64, payload []byte, bps float64) (int64, error) {
	start := time.Now()
	var sent int64
	for sent < want {
		if ctx.Err() != nil {
			return sent, ctx.Err()
		}
		nWant := int64(len(payload))
		if rem := want - sent; rem < nWant {
			nWant = rem
		}
		n, err := w.Write(payload[:nWant])
		sent += int64(n)
		if err != nil {
			return sent, err
		}
		if bps > 0 {
			wantElapsed := time.Duration(float64(sent) / bps * float64(time.Second))
			if wait := wantElapsed - time.Since(start); wait > 2*time.Millisecond {
				if wait > 50*time.Millisecond {
					wait = 50 * time.Millisecond
				}
				time.Sleep(wait)
			}
		}
	}
	return sent, nil
}

func isPairConverged(a, b float64) bool {
	avg := (a + b) / 2
	if avg <= 0 {
		return false
	}
	return math.Abs(a-b)/avg <= 0.12
}

func remOrMin(rem, minVal int64) int64 {
	if rem > 0 {
		return rem
	}
	return minVal
}
