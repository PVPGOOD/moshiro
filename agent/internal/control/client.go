package control

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"moshiro-agent/internal/buildinfo"
	"moshiro-agent/internal/diag"
	"moshiro-agent/internal/enroll"
	"moshiro-agent/internal/localapi"
	"moshiro-agent/internal/probe"
	"moshiro-agent/internal/selfupdate"
	"moshiro-agent/internal/telemetry"
)

const ProtocolVersion = 1

type Envelope struct {
	V       int             `json:"v"`
	Type    string          `json:"type"`
	TS      string          `json:"ts"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

type HelloPayload struct {
	Version              string              `json:"version"`
	Commit               string              `json:"commit"`
	BuildTime            string              `json:"build_time"`
	GoVersion            string              `json:"go_version"`
	RuntimeMode          string              `json:"runtime_mode"`
	OS                   string              `json:"os"`
	Arch                 string              `json:"arch"`
	Protocols            []string            `json:"protocols"`
	ProbePort            int                 `json:"probe_port"`
	ProbeReady           bool                `json:"probe_ready"`
	TCPReady             bool                `json:"tcp_ready"`
	QUICReady            bool                `json:"quic_ready"`
	QUICALPN             string              `json:"quic_alpn,omitempty"`
	QUICError            string              `json:"quic_error,omitempty"`
	PublicIPv4           string              `json:"public_ipv4,omitempty"`
	PublicIPv6           string              `json:"public_ipv6,omitempty"`
	ConfigAppliedVersion int                 `json:"config_applied_version,omitempty"`
	Telemetry            *telemetry.Snapshot `json:"telemetry,omitempty"`
}

type HeartbeatPayload struct {
	WorkState            string              `json:"work_state"`
	ProbeReady           bool                `json:"probe_ready"`
	TCPReady             bool                `json:"tcp_ready"`
	QUICReady            bool                `json:"quic_ready"`
	QUICALPN             string              `json:"quic_alpn,omitempty"`
	QUICError            string              `json:"quic_error,omitempty"`
	PublicIPv4           string              `json:"public_ipv4,omitempty"`
	PublicIPv6           string              `json:"public_ipv6,omitempty"`
	ConfigAppliedVersion int                 `json:"config_applied_version,omitempty"`
	LastError            string              `json:"last_error,omitempty"`
	Telemetry            *telemetry.Snapshot `json:"telemetry,omitempty"`
}

type ConfigSyncPayload struct {
	ConfigVersion          int      `json:"config_version"`
	ProbePort              int      `json:"probe_port"`
	Protocols              []string `json:"protocols"`
	HeartbeatSec           int      `json:"heartbeat_sec"`
	MaxBandwidthMB         int      `json:"max_bandwidth_mb"`
	MaxConcurrency         int      `json:"max_concurrency"`
	AutoUpdate             bool     `json:"auto_update"`
	UpdateCheckIntervalMin int      `json:"update_check_interval_min"`
	UpdateChannel          string   `json:"update_channel"`
	UpdatePinnedVersion    string   `json:"update_pinned_version,omitempty"`
	UpdateDownloadBase     string   `json:"update_download_base,omitempty"`
	UpdatePaused           bool     `json:"update_paused"`
	Paused                 bool     `json:"paused"`
}

type ConfigAckPayload struct {
	ConfigVersion int    `json:"config_version"`
	ProbePort     int    `json:"probe_port"`
	ProbeReady    bool   `json:"probe_ready"`
	TCPReady      bool   `json:"tcp_ready"`
	QUICReady     bool   `json:"quic_ready"`
	QUICALPN      string `json:"quic_alpn,omitempty"`
	QUICError     string `json:"quic_error,omitempty"`
	Error         string `json:"error,omitempty"`
}

type UpdateTriggerPayload struct {
	Force         bool   `json:"force,omitempty"`
	TargetVersion string `json:"target_version,omitempty"`
}

type ProbePreparePayload struct {
	AttemptID   string   `json:"attempt_id"`
	TaskToken   string   `json:"task_token"`
	Protocols   []string `json:"protocols"`
	DurationSec int      `json:"duration_sec"`
	MaxBytesMB  int      `json:"max_bytes_mb"`
	TTLSec      int      `json:"ttl_sec"`
}

type ProbeReadyPayload struct {
	AttemptID string `json:"attempt_id"`
	ProbePort int    `json:"probe_port"`
	Ready     bool   `json:"ready"`
	Error     string `json:"error,omitempty"`
}

type ProbeStartPayload struct {
	AttemptID      string   `json:"attempt_id"`
	TaskID         int64    `json:"task_id"`
	SourceAgentID  int64    `json:"source_agent_id"`
	TargetAgentID  int64    `json:"target_agent_id"`
	Direction      string   `json:"direction"`
	TargetHost     string   `json:"target_host"`
	TargetHostV4   string   `json:"target_host_v4,omitempty"`
	TargetHostV6   string   `json:"target_host_v6,omitempty"`
	TargetPort     int      `json:"target_port"`
	Protocols      []string `json:"protocols"`
	IPFamily       string   `json:"ip_family,omitempty"`
	TaskToken      string   `json:"task_token"`
	DurationSec    int      `json:"duration_sec"`
	MaxBytesMB     int      `json:"max_bytes_mb"`
	MaxBandwidthMB int      `json:"max_bandwidth_mb,omitempty"`
}

type Options struct {
	ConfigPath    string
	UpdateAPIBase string
}

func detectRuntimeMode() string {
	if _, err := osStat("/.dockerenv"); err == nil {
		return "container"
	}
	return "native"
}

var osStat = func(string) (any, error) { return nil, fmt.Errorf("skip") }

func wsEndpoint(backendURL string) (string, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(backendURL), "/"))
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/api/v1/agent/connect"
	return u.String(), nil
}

type runtimeState struct {
	mu               sync.RWMutex
	cfg              enroll.Config
	configPath       string
	cliUpdateAPIBase string
	updatePaused     bool
	updateWakeCh     chan struct{}
	activeProbes     atomic.Int32
	updating         atomic.Bool

	probeSlotMu sync.Mutex
	probeSlots  int

	writeMu sync.Mutex
	conn    *websocket.Conn

	probeSrv  *probe.Server
	collector *telemetry.Collector
	updater   *selfupdate.Updater
	api       *localapi.Server
}

func (rs *runtimeState) acquireProbeSlot(ctx context.Context) bool {
	for {
		rs.mu.RLock()
		limit := rs.cfg.MaxConcurrency
		rs.mu.RUnlock()
		if limit <= 0 {
			limit = 2
		}
		rs.probeSlotMu.Lock()
		if rs.probeSlots < limit {
			rs.probeSlots++
			rs.probeSlotMu.Unlock()
			return true
		}
		rs.probeSlotMu.Unlock()
		select {
		case <-ctx.Done():
			return false
		case <-time.After(150 * time.Millisecond):
		}
	}
}

func (rs *runtimeState) releaseProbeSlot() {
	rs.probeSlotMu.Lock()
	if rs.probeSlots > 0 {
		rs.probeSlots--
	}
	rs.probeSlotMu.Unlock()
}

func (rs *runtimeState) setConn(c *websocket.Conn) {
	rs.writeMu.Lock()
	rs.conn = c
	rs.writeMu.Unlock()
}

func (rs *runtimeState) send(ctx context.Context, msgType string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	data, err := json.Marshal(Envelope{
		V:       ProtocolVersion,
		Type:    msgType,
		TS:      time.Now().UTC().Format(time.RFC3339),
		Payload: raw,
	})
	if err != nil {
		return err
	}
	rs.writeMu.Lock()
	defer rs.writeMu.Unlock()
	if rs.conn == nil {
		return fmt.Errorf("not connected")
	}
	wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return rs.conn.Write(wctx, websocket.MessageText, data)
}

func (rs *runtimeState) currentWorkState() string {
	if rs.updating.Load() {
		return "updating"
	}
	if rs.activeProbes.Load() > 0 {
		return "probing"
	}
	rs.mu.RLock()
	paused := rs.cfg.Paused
	rs.mu.RUnlock()
	if paused {
		return "paused"
	}
	return "idle"
}

func (rs *runtimeState) applyConfig(ctx context.Context, next ConfigSyncPayload) {
	rs.mu.Lock()
	if next.ConfigVersion > 0 {
		rs.cfg.ConfigVersion = next.ConfigVersion
	}
	rs.cfg.ProbePort = next.ProbePort
	if len(next.Protocols) > 0 {
		rs.cfg.Protocols = next.Protocols
	}
	if next.HeartbeatSec >= 5 {
		rs.cfg.HeartbeatSec = next.HeartbeatSec
	}
	if next.MaxBandwidthMB > 0 {
		rs.cfg.MaxBandwidthMB = next.MaxBandwidthMB
	}
	if next.MaxConcurrency > 0 {
		rs.cfg.MaxConcurrency = next.MaxConcurrency
	}
	rs.cfg.AutoUpdate = next.AutoUpdate
	if next.UpdateCheckIntervalMin >= 15 {
		rs.cfg.UpdateCheckIntervalMin = next.UpdateCheckIntervalMin
	}
	if next.UpdateChannel != "" {
		rs.cfg.UpdateChannel = next.UpdateChannel
	}
	rs.cfg.UpdatePinnedVersion = strings.TrimSpace(next.UpdatePinnedVersion)
	rs.cfg.UpdateDownloadBase = strings.TrimRight(strings.TrimSpace(next.UpdateDownloadBase), "/")
	rs.cfg.Paused = next.Paused
	rs.updatePaused = next.UpdatePaused
	cfgSnap := rs.cfg
	cfgPath := rs.configPath
	cliBase := rs.cliUpdateAPIBase
	rs.mu.Unlock()

	// CLI -update-api overrides remote setting; otherwise follow remote UpdateDownloadBase.
	if cliBase == "" && rs.updater != nil {
		rs.updater.SetAPIBase(cfgSnap.UpdateDownloadBase)
	}
	select {
	case rs.updateWakeCh <- struct{}{}:
	default:
	}

	var syncErr string
	if err := rs.probeSrv.Reconfigure(cfgSnap.ProbePort, cfgSnap.Protocols); err != nil {
		log.Printf("probe server reconfigure error: %v", err)
		syncErr = err.Error()
	}
	if cfgPath != "" {
		if err := enroll.Save(cfgPath, cfgSnap); err != nil {
			log.Printf("save config error: %v", err)
			if syncErr == "" {
				syncErr = err.Error()
			}
		}
	}
	st := rs.probeSrv.Status()
	rs.api.UpdateConfig(localapi.ConfigView{
		BackendURL:             cfgSnap.BackendURL,
		ConfigVersion:          cfgSnap.ConfigVersion,
		ProbePort:              cfgSnap.ProbePort,
		Protocols:              cfgSnap.Protocols,
		HeartbeatSec:           cfgSnap.HeartbeatSec,
		MaxBandwidthMB:         cfgSnap.MaxBandwidthMB,
		MaxConcurrency:         cfgSnap.MaxConcurrency,
		AutoUpdate:             cfgSnap.AutoUpdate,
		UpdateCheckIntervalMin: cfgSnap.UpdateCheckIntervalMin,
		UpdateChannel:          cfgSnap.UpdateChannel,
		UpdatePinnedVersion:    cfgSnap.UpdatePinnedVersion,
		UpdateDownloadBase:     cfgSnap.UpdateDownloadBase,
		Paused:                 cfgSnap.Paused,
	})
	rs.api.UpdateStatus(func(s *localapi.Snapshot) {
		s.ConfigVersion = cfgSnap.ConfigVersion
		s.ProbePort = st.BoundPort
		s.ProbeReady = st.Ready
		s.TCPReady = st.TCPReady
		s.QUICReady = st.QUICReady
		s.QUICALPN = st.QUICALPN
		s.QUICError = st.QUICError
		s.Protocols = cfgSnap.Protocols
		s.WorkState = rs.currentWorkState()
		if st.LastError != "" {
			s.LastError = st.LastError
		}
	})
	_ = rs.send(ctx, "config.ack", ConfigAckPayload{
		ConfigVersion: cfgSnap.ConfigVersion,
		ProbePort:     st.BoundPort,
		ProbeReady:    st.Ready,
		TCPReady:      st.TCPReady,
		QUICReady:     st.QUICReady,
		QUICALPN:      st.QUICALPN,
		QUICError:     st.QUICError,
		Error:         syncErr,
	})
}

func (rs *runtimeState) runUpdate(ctx context.Context, force bool, targetVersion string) {
	if !rs.updating.CompareAndSwap(false, true) {
		return
	}
	defer rs.updating.Store(false)
	_ = rs.updater.CheckAndApply(ctx, force, targetVersion)
}

func (rs *runtimeState) handleProbeStart(ctx context.Context, p ProbeStartPayload) {
	if !rs.acquireProbeSlot(ctx) {
		return
	}
	defer rs.releaseProbeSlot()

	rs.activeProbes.Add(1)
	rs.api.UpdateStatus(func(s *localapi.Snapshot) { s.WorkState = rs.currentWorkState() })
	defer func() {
		rs.activeProbes.Add(-1)
		rs.api.UpdateStatus(func(s *localapi.Snapshot) { s.WorkState = rs.currentWorkState() })
	}()

	dur := time.Duration(p.DurationSec) * time.Second
	if dur <= 0 {
		dur = 8 * time.Second
	}
	maxBytes := int64(p.MaxBytesMB) * 1024 * 1024
	if maxBytes <= 0 {
		maxBytes = 4 * 1024 * 1024
	}
	rs.mu.RLock()
	maxBW := rs.cfg.MaxBandwidthMB
	rs.mu.RUnlock()
	if p.MaxBandwidthMB > 0 && (maxBW == 0 || p.MaxBandwidthMB < maxBW) {
		maxBW = p.MaxBandwidthMB
	}
	protocols := p.Protocols
	if len(protocols) == 0 {
		protocols = []string{probe.ProtocolH1, probe.ProtocolH2, probe.ProtocolH3}
	}

	// Build family -> concrete host map so dual-stack nodes with separate IPv4/IPv6 addresses probe cleanly.
	type familyTarget struct {
		family string
		host   string
	}
	var targets []familyTarget
	reqFam := strings.ToLower(strings.TrimSpace(p.IPFamily))
	switch reqFam {
	case "dual":
		if p.TargetHostV4 != "" || p.TargetHostV6 != "" {
			if p.TargetHostV4 != "" {
				targets = append(targets, familyTarget{family: "ipv4", host: p.TargetHostV4})
			}
			if p.TargetHostV6 != "" {
				targets = append(targets, familyTarget{family: "ipv6", host: p.TargetHostV6})
			}
		} else {
			for _, fam := range probe.ResolveFamilies(ctx, p.TargetHost, reqFam) {
				targets = append(targets, familyTarget{family: fam, host: p.TargetHost})
			}
		}
	case "ipv6":
		h := p.TargetHostV6
		if h == "" {
			h = p.TargetHost
		}
		targets = append(targets, familyTarget{family: "ipv6", host: h})
	case "ipv4":
		h := p.TargetHostV4
		if h == "" {
			h = p.TargetHost
		}
		targets = append(targets, familyTarget{family: "ipv4", host: h})
	default:
		for _, fam := range probe.ResolveFamilies(ctx, p.TargetHost, reqFam) {
			h := p.TargetHost
			if fam == "ipv4" && p.TargetHostV4 != "" {
				h = p.TargetHostV4
			} else if fam == "ipv6" && p.TargetHostV6 != "" {
				h = p.TargetHostV6
			}
			targets = append(targets, familyTarget{family: fam, host: h})
		}
	}

	for _, ft := range targets {
		for _, proto := range protocols {
			if ctx.Err() != nil {
				return
			}
			pctx, cancel := context.WithTimeout(ctx, dur+12*time.Second)
			rep := probe.Run(pctx, probe.Target{
				AttemptID:      p.AttemptID,
				TaskID:         p.TaskID,
				SourceAgentID:  p.SourceAgentID,
				TargetAgentID:  p.TargetAgentID,
				Direction:      p.Direction,
				Host:           ft.host,
				Port:           p.TargetPort,
				Protocol:       proto,
				IPFamily:       ft.family,
				TaskToken:      p.TaskToken,
				Duration:       dur,
				MaxBytes:       maxBytes,
				MaxBandwidthMB: maxBW,
			})
			cancel()
			if err := rs.send(ctx, "probe.report", rep); err != nil {
				log.Printf("send probe.report (%s/%s) failed: %v", proto, ft.family, err)
			}
		}
	}
}

func (rs *runtimeState) handleDiagRun(ctx context.Context, req diag.Request) {
	rs.activeProbes.Add(1)
	rs.api.UpdateStatus(func(s *localapi.Snapshot) { s.WorkState = rs.currentWorkState() })
	defer func() {
		rs.activeProbes.Add(-1)
		rs.api.UpdateStatus(func(s *localapi.Snapshot) { s.WorkState = rs.currentWorkState() })
	}()

	res := diag.Run(ctx, req)
	if err := rs.send(ctx, "diag.result", res); err != nil {
		log.Printf("send diag.result (%s) failed: %v", req.Kind, err)
	}
}

// Run maintains the persistent WSS control connection, dual-stack probe server,
// host telemetry heartbeats, and agent-side silent self-update loop.
func Run(ctx context.Context, cfg enroll.Config, api *localapi.Server, opts Options) {
	endpoint, err := wsEndpoint(cfg.BackendURL)
	if err != nil {
		api.UpdateStatus(func(s *localapi.Snapshot) {
			s.Connected = false
			s.LastError = err.Error()
		})
		return
	}

	probeSrv := probe.NewServer()
	defer probeSrv.Close()
	if err := probeSrv.Reconfigure(cfg.ProbePort, cfg.Protocols); err != nil {
		log.Printf("initial probe server listen error: %v", err)
	}
	st := probeSrv.Status()
	api.UpdateStatus(func(s *localapi.Snapshot) {
		s.ConfigVersion = cfg.ConfigVersion
		s.ProbePort = st.BoundPort
		s.ProbeReady = st.Ready
		s.TCPReady = st.TCPReady
		s.QUICReady = st.QUICReady
		s.QUICALPN = st.QUICALPN
		s.QUICError = st.QUICError
		if st.LastError != "" {
			s.LastError = st.LastError
		}
	})

	effectiveUpdateBase := strings.TrimSpace(opts.UpdateAPIBase)
	if effectiveUpdateBase == "" {
		effectiveUpdateBase = strings.TrimSpace(cfg.UpdateDownloadBase)
	}
	rs := &runtimeState{
		cfg:              cfg,
		configPath:       opts.ConfigPath,
		cliUpdateAPIBase: strings.TrimSpace(opts.UpdateAPIBase),
		updateWakeCh:     make(chan struct{}, 1),
		probeSrv:         probeSrv,
		collector:        telemetry.NewCollector(),
		api:              api,
	}
	rs.updater = selfupdate.New(selfupdate.Config{
		CurrentVersion: buildinfo.Version,
		APIBase:        effectiveUpdateBase,
		OnStatus: func(st selfupdate.Status) {
			api.UpdateStatus(func(s *localapi.Snapshot) {
				s.UpdateState = st.State
				s.WorkState = rs.currentWorkState()
			})
			_ = rs.send(ctx, "update.status", st)
		},
	})

	// Background silent self-update check loop (respects dynamic check interval, channel, and pinned version).
	go func() {
		nextInterval := func() time.Duration {
			rs.mu.RLock()
			mins := rs.cfg.UpdateCheckIntervalMin
			rs.mu.RUnlock()
			if mins < 15 {
				mins = 360
			}
			return time.Duration(mins) * time.Minute
		}
		trySilent := func() {
			rs.mu.RLock()
			auto := rs.cfg.AutoUpdate
			paused := rs.updatePaused
			channel := rs.cfg.UpdateChannel
			pinned := rs.cfg.UpdatePinnedVersion
			rs.mu.RUnlock()
			if !auto || paused || rs.activeProbes.Load() > 0 {
				return
			}
			target := ""
			if channel == "pinned" && pinned != "" {
				if pinned == buildinfo.Version {
					return
				}
				target = pinned
			}
			rs.runUpdate(ctx, channel == "pinned" && target != "", target)
		}

		timer := time.NewTimer(2 * time.Minute)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				trySilent()
				timer.Reset(nextInterval())
			case <-rs.updateWakeCh:
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(nextInterval())
			}
		}
	}()

	backoff := time.Second
	for ctx.Err() == nil {
		err := rs.connectOnce(ctx, endpoint)
		if ctx.Err() != nil {
			return
		}
		rs.setConn(nil)
		api.UpdateStatus(func(s *localapi.Snapshot) {
			s.Connected = false
			if err != nil {
				s.LastError = err.Error()
			}
		})
		jitter := time.Duration(rand.Intn(500)) * time.Millisecond
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff + jitter):
		}
		backoff *= 2
		if backoff > 30*time.Second {
			backoff = 30 * time.Second
		}
	}
}

func (rs *runtimeState) connectOnce(ctx context.Context, endpoint string) error {
	rs.mu.RLock()
	cred := rs.cfg.Credential
	rs.mu.RUnlock()

	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(dialCtx, endpoint, &websocket.DialOptions{
		HTTPHeader: http.Header{
			"Authorization": {"Bearer " + cred},
		},
		CompressionMode: websocket.CompressionContextTakeover,
	})
	if err != nil {
		return err
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	conn.SetReadLimit(512 * 1024)
	rs.setConn(conn)

	snap := rs.collector.Collect()
	lst := rs.probeSrv.Status()
	rs.mu.RLock()
	protos := rs.cfg.Protocols
	cfgVer := rs.cfg.ConfigVersion
	rs.mu.RUnlock()

	rs.api.UpdateStatus(func(s *localapi.Snapshot) {
		s.Connected = true
		s.ConfigVersion = cfgVer
		s.ProbeReady = lst.Ready
		s.TCPReady = lst.TCPReady
		s.QUICReady = lst.QUICReady
		s.QUICALPN = lst.QUICALPN
		s.QUICError = lst.QUICError
		s.PublicIPv4 = snap.PublicIPv4
		s.PublicIPv6 = snap.PublicIPv6
		s.ProbePort = lst.BoundPort
		s.Telemetry = &snap
		s.LastError = lst.LastError
	})

	if err := rs.send(ctx, "agent.hello", HelloPayload{
		Version:              buildinfo.Version,
		Commit:               buildinfo.Commit,
		BuildTime:            buildinfo.BuildTime,
		GoVersion:            runtime.Version(),
		RuntimeMode:          detectRuntimeMode(),
		OS:                   runtime.GOOS,
		Arch:                 runtime.GOARCH,
		Protocols:            protos,
		ProbePort:            lst.BoundPort,
		ProbeReady:           lst.Ready,
		TCPReady:             lst.TCPReady,
		QUICReady:            lst.QUICReady,
		QUICALPN:             lst.QUICALPN,
		QUICError:            lst.QUICError,
		PublicIPv4:           snap.PublicIPv4,
		PublicIPv6:           snap.PublicIPv6,
		ConfigAppliedVersion: cfgVer,
		Telemetry:            &snap,
	}); err != nil {
		return err
	}

	hbCtx, stopHB := context.WithCancel(ctx)
	defer stopHB()
	go func() {
		for {
			rs.mu.RLock()
			sec := rs.cfg.HeartbeatSec
			rs.mu.RUnlock()
			if sec < 5 {
				sec = 15
			}
			select {
			case <-hbCtx.Done():
				return
			case <-time.After(time.Duration(sec) * time.Second):
			}
			rs.mu.RLock()
			curCfgVer := rs.cfg.ConfigVersion
			rs.mu.RUnlock()
			tel := rs.collector.Collect()
			pst := rs.probeSrv.Status()
			ws := rs.currentWorkState()
			if err := rs.send(hbCtx, "agent.heartbeat", HeartbeatPayload{
				WorkState:            ws,
				ProbeReady:           pst.Ready,
				TCPReady:             pst.TCPReady,
				QUICReady:            pst.QUICReady,
				QUICALPN:             pst.QUICALPN,
				QUICError:            pst.QUICError,
				PublicIPv4:           tel.PublicIPv4,
				PublicIPv6:           tel.PublicIPv6,
				ConfigAppliedVersion: curCfgVer,
				LastError:            pst.LastError,
				Telemetry:            &tel,
			}); err == nil {
				rs.api.UpdateStatus(func(s *localapi.Snapshot) {
					s.WorkState = ws
					s.ConfigVersion = curCfgVer
					s.ProbeReady = pst.Ready
					s.TCPReady = pst.TCPReady
					s.QUICReady = pst.QUICReady
					s.QUICALPN = pst.QUICALPN
					s.QUICError = pst.QUICError
					s.PublicIPv4 = tel.PublicIPv4
					s.PublicIPv6 = tel.PublicIPv6
					s.ProbePort = pst.BoundPort
					s.Telemetry = &tel
					s.LastError = pst.LastError
					s.LastHeartbeatAt = time.Now().UTC().Format(time.RFC3339)
				})
			}
		}
	}()

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		var env Envelope
		if err := json.Unmarshal(data, &env); err != nil || env.V != ProtocolVersion {
			continue
		}
		switch env.Type {
		case "config.sync":
			var next ConfigSyncPayload
			if json.Unmarshal(env.Payload, &next) == nil {
				rs.applyConfig(ctx, next)
			}
		case "update.trigger":
			var trig UpdateTriggerPayload
			_ = json.Unmarshal(env.Payload, &trig)
			go rs.runUpdate(ctx, trig.Force, trig.TargetVersion)
		case "probe.prepare":
			var prep ProbePreparePayload
			if json.Unmarshal(env.Payload, &prep) == nil && prep.AttemptID != "" {
				ttl := time.Duration(prep.TTLSec) * time.Second
				if ttl <= 0 {
					ttl = 90 * time.Second
				}
				maxBytes := int64(prep.MaxBytesMB) * 1024 * 1024
				rs.probeSrv.Authorize(prep.AttemptID, prep.TaskToken, ttl, maxBytes)
				pReady, pPort, pErr := rs.probeSrv.Ready()
				_ = rs.send(ctx, "probe.ready", ProbeReadyPayload{
					AttemptID: prep.AttemptID,
					ProbePort: pPort,
					Ready:     pReady,
					Error:     pErr,
				})
			}
		case "probe.start":
			var st ProbeStartPayload
			if json.Unmarshal(env.Payload, &st) == nil && st.AttemptID != "" {
				go rs.handleProbeStart(ctx, st)
			}
		case "diag.run":
			var req diag.Request
			if json.Unmarshal(env.Payload, &req) == nil && req.Kind != "" {
				go rs.handleDiagRun(ctx, req)
			}
		}
	}
}
