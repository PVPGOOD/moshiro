package probe

import (
	"context"
	"testing"
	"time"
)

func TestProbeTCPAndQUIC(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// TCP echo round-trip probe.
	ln, err := StartTCPEcho(ctx, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartTCPEcho: %v", err)
	}
	tcpRep := RunTCP(ctx, ln.Addr().String(), 2*time.Second, 256*1024)
	if !tcpRep.Success || tcpRep.BytesReceived != 256*1024 {
		t.Fatalf("TCP probe failed: %+v", tcpRep)
	}

	// Official golang.org/x/net/quic echo round-trip probe.
	tlsCfg, err := GenerateSelfSignedTLS()
	if err != nil {
		t.Fatalf("GenerateSelfSignedTLS: %v", err)
	}
	ep, err := StartQUICEcho(ctx, "127.0.0.1:0", tlsCfg)
	if err != nil {
		t.Fatalf("StartQUICEcho: %v", err)
	}
	quicRep := RunQUIC(ctx, ep.LocalAddr().String(), 2*time.Second, 256*1024)
	if !quicRep.Success || quicRep.BytesReceived != 256*1024 {
		t.Fatalf("QUIC probe failed: %+v", quicRep)
	}
}
