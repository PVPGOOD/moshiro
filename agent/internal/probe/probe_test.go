package probe

import (
	"context"
	"testing"
	"time"
)

func TestH1H2H3ProbesAndTokenAuth(t *testing.T) {
	srv := NewServer()
	if err := srv.Reconfigure(0, []string{ProtocolH1, ProtocolH2, ProtocolH3}); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	defer srv.Close()

	ready, port, lastErr := srv.Ready()
	if !ready || port <= 0 || lastErr != "" {
		t.Fatalf("expected server ready, ready=%v port=%d err=%q", ready, port, lastErr)
	}

	srv.Authorize("att_test", "ptk_secret_token", time.Minute, 2*1024*1024)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Unauthorized token must fail with HTTP 401.
	bad := Run(ctx, Target{
		AttemptID: "att_bad",
		Host:      "127.0.0.1",
		Port:      port,
		Protocol:  ProtocolH1,
		IPFamily:  "ipv4",
		TaskToken: "ptk_wrong",
		Duration:  2 * time.Second,
		MaxBytes:  64 * 1024,
	})
	if bad.Success || bad.HTTPStatus != 401 {
		t.Fatalf("expected 401 on wrong token, got %+v", bad)
	}

	// Verify H1, H2, and H3 over IPv4 loopback.
	for _, proto := range []string{ProtocolH1, ProtocolH2, ProtocolH3} {
		rep := Run(ctx, Target{
			AttemptID:  "att_test",
			TaskID:     1,
			Direction:  "a_to_b",
			Host:       "127.0.0.1",
			Port:       port,
			Protocol:   proto,
			IPFamily:   "ipv4",
			TaskToken:  "ptk_secret_token",
			Duration:   3 * time.Second,
			MaxBytes:   256 * 1024,
			RTTSamples: 6,
		})
		if !rep.Success {
			t.Fatalf("%s probe failed: %+v", proto, rep)
		}
		if rep.HTTPStatus != 200 || rep.BytesReceived == 0 || len(rep.RTTSamplesMS) == 0 {
			t.Fatalf("%s incomplete report: %+v", proto, rep)
		}
		if rep.IPFamily != "ipv4" || rep.RemoteIP != "127.0.0.1" {
			t.Fatalf("%s unexpected ip family/remote: %s / %s", proto, rep.IPFamily, rep.RemoteIP)
		}
		if proto == ProtocolH3 && rep.TransportMeta["quic_stats"] == nil {
			t.Fatalf("expected quic_stats on h3 report: %+v", rep)
		}
	}
}
