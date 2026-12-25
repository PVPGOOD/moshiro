package probe

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
)

const maxBufferedLightSamples = 1800

// Runner drives autonomous high-frequency small-packet probes and periodic bulk throughput
// probes configured declaratively via config.sync, batching light samples back to Backend.
type Runner struct {
	ctx    context.Context
	cancel context.CancelFunc

	onLightBatch func(samples []LightSample) error
	onBulkReport func(rep Report) error

	mu             sync.Mutex
	lightReportSec int
	maxBandwidthMB int
	paused         bool
	schedHash      string
	workersCancel  context.CancelFunc

	bufMu  sync.Mutex
	buffer []LightSample
	wakeCh chan struct{}
}

func NewRunner(parent context.Context, onLightBatch func([]LightSample) error, onBulkReport func(Report) error) *Runner {
	ctx, cancel := context.WithCancel(parent)
	r := &Runner{
		ctx:            ctx,
		cancel:         cancel,
		onLightBatch:   onLightBatch,
		onBulkReport:   onBulkReport,
		lightReportSec: 3,
		wakeCh:         make(chan struct{}, 1),
	}
	go r.flushLoop()
	return r
}

func (r *Runner) Close() {
	r.mu.Lock()
	if r.workersCancel != nil {
		r.workersCancel()
		r.workersCancel = nil
	}
	r.mu.Unlock()
	r.cancel()
}

// ApplyConfig diffs the declarative schedule list and restarts workers only when schedules change.
func (r *Runner) ApplyConfig(paused bool, lightReportSec, maxBandwidthMB int, schedules []Schedule) {
	if lightReportSec < 1 {
		lightReportSec = 3
	} else if lightReportSec > 30 {
		lightReportSec = 30
	}
	raw, _ := json.Marshal(struct {
		Paused bool       `json:"p"`
		MaxBW  int        `json:"bw"`
		List   []Schedule `json:"s"`
	}{Paused: paused, MaxBW: maxBandwidthMB, List: schedules})
	nextHash := string(raw)

	r.mu.Lock()
	prevReportSec := r.lightReportSec
	r.lightReportSec = lightReportSec
	r.maxBandwidthMB = maxBandwidthMB
	r.paused = paused
	changed := nextHash != r.schedHash
	if changed {
		r.schedHash = nextHash
		if r.workersCancel != nil {
			r.workersCancel()
			r.workersCancel = nil
		}
		if !paused && len(schedules) > 0 {
			wctx, wcancel := context.WithCancel(r.ctx)
			r.workersCancel = wcancel
			for _, sc := range schedules {
				r.startScheduleWorkers(wctx, sc, maxBandwidthMB)
			}
		}
	}
	r.mu.Unlock()

	if prevReportSec != lightReportSec {
		select {
		case r.wakeCh <- struct{}{}:
		default:
		}
	}
}

// TriggerBulk runs a one-off bulk measurement for a Schedule (e.g. admin "Run Now").
func (r *Runner) TriggerBulk(ctx context.Context, sc Schedule, attemptID string) {
	if attemptID == "" {
		attemptID = randomAttemptID()
	}
	r.mu.Lock()
	maxBW := r.maxBandwidthMB
	r.mu.Unlock()
	if sc.MaxBandwidthMB > 0 && (maxBW == 0 || sc.MaxBandwidthMB < maxBW) {
		maxBW = sc.MaxBandwidthMB
	}
	r.executeBulk(ctx, sc, attemptID, maxBW)
}

func (r *Runner) enqueueLight(s LightSample) {
	r.bufMu.Lock()
	if len(r.buffer) >= maxBufferedLightSamples {
		copy(r.buffer, r.buffer[len(r.buffer)-maxBufferedLightSamples+1:])
		r.buffer = r.buffer[:maxBufferedLightSamples-1]
	}
	r.buffer = append(r.buffer, s)
	r.bufMu.Unlock()
}

