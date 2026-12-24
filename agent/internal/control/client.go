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
	Version     string              `json:"version"`
	Commit      string              `json:"commit"`
	BuildTime   string              `json:"build_time"`
	GoVersion   string              `json:"go_version"`
	RuntimeMode string              `json:"runtime_mode"`
	OS          string              `json:"os"`
	Arch        string              `json:"arch"`
	Protocols   []string            `json:"protocols"`
	ProbePort   int                 `json:"probe_port"`
	ProbeReady  bool                `json:"probe_ready"`
	Telemetry   *telemetry.Snapshot `json:"telemetry,omitempty"`
}

type HeartbeatPayload struct {
	WorkState  string              `json:"work_state"`
	ProbeReady bool                `json:"probe_ready"`
	LastError  string              `json:"last_error,omitempty"`
	Telemetry  *telemetry.Snapshot `json:"telemetry,omitempty"`
}

type ConfigSyncPayload struct {
	ProbePort      int      `json:"probe_port"`
	Protocols      []string `json:"protocols"`
	HeartbeatSec   int      `json:"heartbeat_sec"`
	MaxBandwidthMB int      `json:"max_bandwidth_mb"`
	MaxConcurrency int      `json:"max_concurrency"`
	AutoUpdate     bool     `json:"auto_update"`
	UpdatePaused   bool     `json:"update_paused"`
	Paused         bool     `json:"paused"`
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
	AttemptID     string   `json:"attempt_id"`
	TaskID        int64    `json:"task_id"`
	SourceAgentID int64    `json:"source_agent_id"`
	TargetAgentID int64    `json:"target_agent_id"`
	Direction     string   `json:"direction"`
	TargetHost    string   `json:"target_host"`
	TargetPort    int      `json:"target_port"`
	Protocols     []string `json:"protocols"`
	IPFamily      string   `json:"ip_family,omitempty"`
	TaskToken     string   `json:"task_token"`
	DurationSec   int      `json:"duration_sec"`
	MaxBytesMB    int      `json:"max_bytes_mb"`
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
	mu           sync.RWMutex
	cfg          enroll.Config
	configPath   string
	updatePaused bool
	activeProbes atomic.Int32
	updating     atomic.Bool

	writeMu sync.Mutex
	conn    *websocket.Conn

	probeSrv  *probe.Server
	collector *telemetry.Collector
	updater   *selfupdate.Updater
	api       *localapi.Server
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

func (rs *runtimeState) applyConfig(next ConfigSyncPayload) {
	rs.mu.Lock()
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
	rs.cfg.Paused = next.Paused
	rs.updatePaused = next.UpdatePaused
	cfgSnap := rs.cfg
	cfgPath := rs.configPath
	rs.mu.Unlock()

	if err := rs.probeSrv.Reconfigure(cfgSnap.ProbePort, cfgSnap.Protocols); err != nil {
		log.Printf("probe server reconfigure error: %v", err)
	}
	if cfgPath != "" {
		_ = enroll.Save(cfgPath, cfgSnap)
	}
	ready, boundPort, lastErr := rs.probeSrv.Ready()
	rs.api.UpdateConfig(localapi.ConfigView{
		BackendURL:     cfgSnap.BackendURL,
		ProbePort:      cfgSnap.ProbePort,
		Protocols:      cfgSnap.Protocols,
		HeartbeatSec:   cfgSnap.HeartbeatSec,
		MaxBandwidthMB: cfgSnap.MaxBandwidthMB,
		MaxConcurrency: cfgSnap.MaxConcurrency,
		AutoUpdate:     cfgSnap.AutoUpdate,
		Paused:         cfgSnap.Paused,
	})
	rs.api.UpdateStatus(func(s *localapi.Snapshot) {
		s.ProbePort = boundPort
		s.ProbeReady = ready
		s.Protocols = cfgSnap.Protocols
		s.WorkState = rs.currentWorkState()
		if lastErr != "" {
			s.LastError = lastErr
		}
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
	protocols := p.Protocols
	if len(protocols) == 0 {
		protocols = []string{probe.ProtocolH1, probe.ProtocolH2, probe.ProtocolH3}
	}

	families := probe.ResolveFamilies(ctx, p.TargetHost, p.IPFamily)
	for _, fam := range families {
		for _, proto := range protocols {
			if ctx.Err() != nil {
				return
			}
			pctx, cancel := context.WithTimeout(ctx, dur+15*time.Second)
			rep := probe.Run(pctx, probe.Target{
				AttemptID:     p.AttemptID,
				TaskID:        p.TaskID,
				SourceAgentID: p.SourceAgentID,
				TargetAgentID: p.TargetAgentID,
				Direction:     p.Direction,
				Host:          p.TargetHost,
				Port:          p.TargetPort,
				Protocol:      proto,
				IPFamily:      fam,
				TaskToken:     p.TaskToken,
				Duration:      dur,
				MaxBytes:      maxBytes,
			})
			cancel()
			if err := rs.send(ctx, "probe.report", rep); err != nil {
				log.Printf("send probe.report (%s/%s) failed: %v", proto, fam, err)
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
	ready, boundPort, lastErr := probeSrv.Ready()
	api.UpdateStatus(func(s *localapi.Snapshot) {
		s.ProbePort = boundPort
		s.ProbeReady = ready
		if lastErr != "" {
			s.LastError = lastErr
		}
	})

	rs := &runtimeState{
		cfg:        cfg,
		configPath: opts.ConfigPath,
		probeSrv:   probeSrv,
		collector:  telemetry.NewCollector(),
		api:        api,
	}
	rs.updater = selfupdate.New(selfupdate.Config{
		CurrentVersion: buildinfo.Version,
		APIBase:        opts.UpdateAPIBase,
		OnStatus: func(st selfupdate.Status) {
			api.UpdateStatus(func(s *localapi.Snapshot) {
				s.UpdateState = st.State
				s.WorkState = rs.currentWorkState()
			})
			_ = rs.send(ctx, "update.status", st)
		},
	})

	// Background silent self-update check loop (runs directly on Agent against GitHub Releases).
	go func() {
		// Initial delayed check after startup + periodic every 6 hours.
		initial := time.NewTimer(2 * time.Minute)
		defer initial.Stop()
		ticker := time.NewTicker(6 * time.Hour)
		defer ticker.Stop()
		trySilent := func() {
			rs.mu.RLock()
			auto := rs.cfg.AutoUpdate
			paused := rs.updatePaused
			rs.mu.RUnlock()
			if !auto || paused || rs.activeProbes.Load() > 0 {
				return
			}
			rs.runUpdate(ctx, false, "")
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-initial.C:
				trySilent()
			case <-ticker.C:
				trySilent()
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
	})
	if err != nil {
		return err
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	conn.SetReadLimit(256 * 1024)
	rs.setConn(conn)

	snap := rs.collector.Collect()
	ready, boundPort, probeErr := rs.probeSrv.Ready()
	rs.api.UpdateStatus(func(s *localapi.Snapshot) {
		s.Connected = true
		s.ProbeReady = ready
		s.ProbePort = boundPort
		s.Telemetry = &snap
		s.LastError = probeErr
	})

	rs.mu.RLock()
	protos := rs.cfg.Protocols
	rs.mu.RUnlock()

	if err := rs.send(ctx, "agent.hello", HelloPayload{
		Version:     buildinfo.Version,
		Commit:      buildinfo.Commit,
		BuildTime:   buildinfo.BuildTime,
		GoVersion:   runtime.Version(),
		RuntimeMode: detectRuntimeMode(),
		OS:          runtime.GOOS,
		Arch:        runtime.GOARCH,
		Protocols:   protos,
		ProbePort:   boundPort,
		ProbeReady:  ready,
		Telemetry:   &snap,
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
			tel := rs.collector.Collect()
			pReady, pPort, pErr := rs.probeSrv.Ready()
			ws := rs.currentWorkState()
			if err := rs.send(hbCtx, "agent.heartbeat", HeartbeatPayload{
				WorkState:  ws,
				ProbeReady: pReady,
				LastError:  pErr,
				Telemetry:  &tel,
			}); err == nil {
				rs.api.UpdateStatus(func(s *localapi.Snapshot) {
					s.WorkState = ws
					s.ProbeReady = pReady
					s.ProbePort = pPort
					s.Telemetry = &tel
					s.LastError = pErr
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
				rs.applyConfig(next)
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
