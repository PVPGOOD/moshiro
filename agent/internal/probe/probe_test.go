package probe

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"
)

func TestProbeServerAndTransportProtocols(t *testing.T) {
	srv := NewServer()
	defer srv.Close()

	if err := srv.Reconfigure(0, []string{ProtocolTCP, ProtocolTLS, ProtocolQUIC}); err != nil {
		t.Fatalf("reconfigure failed: %v", err)
	}
	ready, port, lastErr := srv.Ready()
	if !ready || port <= 0 {
		t.Fatalf("expected probe server ready with valid port, got ready=%v port=%d err=%q", ready, port, lastErr)
	}

	srv.SetPeerGrants([]PeerGrant{{TaskID: 1, Token: "secret-token-123", MaxBytesMB: 8}})

	for _, proto := range []string{ProtocolTCP, ProtocolTLS, ProtocolQUIC} {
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
			if rep.BytesReceived <= 0 || rep.BytesSent <= 0 {
				t.Fatalf("%s expected bytes transferred > 0, got rx=%d tx=%d", proto, rep.BytesReceived, rep.BytesSent)
			}
			if rep.ThroughputMbps <= 0 || rep.UploadMbps <= 0 {
				t.Fatalf("%s expected throughput > 0, got down=%.2f up=%.2f", proto, rep.ThroughputMbps, rep.UploadMbps)
			}
			if rep.FinalState != "closed" || len(rep.StateTrace) < 4 {
				t.Fatalf("%s expected clean state machine closure, got final=%q", proto, rep.FinalState)
			}
		})
	}

	t.Run("runner_light_samples_tcp_tls_quic", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()

		var mu sync.Mutex
		seen := make(map[string]int)
		runner := NewRunner(ctx, func(batch []LightSample) error {
			mu.Lock()
			for _, s := range batch {
				if s.OK {
					seen[s.Protocol]++
				}
			}
			mu.Unlock()
			return nil
		}, nil)
		defer runner.Close()

		runner.ApplyConfig(false, 1, 0, []Schedule{{
			TaskID:            1,
			Direction:         "a_to_b",
			TargetHost:        "127.0.0.1",
			TargetPort:        port,
			Protocols:         []string{ProtocolTCP, ProtocolTLS, ProtocolQUIC},
			IPFamily:          "ipv4",
			Token:             "secret-token-123",
			LightEnabled:      true,
			LightIntervalSec:  1,
			LightPayloadBytes: 64,
			BulkEnabled:       false,
		}})

		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			ok := seen[ProtocolTCP] > 0 && seen[ProtocolTLS] > 0 && seen[ProtocolQUIC] > 0
			mu.Unlock()
			if ok {
				return
			}
			time.Sleep(150 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("expected light samples for tcp/tls/quic, got %+v", seen)
	})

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
		for _, proto := range []string{ProtocolTCP, ProtocolTLS, ProtocolQUIC} {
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
		if !st.Ready || !st.TCPReady || !st.QUICReady || st.QUICALPN != QUICALPN {
			t.Fatalf("unexpected listener status: %+v", st)
		}
	})
}