func (r *Runner) flushLoop() {
	getInterval := func() time.Duration {
		r.mu.Lock()
		sec := r.lightReportSec
		r.mu.Unlock()
		if sec < 1 {
			sec = 3
		}
		return time.Duration(sec) * time.Second
	}
	timer := time.NewTimer(getInterval())
	defer timer.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-r.wakeCh:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(getInterval())
		case <-timer.C:
			r.flushNow()
			timer.Reset(getInterval())
		}
	}
}

func (r *Runner) flushNow() {
	if r.onLightBatch == nil {
		return
	}
	r.bufMu.Lock()
	if len(r.buffer) == 0 {
		r.bufMu.Unlock()
		return
	}
	// Send up to 300 samples per batch so reconnect catch-ups stay bounded.
	n := len(r.buffer)
	if n > 300 {
		n = 300
	}
	batch := make([]LightSample, n)
	copy(batch, r.buffer[:n])
	r.bufMu.Unlock()

	if err := r.onLightBatch(batch); err == nil {
		r.bufMu.Lock()
		if len(r.buffer) >= n {
			r.buffer = append(r.buffer[:0], r.buffer[n:]...)
		} else {
			r.buffer = r.buffer[:0]
		}
		r.bufMu.Unlock()
	}
}

type familyTarget struct {
	family string
	host   string
}

func resolveScheduleTargets(ctx context.Context, sc Schedule) []familyTarget {
	var targets []familyTarget
	reqFam := strings.ToLower(strings.TrimSpace(sc.IPFamily))
	switch reqFam {
	case "dual":
		if sc.TargetHostV4 != "" || sc.TargetHostV6 != "" {
			if sc.TargetHostV4 != "" {
				targets = append(targets, familyTarget{family: "ipv4", host: sc.TargetHostV4})
			}
			if sc.TargetHostV6 != "" {
				targets = append(targets, familyTarget{family: "ipv6", host: sc.TargetHostV6})
			}
		} else {
			for _, fam := range ResolveFamilies(ctx, sc.TargetHost, reqFam) {
				targets = append(targets, familyTarget{family: fam, host: sc.TargetHost})
			}
		}
	case "ipv6":
		h := sc.TargetHostV6
		if h == "" {
			h = sc.TargetHost
		}
		if h != "" {
			targets = append(targets, familyTarget{family: "ipv6", host: h})
		}
	case "ipv4":
		h := sc.TargetHostV4
		if h == "" {
			h = sc.TargetHost
		}
		if h != "" {
			targets = append(targets, familyTarget{family: "ipv4", host: h})
		}
	default:
		for _, fam := range ResolveFamilies(ctx, sc.TargetHost, reqFam) {
			h := sc.TargetHost
			if fam == "ipv4" && sc.TargetHostV4 != "" {
				h = sc.TargetHostV4
			} else if fam == "ipv6" && sc.TargetHostV6 != "" {
				h = sc.TargetHostV6
			}
			if h != "" {
				targets = append(targets, familyTarget{family: fam, host: h})
			}
		}
	}
	return targets
}

func (r *Runner) startScheduleWorkers(ctx context.Context, sc Schedule, maxBW int) {
	protocols := sc.Protocols
	if len(protocols) == 0 {
		protocols = []string{ProtocolTCP, ProtocolQUIC}
	}
	if sc.MaxBandwidthMB > 0 && (maxBW == 0 || sc.MaxBandwidthMB < maxBW) {
		maxBW = sc.MaxBandwidthMB
	}

	if sc.LightEnabled {
		intervalSec := sc.LightIntervalSec
		if intervalSec < 1 {
			intervalSec = 1
		}
		payloadBytes := sc.LightPayloadBytes
		if payloadBytes < 32 {
			payloadBytes = 64
		} else if payloadBytes > 1200 {
			payloadBytes = 1200
		}
		targets := resolveScheduleTargets(ctx, sc)
		for _, ft := range targets {
			for _, proto := range protocols {
				ftCopy := ft
				protoCopy := proto
				go r.runLightLoop(ctx, sc, ftCopy, protoCopy, time.Duration(intervalSec)*time.Second, payloadBytes)
			}
		}
	}

	if sc.BulkEnabled && sc.BulkIntervalSec >= 60 {
		interval := time.Duration(sc.BulkIntervalSec) * time.Second
		go func() {
			// Short initial jitter so newly configured tasks get an initial throughput baseline quickly.
			firstWait := 12 * time.Second
			if interval < firstWait {
				firstWait = interval
			}
			timer := time.NewTimer(firstWait)
			defer timer.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-timer.C:
					r.executeBulk(ctx, sc, randomAttemptID(), maxBW)
					timer.Reset(interval)
				}
			}
		}()
	}
}

