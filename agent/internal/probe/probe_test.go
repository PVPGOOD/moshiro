package probe

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestProbeServerAndAllProtocols(t *testing.T) {
	srv := NewServer()
	defer srv.Close()

	if err := srv.Reconfigure(0, []string{ProtocolH1, ProtocolH2, ProtocolH3, ProtocolTCP, ProtocolQUIC}); err != nil {
		t.Fatalf("reconfigure failed: %v", err)
	}
	ready, port, lastErr := srv.Ready()
	if !ready || port <= 0 {
		t.Fatalf("expected probe server ready with valid port, got ready=%v port=%d err=%q", ready, port, lastErr)
	}

	srv.Authorize("attempt-1", "secret-token-123", time.Minute, 8*1024*1024)

	for _, proto := range []string{ProtocolH1, ProtocolH2, ProtocolH3, ProtocolTCP, ProtocolQUIC} {
		t.Run(proto, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()

			rep := Run(ctx, Target{
				AttemptID:  "attempt-1",
				TaskID:     1,
				Direction:  "a_to_b",
				Host:       "127.0.0.1",
				Port:       port,
				Protocol:   proto,
				IPFamily:   "ipv4",
				TaskToken:  "secret-token-123",
				Duration:   4 * time.Second,
				MaxBytes:   512 * 1024,
				RTTSamples: 5,
			})
			if !rep.Success {
				t.Fatalf("%s probe failed: kind=%s err=%s", proto, rep.ErrorKind, rep.Error)
			}
			if len(rep.RTTSamplesMS) == 0 {
				t.Fatalf("%s expected RTT samples, got none", proto)
			}
			if rep.BytesReceived <= 0 {
				t.Fatalf("%s expected bytes received > 0, got %d", proto, rep.BytesReceived)
			}
			if rep.BytesSent <= 0 {
				t.Fatalf("%s expected bytes sent > 0, got %d", proto, rep.BytesSent)
			}
			if rep.ThroughputMbps <= 0 || rep.UploadMbps <= 0 {
				t.Fatalf("%s expected download & upload throughput > 0, got down=%.2f up=%.2f", proto, rep.ThroughputMbps, rep.UploadMbps)
			}
			if rep.FinalState != "closed" || len(rep.StateTrace) < 4 {
				t.Fatalf("%s expected clean state machine closure, got final=%q trace=%v", proto, rep.FinalState, rep.StateTrace)
			}
		})
	}

	t.Run("udp_pmtu_echo", func(t *testing.T) {
		conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: port})
		if err != nil {
			t.Fatalf("dial udp failed: %v", err)
		}
		defer conn.Close()
		pkt := BuildPMTUPacket(42, 1200)
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		if _, err := conn.Write(pkt); err != nil {
			t.Fatalf("write pmtu pkt: %v", err)
		}
		var resp [64]byte
		n, err := conn.Read(resp[:])
		if err != nil {
			t.Fatalf("read pmtu ack: %v", err)
		}
		seq, echoedLen, ok := ParsePMTUAck(resp[:n])
		if !ok || seq != 42 || echoedLen != 1200 {
			t.Fatalf("unexpected pmtu ack: ok=%v seq=%d len=%d", ok, seq, echoedLen)
		}
	})

	t.Run("unauthorized_rejected", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, proto := range []string{ProtocolH1, ProtocolTCP, ProtocolQUIC} {
			rep := Run(ctx, Target{
				AttemptID:  "attempt-bad",
				Host:       "127.0.0.1",
				Port:       port,
				Protocol:   proto,
				IPFamily:   "ipv4",
				TaskToken:  "wrong-token",
				Duration:   2 * time.Second,
				RTTSamples: 2,
			})
			if rep.Success {
				t.Fatalf("expected %s probe with invalid token to fail", proto)
			}
		}
	})

	t.Run("listener_status_reports_tcp_and_quic", func(t *testing.T) {
		st := srv.Status()
		if !st.Ready || !st.TCPReady || !st.QUICReady || st.QUICALPN != "h3" {
			t.Fatalf("unexpected listener status: %+v", st)
		}
	})
}

type slowReader struct {
	chunkBytes int
	delay      time.Duration
}

func (s *slowReader) Read(p []byte) (int, error) {
	time.Sleep(s.delay)
	n := s.chunkBytes
	if n > len(p) {
		n = len(p)
	}
	for i := 0; i < n; i++ {
		p[i] = byte(i)
	}
	return n, nil
}

func TestAdaptiveConsumeDegradedEarlyStop(t *testing.T) {
	// ~16 KB/s (~0.13 Mbps) simulates severe peak-hour congestion; should fail-fast around ~1s instead of reading 4 MB.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sr := &slowReader{chunkBytes: 4096, delay: 260 * time.Millisecond}
	out := adaptiveConsume(ctx, sr, 4*1024*1024, 4*time.Second, 0)
	if out.EarlyStopReason != "degraded_rate" {
		t.Fatalf("expected degraded_rate early stop, got %+v", out)
	}
	if out.SavedBytes <= 3*1024*1024 {
		t.Fatalf("expected >3MB saved on degraded peak link, got %+v", out)
	}
}
