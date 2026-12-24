package diag

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"moshiro-agent/internal/probe"
)

func TestDNSWireBuildAndParse(t *testing.T) {
	pkt, id, err := buildDNSQuery("example.com", dnsTypeA)
	if err != nil {
		t.Fatalf("buildDNSQuery failed: %v", err)
	}
	if len(pkt) < 25 || id == 0 {
		t.Fatalf("unexpected dns query packet len=%d id=%d", len(pkt), id)
	}
}

func TestDiagHTTPAndPMTUAndPingLoopback(t *testing.T) {
	// 1. Local HTTP test server
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Alt-Svc", `h3=":443"; ma=86400`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("hello-moshiro"))
	}))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	hRes := Run(ctx, Request{Kind: KindHTTP, Target: ts.URL, IPFamily: "ipv4"})
	if !hRes.Success || hRes.HTTP == nil || hRes.HTTP.HTTPStatus != 200 || !hRes.HTTP.H3Advertised {
		t.Fatalf("HTTP diag failed: %+v (http=%+v)", hRes, hRes.HTTP)
	}

	// 2. Peer Agent UDP DF PMTU test against local probe.Server
	srv := probe.NewServer()
	defer srv.Close()
	if err := srv.Reconfigure(0, []string{probe.ProtocolH3, probe.ProtocolQUIC}); err != nil {
		t.Fatalf("probe server reconfigure failed: %v", err)
	}
	_, port, _ := srv.Ready()

	pRes := Run(ctx, Request{
		Kind:        KindPMTU,
		Target:      "127.0.0.1",
		Port:        port,
		IPFamily:    "ipv4",
		IsPeerAgent: true,
	})
	if !pRes.Success || pRes.PMTU == nil || !pRes.PMTU.QUIC1200OK || pRes.PMTU.PMTUBytes < 1200 {
		t.Fatalf("PMTU diag failed: %+v (pmtu=%+v)", pRes, pRes.PMTU)
	}

	// 3. Ping loopback (provide listening loopback port for ICMP-restricted environments that fall back to TCP ping)
	tsPort := ts.Listener.Addr().(*net.TCPAddr).Port
	pingRes := Run(ctx, Request{
		Kind:     KindPing,
		Target:   "127.0.0.1",
		Port:     tsPort,
		Count:    3,
		IPFamily: "ipv4",
	})
	if !pingRes.Success || pingRes.Ping == nil || pingRes.Ping.Received == 0 {
		t.Fatalf("Ping diag failed: %+v (ping=%+v)", pingRes, pingRes.Ping)
	}

	// 4. Trace loopback
	trRes := Run(ctx, Request{
		Kind:     KindTrace,
		Target:   "127.0.0.1",
		MaxHops:  3,
		Queries:  1,
		IPFamily: "ipv4",
	})
	if !trRes.Success || trRes.Trace == nil || len(trRes.Trace.Hops) == 0 {
		t.Fatalf("Trace diag failed: %+v (trace=%+v)", trRes, trRes.Trace)
	}
}
