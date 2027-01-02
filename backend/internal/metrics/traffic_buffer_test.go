package metrics

import (
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestTrafficBufferRetryAndShutdown(t *testing.T) {
	path := filepath.Join(t.TempDir(), "metrics.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	minute := truncateMinute(time.Now().Unix())
	var wg sync.WaitGroup
	for range 1000 {
		wg.Go(func() { s.BufferTraffic(TrafficDelta{NodeID: 1, TS: minute + 59, CtrlRawRx: 2, HostTxDelta: 3}) })
	}
	wg.Wait()
	if _, err = s.db.Exec("ALTER TABLE node_traffic_minutely RENAME TO unavailable"); err != nil {
		t.Fatal(err)
	}
	if err = s.flushTraffic(false); err == nil {
		t.Fatal("expected failed flush")
	}
	if _, err = s.db.Exec("ALTER TABLE unavailable RENAME TO node_traffic_minutely"); err != nil {
		t.Fatal(err)
	}
	s.BufferTraffic(TrafficDelta{NodeID: 1, TS: minute, CtrlRawRx: 1})
	s.BufferTraffic(TrafficDelta{NodeID: 1, TS: minute + 60, CtrlRawRx: 4})
	s.BufferTraffic(TrafficDelta{NodeID: 0, TS: minute, CtrlRawTx: 5})
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var rows, rx, tx, host int
	err = s.db.QueryRow("SELECT COUNT(*),SUM(ctrl_raw_rx),SUM(ctrl_raw_tx),SUM(host_tx_delta) FROM node_traffic_minutely").Scan(&rows, &rx, &tx, &host)
	if err != nil || rows != 3 || rx != 2005 || tx != 5 || host != 3000 {
		t.Fatalf("rows=%d rx=%d tx=%d host=%d err=%v", rows, rx, tx, host, err)
	}
}
