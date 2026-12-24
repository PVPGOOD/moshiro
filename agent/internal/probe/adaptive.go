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
	adaptiveWindowDur    = 250 * time.Millisecond
	adaptiveStallTimeout = 1500 * time.Millisecond
	adaptiveMinBytes     = 512 * 1024
	adaptiveMinElapsed   = 600 * time.Millisecond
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
// allocated once and reused across all probe servers and clients (zero per-probe allocation).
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

// adaptivePayloadReader streams incompressible bytes with optional MB/s pacing,
// time budget, and peak-hour degradation early-stop for HTTP uploads.
type adaptivePayloadReader struct {
	ctx            context.Context
	chunk          []byte
	maxBytes       int64
	budget         time.Duration
	maxBytesPerSec float64

	startedAt     time.Time
	winStart      time.Time
	winBytes      int64
	totalSent     int64
	recentMbps    []float64
	degradedCount int
	stopReason    string
	done          bool
}

func newAdaptivePayloadReader(ctx context.Context, maxBytes int64, budget time.Duration, maxBandwidthMB int) *adaptivePayloadReader {
	var bps float64
	if maxBandwidthMB > 0 {
		bps = float64(maxBandwidthMB) * 1024 * 1024
	}
	return &adaptivePayloadReader{
		ctx:            ctx,
		chunk:          sharedProbePayload(),
		maxBytes:       maxBytes,
		budget:         budget,
		maxBytesPerSec: bps,
	}
}

func (r *adaptivePayloadReader) Read(p []byte) (int, error) {
	if r.done || r.totalSent >= r.maxBytes {
		if r.stopReason == "" {
			r.stopReason = "completed"
		}
		return 0, io.EOF
	}
	if r.ctx.Err() != nil {
		if r.stopReason == "" {
			r.stopReason = "budget_reached"
		}
		r.done = true
		return 0, io.EOF
	}
	now := time.Now()
	if r.startedAt.IsZero() {
		r.startedAt = now
		r.winStart = now
	}

	elapsed := now.Sub(r.startedAt)
	if r.budget > 0 && elapsed >= r.budget {
		r.stopReason = "budget_reached"
		r.done = true
		return 0, io.EOF
	}

	// Token-bucket pacing to respect max_bandwidth_mb without bursting host NICs.
	if r.maxBytesPerSec > 0 && r.totalSent > 0 {
		wantElapsed := time.Duration(float64(r.totalSent) / r.maxBytesPerSec * float64(time.Second))
		if wait := wantElapsed - elapsed; wait > 2*time.Millisecond {
			if wait > 80*time.Millisecond {
				wait = 80 * time.Millisecond
			}
			timer := time.NewTimer(wait)
			select {
			case <-r.ctx.Done():
				timer.Stop()
				r.stopReason = "budget_reached"
				r.done = true
				return 0, io.EOF
			case <-timer.C:
			}
			now = time.Now()
			elapsed = now.Sub(r.startedAt)
		}
	}

	// Evaluate window convergence / peak-hour degradation every 250ms.
	if winElapsed := now.Sub(r.winStart); winElapsed >= adaptiveWindowDur {
		if winElapsed >= adaptiveStallTimeout && r.winBytes == 0 {
			r.stopReason = "stalled"
			r.done = true
			return 0, io.EOF
		}
		winMbps := calcMbps(r.winBytes, winElapsed)
		r.recentMbps = append(r.recentMbps, winMbps)
		if winMbps < adaptiveDegradedMbps {
			r.degradedCount++
		} else {
			r.degradedCount = 0
		}
		r.winStart = now
		r.winBytes = 0

		if elapsed >= 3*adaptiveWindowDur && r.degradedCount >= 2 {
			r.stopReason = "degraded_rate"
			r.done = true
			return 0, io.EOF
		}
		if r.totalSent >= adaptiveMinBytes && elapsed >= adaptiveMinElapsed && isRateConverged(r.recentMbps) {
			r.stopReason = "converged"
			r.done = true
			return 0, io.EOF
		}
	}

	want := int64(len(p))
	rem := r.maxBytes - r.totalSent
	if want > rem {
		want = rem
	}
	if want > int64(len(r.chunk)) {
		want = int64(len(r.chunk))
	}
	offset := int(r.totalSent % int64(len(r.chunk)))
	avail := int64(len(r.chunk) - offset)
	if want > avail {
		want = avail
	}
	n := copy(p, r.chunk[offset:offset+int(want)])
	r.totalSent += int64(n)
	r.winBytes += int64(n)
	return n, nil
}

