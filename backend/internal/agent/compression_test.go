package agent

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type meteredConn struct {
	net.Conn
	sent *atomic.Int64
}

func (c meteredConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	c.sent.Add(int64(n))
	return n, err
}

// 每种模式单独启动测试进程，统计本地 TLS 双端的常驻堆增量和往返开销。
func BenchmarkControlCompression(b *testing.B) {
	for name, mode := range map[string]websocket.CompressionMode{
		"off":         websocket.CompressionDisabled,
		"shared":      websocket.CompressionContextTakeover,
		"independent": websocket.CompressionNoContextTakeover,
	} {
		b.Run(name, func(b *testing.B) {
			const count = 96
			ctx, cancel := context.WithTimeout(b.Context(), 2*time.Minute)
			defer cancel()
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				c, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: mode})
				if err != nil {
					return
				}
				defer c.CloseNow()
				for {
					typ, p, err := c.Read(ctx)
					if err != nil {
						return
					}
					if err = c.Write(ctx, typ, p); err != nil {
						return
					}
				}
			}))
			defer server.Close()
			var sent atomic.Int64
			server.Client().Transport.(*http.Transport).DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				c, err := (&net.Dialer{}).DialContext(ctx, network, addr)
				if err != nil {
					return nil, err
				}
				return meteredConn{c, &sent}, nil
			}
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			conns := make([]*websocket.Conn, count)
			exchange := func(i int) {
				p := []byte(fmt.Sprintf(`{"v":1,"type":"agent.heartbeat","payload":{"telemetry_batch":[%s{"ts":%d}]}}`, bytes.Repeat([]byte(`{"cpu_percent":12.8,"net_rx_bytes_per_sec":123456,"mem_percent":33.4},`), 9), i))
				c := conns[i%count]
				if err := c.Write(ctx, websocket.MessageText, p); err != nil {
					b.Fatal(err)
				}
				if _, got, err := c.Read(ctx); err != nil || !bytes.Equal(got, p) {
					b.Fatalf("echo: %v", err)
				}
			}
			for i := range conns {
				c, _, err := websocket.Dial(ctx, server.URL, &websocket.DialOptions{HTTPClient: server.Client(), CompressionMode: mode})
				if err != nil {
					b.Fatal(err)
				}
				defer c.CloseNow()
				conns[i] = c
				exchange(i)
			}
			runtime.GC()
			runtime.GC()
			runtime.ReadMemStats(&after)
			sent.Store(0)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				exchange(i)
			}
			b.StopTimer()
			b.ReportMetric(float64(sent.Load())/float64(b.N), "TLS-B/send")
			b.ReportMetric((float64(after.HeapAlloc)-float64(before.HeapAlloc))/count/1024, "KiB/pair")
		})
	}
}