func (r *Runner) executeBulk(ctx context.Context, sc Schedule, attemptID string, maxBW int) {
	if r.onBulkReport == nil {
		return
	}
	dur := time.Duration(sc.DurationSec) * time.Second
	if dur <= 0 {
		dur = 8 * time.Second
	}
	maxBytes := int64(sc.MaxBytesMB) * 1024 * 1024
	if maxBytes <= 0 {
		maxBytes = 16 * 1024 * 1024
	}
	protocols := sc.Protocols
	if len(protocols) == 0 {
		protocols = []string{ProtocolTCP, ProtocolQUIC}
	}
	targets := resolveScheduleTargets(ctx, sc)
	for _, ft := range targets {
		for _, proto := range protocols {
			if ctx.Err() != nil {
				return
			}
			pctx, cancel := context.WithTimeout(ctx, dur+12*time.Second)
			rep := Run(pctx, Target{
				AttemptID:      attemptID,
				TaskID:         sc.TaskID,
				SourceAgentID:  sc.SourceAgentID,
				TargetAgentID:  sc.TargetAgentID,
				Direction:      sc.Direction,
				Host:           ft.host,
				Port:           sc.TargetPort,
				Protocol:       proto,
				IPFamily:       ft.family,
				TaskToken:      sc.Token,
				Duration:       dur,
				MaxBytes:       maxBytes,
				MaxBandwidthMB: maxBW,
			})
			cancel()
			_ = r.onBulkReport(rep)
		}
	}
}

func (r *Runner) runLightLoop(ctx context.Context, sc Schedule, ft familyTarget, proto string, interval time.Duration, payloadBytes int) {
	if proto == ProtocolQUIC {
		r.runLightQUICLoop(ctx, sc, ft, interval, payloadBytes)
		return
	}
	r.runLightTCPLoop(ctx, sc, ft, proto, proto == ProtocolTLS, interval, payloadBytes)
}