func (r *adaptivePayloadReader) Outcome() AdaptiveOutcome {
	elapsed := time.Since(r.startedAt)
	if r.startedAt.IsZero() {
		elapsed = 0
	}
	reason := r.stopReason
	if reason == "" {
		reason = "completed"
	}
	saved := r.maxBytes - r.totalSent
	if saved < 0 {
		saved = 0
	}
	return AdaptiveOutcome{
		Bytes:           r.totalSent,
		PlannedBytes:    r.maxBytes,
		SavedBytes:      saved,
		ElapsedMS:       ms(elapsed),
		Mbps:            calcMbps(r.totalSent, elapsed),
		EarlyStopReason: reason,
		Windows:         len(r.recentMbps),
	}
}

// adaptiveConsume reads from r with sliding 250ms throughput windows, optional pacing,
// convergence early-stop (lossless traffic reduction), and peak-hour stall/degradation fail-fast.
func adaptiveConsume(ctx context.Context, r io.Reader, plannedBytes int64, budget time.Duration, maxBandwidthMB int) AdaptiveOutcome {
	bufPtr := readBufPool.Get().(*[]byte)
	defer readBufPool.Put(bufPtr)
	buf := *bufPtr

	var bps float64
	if maxBandwidthMB > 0 {
		bps = float64(maxBandwidthMB) * 1024 * 1024
	}

	start := time.Now()
	winStart := start
	lastProgress := start
	var totalBytes, winBytes int64
	var recentMbps []float64
	degradedCount := 0
	reason := "completed"

	for {
		if ctx.Err() != nil {
			reason = "budget_reached"
			break
		}
		now := time.Now()
		elapsed := now.Sub(start)
		if budget > 0 && elapsed >= budget {
			reason = "budget_reached"
			break
		}
		if now.Sub(lastProgress) >= adaptiveStallTimeout {
			reason = "stalled"
			break
		}

		// Apply gentle pacing if the node configured max_bandwidth_mb.
		if bps > 0 && totalBytes > 0 {
			wantElapsed := time.Duration(float64(totalBytes) / bps * float64(time.Second))
			if wait := wantElapsed - elapsed; wait > 2*time.Millisecond {
				if wait > 80*time.Millisecond {
					wait = 80 * time.Millisecond
				}
				timer := time.NewTimer(wait)
				select {
				case <-ctx.Done():
					timer.Stop()
					reason = "budget_reached"
					goto done
				case <-timer.C:
				}
			}
		}

		n, err := r.Read(buf)
		now = time.Now()
		if n > 0 {
			totalBytes += int64(n)
			winBytes += int64(n)
			lastProgress = now
		}
		if err != nil {
			if err != io.EOF && totalBytes == 0 {
				reason = "stalled"
			}
			break
		}

		elapsed = now.Sub(start)
		if winElapsed := now.Sub(winStart); winElapsed >= adaptiveWindowDur {
			winMbps := calcMbps(winBytes, winElapsed)
			recentMbps = append(recentMbps, winMbps)
			if winMbps < adaptiveDegradedMbps {
				degradedCount++
			} else {
				degradedCount = 0
			}
			winStart = now
			winBytes = 0

			if elapsed >= 3*adaptiveWindowDur && degradedCount >= 2 {
				reason = "degraded_rate"
				break
			}
			if totalBytes >= adaptiveMinBytes && elapsed >= adaptiveMinElapsed && isRateConverged(recentMbps) {
				reason = "converged"
				break
			}
		}
		if plannedBytes > 0 && totalBytes >= plannedBytes {
			reason = "completed"
			break
		}
	}

done:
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
		Windows:         len(recentMbps),
	}
}

// adaptiveRawDown performs chunked adaptive DOWN over an existing Raw TCP / Raw QUIC stream.
// Starts with a lightweight 256 KiB probe slice and scales to 512 KiB slices; stops early
// when throughput stabilizes (lossless traffic savings) or immediately on peak-hour stall/degradation.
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

		// Fail-fast during peak-hour congestion: if the very first 256KiB slice is severely degraded or slow, don't waste remaining MBs.
		if sElapsed >= adaptiveStallTimeout || sMbps < adaptiveDegradedMbps {
			reason = "degraded_rate"
			break
		}
		// Converged early-stop once >= 768 KiB measured and consecutive slices agree within 12%.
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

// adaptiveRawUp performs chunked adaptive UP over an existing Raw TCP / Raw QUIC stream.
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

func isRateConverged(windows []float64) bool {
	if len(windows) < 3 {
		return false
	}
	tail := windows[len(windows)-3:]
	avg := (tail[0] + tail[1] + tail[2]) / 3
	if avg <= 0 {
		return false
	}
	for _, v := range tail {
		if math.Abs(v-avg)/avg > 0.12 {
			return false
		}
	}
	return true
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
