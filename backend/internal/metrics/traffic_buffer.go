package metrics

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

type trafficKey struct{ node, minute int64 }
type trafficBuffer struct {
	mu       sync.Mutex
	pending  map[trafficKey]TrafficDelta
	closed   bool
	inFlight int
}

func (b *trafficBuffer) add(k trafficKey, d TrafficDelta) {
	v := b.pending[k]
	v.NodeID = k.node
	v.CtrlRawRx += d.CtrlRawRx
	v.CtrlRawTx += d.CtrlRawTx
	v.CtrlWireRx += d.CtrlWireRx
	v.CtrlWireTx += d.CtrlWireTx
	v.ProbeRx += d.ProbeRx
	v.ProbeTx += d.ProbeTx
	v.HTTPRx += d.HTTPRx
	v.HTTPTx += d.HTTPTx
	v.HostRxDelta += d.HostRxDelta
	v.HostTxDelta += d.HostTxDelta
	b.pending[k] = v
}

// BufferTraffic 按事件发生的分钟归并。缓冲满时同步写入，限制故障期间的内存占用。
func (s *Store) BufferTraffic(d TrafficDelta) {
	if d.TS <= 0 {
		d.TS = time.Now().Unix()
	}
	k := trafficKey{d.NodeID, truncateMinute(d.TS)}
	b := &s.traffic
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	if b.pending == nil {
		b.pending = make(map[trafficKey]TrafficDelta)
	}
	if _, ok := b.pending[k]; !ok && len(b.pending)+b.inFlight >= 16384 {
		b.mu.Unlock()
		if err := s.RecordTrafficDelta(context.Background(), d); err != nil {
			slog.Error("流量计量写入失败", "err", err)
		}
		return
	}
	b.add(k, d)
	b.mu.Unlock()
}

func (s *Store) trafficLoop(ctx context.Context) {
	defer s.wg.Done()
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.flushTraffic(false); err != nil {
				slog.Error("流量统计提交失败，将重试", "err", err)
			}
		}
	}
}

func (s *Store) flushTraffic(closing bool) error {
	b := &s.traffic
	b.mu.Lock()
	b.closed = closing
	pending := b.pending
	b.inFlight = len(pending)
	b.pending = make(map[trafficKey]TrafficDelta)
	b.mu.Unlock()
	if len(pending) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, nil)
	if err == nil {
		defer tx.Rollback()
		for k, d := range pending {
			if err = writeDelta(ctx, tx, d, k.minute); err != nil {
				break
			}
		}
		if err == nil {
			err = tx.Commit()
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.inFlight = 0
	if err != nil {
		for k, d := range pending {
			b.add(k, d)
		}
	}
	return err
}