func (r *Runner) runLightTCPLoop(ctx context.Context, sc Schedule, ft familyTarget, proto string, useTLS bool, interval time.Duration, payloadBytes int) {
	addr := net.JoinHostPort(ft.host, strconv.Itoa(sc.TargetPort))
	network := tcpNetworkForFamily(ft.family)
	payload := sharedProbePayload()[:payloadBytes]
	echoBuf := make([]byte, payloadBytes)

	var conn net.Conn
	var rawTCP *net.TCPConn
	var br *bufio.Reader
	var prevRetrans int64
	var seq uint32

	closeConn := func() {
		if conn != nil {
			_ = conn.Close()
			conn = nil
			rawTCP = nil
			br = nil
			prevRetrans = 0
		}
	}
	defer closeConn()

	dial := func() (float64, float64, string, error) {
		closeConn()
		dctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		cStart := time.Now()
		rc, err := (&net.Dialer{Timeout: 4 * time.Second}).DialContext(dctx, network, addr)
		if err != nil {
			return 0, 0, ft.family, err
		}
		connectMS := ms(time.Since(cStart))
		fam, _ := ipFamilyOf(rc.RemoteAddr().String())
		tc, _ := rc.(*net.TCPConn)
		if tc != nil {
			_ = tc.SetNoDelay(true)
		}
		var active net.Conn = rc
		var tlsMS float64
		if useTLS {
			tStart := time.Now()
			tlsConn := tls.Client(rc, &tls.Config{
				ServerName:         TLSSNI,
				InsecureSkipVerify: true,
				NextProtos:         []string{"moshiro-tls"},
				MinVersion:         tls.VersionTLS13,
			})
			if err := tlsConn.HandshakeContext(dctx); err != nil {
				_ = rc.Close()
				return connectMS, 0, fam, err
			}
			tlsMS = ms(time.Since(tStart))
			active = tlsConn
		}
		_ = active.SetDeadline(time.Now().Add(4 * time.Second))
		reader := bufio.NewReaderSize(active, 4096)
		if useTLS {
			_, err = fmt.Fprintf(active, "AUTH %s\n", sc.Token)
		} else {
			_, err = fmt.Fprintf(active, "%sAUTH %s\n", RawTCPMagic, sc.Token)
		}
		if err != nil {
			_ = active.Close()
			return connectMS, tlsMS, fam, err
		}
		resp, err := reader.ReadString('\n')
		if err != nil || strings.TrimSpace(resp) != "OK" {
			_ = active.Close()
			if err == nil {
				err = fmt.Errorf("auth failed")
			}
			return connectMS, tlsMS, fam, err
		}
		conn = active
		rawTCP = tc
		br = reader
		if tc != nil {
			if ti, ok := readTCPInfo(tc); ok {
				prevRetrans = ti.Retransmits
			}
		}
		return connectMS, tlsMS, fam, nil
	}

	resolvedFam := ft.family
	if resolvedFam == "" || resolvedFam == "auto" {
		resolvedFam = "ipv4"
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	pingTimeout := maxDur(minDur(interval*2, 3*time.Second), 1500*time.Millisecond)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		seq++
		ts := time.Now().UTC().Unix()
		var connectMS, tlsMS float64
		if conn == nil {
			var err error
			var fam string
			connectMS, tlsMS, fam, err = dial()
			if fam == "ipv4" || fam == "ipv6" {
				resolvedFam = fam
			}
			if err != nil {
				r.enqueueLight(LightSample{
					TaskID:    sc.TaskID,
					Direction: sc.Direction,
					Protocol:  proto,
					IPFamily:  resolvedFam,
					TS:        ts,
					Seq:       seq,
					OK:        false,
					ConnectMS: connectMS,
					TLSMS:     tlsMS,
					ErrorKind: classifyError(err),
				})
				continue
			}
		}

		_ = conn.SetDeadline(time.Now().Add(pingTimeout))
		pStart := time.Now()
		if _, err := fmt.Fprintf(conn, "PING %d\n", payloadBytes); err != nil {
			closeConn()
			r.enqueueLight(LightSample{
				TaskID: sc.TaskID, Direction: sc.Direction, Protocol: proto, IPFamily: resolvedFam,
				TS: ts, Seq: seq, OK: false, ConnectMS: connectMS, TLSMS: tlsMS, ErrorKind: classifyError(err),
			})
			continue
		}
		if _, err := conn.Write(payload); err != nil {
			closeConn()
			r.enqueueLight(LightSample{
				TaskID: sc.TaskID, Direction: sc.Direction, Protocol: proto, IPFamily: resolvedFam,
				TS: ts, Seq: seq, OK: false, ConnectMS: connectMS, TLSMS: tlsMS, ErrorKind: classifyError(err),
			})
			continue
		}
		hdr, err := br.ReadString('\n')
		if err != nil || !strings.HasPrefix(hdr, "PONG ") {
			closeConn()
			kind := classifyError(err)
			if err == nil {
				kind = "protocol_error"
			}
			r.enqueueLight(LightSample{
				TaskID: sc.TaskID, Direction: sc.Direction, Protocol: proto, IPFamily: resolvedFam,
				TS: ts, Seq: seq, OK: false, ConnectMS: connectMS, TLSMS: tlsMS, ErrorKind: kind,
			})
			continue
		}
		if _, err := io.ReadFull(br, echoBuf); err != nil {
			closeConn()
			r.enqueueLight(LightSample{
				TaskID: sc.TaskID, Direction: sc.Direction, Protocol: proto, IPFamily: resolvedFam,
				TS: ts, Seq: seq, OK: false, ConnectMS: connectMS, TLSMS: tlsMS, ErrorKind: classifyError(err),
			})
			continue
		}
		rtt := ms(time.Since(pStart))
		var retransDelta int64
		if rawTCP != nil {
			if ti, ok := readTCPInfo(rawTCP); ok {
				if ti.Retransmits >= prevRetrans {
					retransDelta = ti.Retransmits - prevRetrans
				}
				prevRetrans = ti.Retransmits
			}
		}
		r.enqueueLight(LightSample{
			TaskID:       sc.TaskID,
			Direction:    sc.Direction,
			Protocol:     proto,
			IPFamily:     resolvedFam,
			TS:           ts,
			Seq:          seq,
			OK:           true,
			RTTMS:        rtt,
			ConnectMS:    connectMS,
			TLSMS:        tlsMS,
			RetransDelta: retransDelta,
			ErrorKind:    "ok",
		})
	}
}

func (r *Runner) runLightQUICLoop(ctx context.Context, sc Schedule, ft familyTarget, interval time.Duration, payloadBytes int) {
	addr := net.JoinHostPort(ft.host, strconv.Itoa(sc.TargetPort))
	udpNet := udpNetworkForFamily(ft.family)

	var pc *net.UDPConn
	var qc *quic.Conn
	var ctrlStream *quic.Stream
	var recvCancel context.CancelFunc
	var ackMu sync.Mutex
	ackChans := make(map[uint32]chan time.Time)
	var seq uint32

	closeConn := func() {
		if recvCancel != nil {
			recvCancel()
			recvCancel = nil
		}
		if ctrlStream != nil {
			_ = ctrlStream.Close()
			ctrlStream = nil
		}
		if qc != nil {
			_ = qc.CloseWithError(0, "done")
			qc = nil
		}
		if pc != nil {
			_ = pc.Close()
			pc = nil
		}
		ackMu.Lock()
		for k := range ackChans {
			delete(ackChans, k)
		}
		ackMu.Unlock()
	}
	defer closeConn()

	dial := func() (float64, string, error) {
		closeConn()
		dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		udpAddr, err := net.ResolveUDPAddr(udpNet, addr)
		if err != nil {
			return 0, ft.family, err
		}
		connPC, err := net.ListenUDP(udpNet, nil)
		if err != nil {
			return 0, ft.family, err
		}
		tlsCfg := &tls.Config{
			ServerName:         QUICSNI,
			InsecureSkipVerify: true,
			NextProtos:         []string{QUICALPN},
			MinVersion:         tls.VersionTLS13,
		}
		qCfg := &quic.Config{
			HandshakeIdleTimeout: 5 * time.Second,
			MaxIdleTimeout:       45 * time.Second,
			KeepAlivePeriod:      15 * time.Second,
			EnableDatagrams:      true,
		}
		hStart := time.Now()
		qconn, err := quic.Dial(dctx, connPC, udpAddr, tlsCfg, qCfg)
		if err != nil {
			_ = connPC.Close()
			return 0, ft.family, err
		}
		hsMS := ms(time.Since(hStart))
		fam, _ := ipFamilyOf(qconn.RemoteAddr().String())

		stream, err := qconn.OpenStreamSync(dctx)
		if err != nil {
			_ = qconn.CloseWithError(0, "stream_err")
			_ = connPC.Close()
			return hsMS, fam, err
		}
		_ = stream.SetDeadline(time.Now().Add(4 * time.Second))
		br := bufio.NewReaderSize(stream, 1024)
		if _, err := fmt.Fprintf(stream, "AUTH %s\n", sc.Token); err != nil {
			_ = stream.Close()
			_ = qconn.CloseWithError(0, "auth_err")
			_ = connPC.Close()
			return hsMS, fam, err
		}
		resp, err := br.ReadString('\n')
		if err != nil || strings.TrimSpace(resp) != "OK" {
			_ = stream.Close()
			_ = qconn.CloseWithError(0, "auth_denied")
			_ = connPC.Close()
			if err == nil {
				err = fmt.Errorf("quic auth failed")
			}
			return hsMS, fam, err
		}
		_ = stream.SetDeadline(time.Time{})

		rctx, rcancel := context.WithCancel(ctx)
		pc = connPC
		qc = qconn
		ctrlStream = stream
		recvCancel = rcancel

		go func(c *quic.Conn, rc context.Context) {
			for {
				msg, err := c.ReceiveDatagram(rc)
				if err != nil {
					return
				}
				if ackSeq, ok := ParseDatagramAck(msg); ok {
					now := time.Now()
					ackMu.Lock()
					ch := ackChans[ackSeq]
					ackMu.Unlock()
					if ch != nil {
						select {
						case ch <- now:
						default:
						}
					}
				}
			}
		}(qconn, rctx)
		return hsMS, fam, nil
	}

	resolvedFam := ft.family
	if resolvedFam == "" || resolvedFam == "auto" {
		resolvedFam = "ipv4"
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	dgramTimeout := minDur(maxDur(interval, 1200*time.Millisecond), 2500*time.Millisecond)
	consecTimeouts := 0

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		seq++
		ts := time.Now().UTC().Unix()
		var hsMS float64
		if qc == nil || qc.Context().Err() != nil {
			var err error
			var fam string
			hsMS, fam, err = dial()
			if fam == "ipv4" || fam == "ipv6" {
				resolvedFam = fam
			}
			if err != nil {
				r.enqueueLight(LightSample{
					TaskID: sc.TaskID, Direction: sc.Direction, Protocol: ProtocolQUIC, IPFamily: resolvedFam,
					TS: ts, Seq: seq, OK: false, ConnectMS: hsMS, TLSMS: hsMS, ErrorKind: classifyError(err),
				})
				continue
			}
			consecTimeouts = 0
		}

		ch := make(chan time.Time, 1)
		ackMu.Lock()
		ackChans[seq] = ch
		ackMu.Unlock()

		pkt := BuildDatagramPing(seq, payloadBytes)
		sendStart := time.Now()
		err := qc.SendDatagram(pkt)
		if err != nil {
			ackMu.Lock()
			delete(ackChans, seq)
			ackMu.Unlock()
			closeConn()
			r.enqueueLight(LightSample{
				TaskID: sc.TaskID, Direction: sc.Direction, Protocol: ProtocolQUIC, IPFamily: resolvedFam,
				TS: ts, Seq: seq, OK: false, ConnectMS: hsMS, TLSMS: hsMS, ErrorKind: classifyError(err),
			})
			continue
		}

		waitTimer := time.NewTimer(dgramTimeout)
		select {
		case <-ctx.Done():
			waitTimer.Stop()
			return
		case ackAt := <-ch:
			waitTimer.Stop()
			consecTimeouts = 0
			r.enqueueLight(LightSample{
				TaskID:    sc.TaskID,
				Direction: sc.Direction,
				Protocol:  ProtocolQUIC,
				IPFamily:  resolvedFam,
				TS:        ts,
				Seq:       seq,
				OK:        true,
				RTTMS:     ms(ackAt.Sub(sendStart)),
				ConnectMS: hsMS,
				TLSMS:     hsMS,
				ErrorKind: "ok",
			})
		case <-waitTimer.C:
			consecTimeouts++
			if consecTimeouts >= 5 {
				closeConn()
			}
			r.enqueueLight(LightSample{
				TaskID:    sc.TaskID,
				Direction: sc.Direction,
				Protocol:  ProtocolQUIC,
				IPFamily:  resolvedFam,
				TS:        ts,
				Seq:       seq,
				OK:        false,
				ConnectMS: hsMS,
				TLSMS:     hsMS,
				ErrorKind: "timeout",
			})
		}
		ackMu.Lock()
		delete(ackChans, seq)
		ackMu.Unlock()
	}
}

func randomAttemptID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "blk_" + hex.EncodeToString(b[:])
}
