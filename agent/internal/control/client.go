package control

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"net/url"
	"os"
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
	"moshiro-agent/internal/ops"
	"moshiro-agent/internal/probe"
	"moshiro-agent/internal/selfupdate"
	"moshiro-agent/internal/telemetry"
	"moshiro-agent/internal/uninstall"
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
	SameHost    bool `json:"same_host,omitempty"`
	SharedBench bool `json:"shared_bench,omitempty"`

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
	TelemetryBatch       []telemetry.Tick    `json:"telemetry_batch,omitempty"`
}

type ConfigSyncPayload struct {
	NodeID                 int64             `json:"node_id"`
	Name                   string            `json:"name"`
	ConfigVersion          int               `json:"config_version"`
	ProbePort              int               `json:"probe_port"`
	Protocols              []string          `json:"protocols"`
	HeartbeatSec           int               `json:"heartbeat_sec"`
	TelemetrySampleSec     int               `json:"telemetry_sample_sec,omitempty"`
	TelemetryReportSec     int               `json:"telemetry_report_sec,omitempty"`
	LightReportSec         int               `json:"light_report_sec,omitempty"`
	CPUFreqEnabled         *bool             `json:"cpu_freq_enabled,omitempty"`
	ProcLive               bool              `json:"proc_live"`
	ProcCmd                bool              `json:"proc_cmd"`
	ProcHistory            bool              `json:"proc_history"`
	ProcSampleSec          int               `json:"proc_sample_sec,omitempty"`
	ProcTopK               int               `json:"proc_top_k,omitempty"`
	HealthProbeSec         *int              `json:"health_probe_sec,omitempty"`
	MaxBandwidthMB         int               `json:"max_bandwidth_mb"`
	MaxConcurrency         int               `json:"max_concurrency"`
	AutoUpdate             bool              `json:"auto_update"`
	UpdateCheckIntervalMin int               `json:"update_check_interval_min"`
	UpdateChannel          string            `json:"update_channel"`
	UpdatePinnedVersion    string            `json:"update_pinned_version,omitempty"`
	GitHubMirror           string            `json:"github_mirror,omitempty"`
	UpdateDownloadBase     string            `json:"update_download_base,omitempty"`
	UpdatePaused           bool              `json:"update_paused"`
	Paused                 bool              `json:"paused"`
	PeerGrants             []probe.PeerGrant `json:"peer_grants,omitempty"`
	ProbeSchedules         []probe.Schedule  `json:"probe_schedules,omitempty"`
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
	Automatic     bool   `json:"automatic,omitempty"`
	Force         bool   `json:"force,omitempty"`
	TargetVersion string `json:"target_version,omitempty"`
}

type ProbeTriggerPayload struct {
	AttemptID string         `json:"attempt_id"`
	Schedule  probe.Schedule `json:"schedule"`
}

type LightBatchPayload struct {
	Samples []probe.LightSample `json:"samples"`
}

type Options struct {
	MirrorOverride string
	UpdateAPIBase  string
}

func detectRuntimeMode() string {
	if _, err := osStat("/run/.containerenv"); err == nil {
		return "container"
	}
	if _, err := osStat("/.dockerenv"); err == nil {
		return "container"
	}
	if strings.TrimSpace(os.Getenv("container")) != "" {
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
	cliUpdateAPIBase string
	mirrorOverride   string
	updatePaused     bool
	updateWakeCh     chan struct{}
	hbWakeCh         chan struct{}
	activeProbes     atomic.Int32
	updating         atomic.Bool

	probeSlotMu sync.Mutex
	probeSlots  int

	writeMu sync.Mutex
	conn    *websocket.Conn

	probeSrv  *probe.Server
	runner    *probe.Runner
	collector *telemetry.Collector
	opsRunner *ops.Runner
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

func (rs *runtimeState) telemetryIntervals() (sampleSec, reportSec int) {
	rs.mu.RLock()
	sampleSec = rs.cfg.TelemetrySampleSec
	reportSec = rs.cfg.TelemetryReportSec
	rs.mu.RUnlock()
	if sampleSec < 1 {
		sampleSec = 1
	} else if sampleSec > 30 {
		sampleSec = 30
	}
	if reportSec < sampleSec {
		reportSec = sampleSec * 3
	}
	if reportSec < 1 {
		reportSec = 3
	} else if reportSec > 60 {
		reportSec = 60
	}
	return sampleSec, reportSec
}

func configViewFrom(cfg enroll.Config) localapi.ConfigView {
	auditOn := true
	if cfg.AuditCollectEnabled != nil {
		auditOn = *cfg.AuditCollectEnabled
	}
	return localapi.ConfigView{
		BackendURL:             cfg.BackendURL,
		ConfigVersion:          cfg.ConfigVersion,
		ProbePort:              cfg.ProbePort,
		Protocols:              cfg.Protocols,
		HeartbeatSec:           cfg.HeartbeatSec,
		TelemetrySampleSec:     cfg.TelemetrySampleSec,
		TelemetryReportSec:     cfg.TelemetryReportSec,
		LightReportSec:         cfg.LightReportSec,
		MaxBandwidthMB:         cfg.MaxBandwidthMB,
		MaxConcurrency:         cfg.MaxConcurrency,
		AutoUpdate:             cfg.AutoUpdate,
		UpdateCheckIntervalMin: cfg.UpdateCheckIntervalMin,
		UpdateChannel:          cfg.UpdateChannel,
		UpdatePinnedVersion:    cfg.UpdatePinnedVersion,
		UpdateDownloadBase:     cfg.UpdateDownloadBase,
		Paused:                 cfg.Paused,
		AllowOpsPatch:          cfg.AllowOpsPatch,
		AllowShellExec:         cfg.AllowShellExec,
		AllowShellReboot:       cfg.AllowShellReboot,
		OpsHelperPath:          cfg.OpsHelperPath,
		OpsHelperSocket:        cfg.OpsHelperSocket,
		OpsAllowedPackages:     cfg.OpsAllowedPackages,
		AuditCollectEnabled:    auditOn,
	}
}

func (rs *runtimeState) auditEnabled() bool {
	rs.mu.RLock()
	defer rs.mu.RUnlock()
	if rs.cfg.AuditCollectEnabled != nil {
		return *rs.cfg.AuditCollectEnabled
	}
	return true
}

func (rs *runtimeState) applyConfig(ctx context.Context, next ConfigSyncPayload) {
	rs.mu.Lock()
	rs.cfg.NodeID, rs.cfg.Name = next.NodeID, next.Name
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
	if next.TelemetrySampleSec >= 1 {
		rs.cfg.TelemetrySampleSec = next.TelemetrySampleSec
	}
	if next.TelemetryReportSec >= 1 {
		rs.cfg.TelemetryReportSec = next.TelemetryReportSec
	}
	if next.LightReportSec >= 1 {
		rs.cfg.LightReportSec = next.LightReportSec
	}
	if next.CPUFreqEnabled != nil {
		v := *next.CPUFreqEnabled
		rs.cfg.CPUFreqEnabled = &v
		if rs.collector != nil {
			rs.collector.SetCPUFreqEnabled(v)
		}
	}
	rs.cfg.ProcLive = next.ProcLive
	rs.cfg.ProcCmd = next.ProcLive && next.ProcCmd
	rs.cfg.ProcHistory = next.ProcHistory && next.ProcSampleSec > 0
	if next.ProcSampleSec >= 0 {
		rs.cfg.ProcSampleSec = next.ProcSampleSec
	}
	if next.ProcTopK >= 0 {
		rs.cfg.ProcTopK = next.ProcTopK
	}
	if next.HealthProbeSec != nil {
		v := *next.HealthProbeSec
		rs.cfg.HealthProbeSec = v
		if rs.collector != nil {
			rs.collector.SetHealthProbeSec(v)
		}
	}
	if next.MaxBandwidthMB > 0 {
		rs.cfg.MaxBandwidthMB = next.MaxBandwidthMB
	}
	if next.MaxConcurrency > 0 {
		rs.cfg.MaxConcurrency = next.MaxConcurrency
	}
	rs.cfg.AutoUpdate = next.AutoUpdate
	intervalChanged := next.UpdateCheckIntervalMin >= 15 && next.UpdateCheckIntervalMin != rs.cfg.UpdateCheckIntervalMin
	if intervalChanged {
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
	cliBase := rs.cliUpdateAPIBase
	rs.mu.Unlock()

	if rs.updater != nil {
		if cliBase == "" {
			cliBase = cfgSnap.UpdateDownloadBase
		}
		mirror := next.GitHubMirror
		if rs.mirrorOverride != "" {
			mirror = rs.mirrorOverride
		}
		rs.updater.SetSources(cliBase, mirror)
	}
	if intervalChanged {
		select {
		case rs.updateWakeCh <- struct{}{}:
		default:
		}
	}
	select {
	case rs.hbWakeCh <- struct{}{}:
	default:
	}

	var syncErr string
	if err := rs.probeSrv.Reconfigure(cfgSnap.ProbePort, cfgSnap.Protocols); err != nil {
		log.Printf("probe server reconfigure error: %v", err)
		syncErr = err.Error()
	}
	rs.probeSrv.SetPeerGrants(next.PeerGrants)
	if rs.runner != nil {
		rs.runner.ApplyConfig(cfgSnap.Paused, cfgSnap.LightReportSec, cfgSnap.MaxBandwidthMB, next.ProbeSchedules)
	}

	st := rs.probeSrv.Status()
	rs.api.UpdateConfig(configViewFrom(cfgSnap))
	rs.api.UpdateStatus(func(s *localapi.Snapshot) {
		s.NodeID, s.Name = cfgSnap.NodeID, cfgSnap.Name
		s.ConfigVersion = cfgSnap.ConfigVersion
		s.ProbePort = st.BoundPort
		s.ProbeReady = st.Ready
		s.TCPReady = st.TCPReady
		s.QUICReady = st.QUICReady
		s.QUICALPN = st.QUICALPN
		s.QUICError = st.QUICError
		s.Protocols = cfgSnap.Protocols
		s.WorkState = rs.currentWorkState()
		s.LastError = st.LastError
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
	if detectRuntimeMode() == "container" {
		_ = rs.send(ctx, "update.status", selfupdate.Status{
			State:         "up_to_date",
			Progress:      100,
			TargetVersion: targetVersion,
			Message:       "容器模式由宿主机自动更新管理",
		})
		return
	}
	if !rs.updating.CompareAndSwap(false, true) {
		return
	}
	defer rs.updating.Store(false)
	_ = rs.updater.CheckAndApply(ctx, force, targetVersion)
}

func (rs *runtimeState) handleProbeTrigger(ctx context.Context, p ProbeTriggerPayload) {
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
	if rs.runner != nil {
		rs.runner.TriggerBulk(ctx, p.Schedule, p.AttemptID)
	}
}

func (rs *runtimeState) handleDiagRun(ctx context.Context, req diag.Request) {
	rs.activeProbes.Add(1)
	rs.api.UpdateStatus(func(s *localapi.Snapshot) { s.WorkState = rs.currentWorkState() })
	defer func() {
		rs.activeProbes.Add(-1)
		rs.api.UpdateStatus(func(s *localapi.Snapshot) { s.WorkState = rs.currentWorkState() })
	}()

	res := diag.RunWithEvents(ctx, req, func(ev diag.Event) {
		_ = rs.send(ctx, "diag.event", ev)
	})
	if err := rs.send(ctx, "diag.result", res); err != nil {
		log.Printf("send diag.result (%s) failed: %v", req.Kind, err)
	}
}

// Run maintains the persistent WSS control connection, dual-stack probe server,
// autonomous small/bulk probe runner, host telemetry heartbeats, and silent self-update loop.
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
	if opts.MirrorOverride != "" {
		cfg.GitHubMirror = opts.MirrorOverride
	}
	effectiveUpdateBase := strings.TrimSpace(opts.UpdateAPIBase)
	if effectiveUpdateBase == "" {
		effectiveUpdateBase = strings.TrimSpace(cfg.UpdateDownloadBase)
	}
	rs := &runtimeState{
		cfg:              cfg,
		cliUpdateAPIBase: strings.TrimSpace(opts.UpdateAPIBase),
		mirrorOverride:   opts.MirrorOverride,
		updateWakeCh:     make(chan struct{}, 1),
		hbWakeCh:         make(chan struct{}, 1),
		probeSrv:         probeSrv,
		collector:        telemetry.NewCollector(),
		opsRunner: ops.NewRunner(ops.Config{
			AllowOpsPatch:    cfg.AllowOpsPatch,
			AllowShellExec:   cfg.AllowShellExec,
			AllowShellReboot: cfg.AllowShellReboot,
			HelperPath:       cfg.OpsHelperPath,
			HelperSocket:     cfg.OpsHelperSocket,
			AllowedPackages:  cfg.OpsAllowedPackages,
		}),
		api: api,
	}
	api.UpdateConfig(configViewFrom(cfg))
	rs.runner = probe.NewRunner(
		ctx,
		func(samples []probe.LightSample) error {
			return rs.send(ctx, "probe.light_batch", LightBatchPayload{Samples: samples})
		},
		func(rep probe.Report) error {
			return rs.send(ctx, "probe.report", rep)
		},
	)
	defer rs.runner.Close()

	rs.updater = selfupdate.New(selfupdate.Config{
		CurrentVersion: buildinfo.Version,
		APIBase:        effectiveUpdateBase,
		GitHubMirror:   cfg.GitHubMirror,
		OnStatus: func(st selfupdate.Status) {
			api.UpdateStatus(func(s *localapi.Snapshot) {
				s.UpdateState = st.State
				s.WorkState = rs.currentWorkState()
			})
			_ = rs.send(ctx, "update.status", st)
		},
	})

	// Background silent self-update check loop.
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
		statusCode, err := rs.connectOnce(ctx, endpoint)
		if ctx.Err() != nil {
			return
		}
		rs.setConn(nil)
		if statusCode == http.StatusGone {
			_ = uninstall.Run(uninstall.Options{
				ProbePort:   rs.probeSrv.Status().BoundPort,
				Reason:      "credential revoked by backend (HTTP 410)",
				IsSelf:      true,
				InContainer: detectRuntimeMode() == "container",
			})
			os.Exit(0)
		}
		if statusCode == http.StatusUnauthorized {
			log.Print("节点凭据无效，请检查启动参数")
		}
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

func (rs *runtimeState) connectOnce(ctx context.Context, endpoint string) (int, error) {
	rs.mu.Lock()
	cred := rs.cfg.Credential
	proxy := rs.cfg.BackendProxy
	// Wait for this connection's policy before sending any process information.
	rs.cfg.ProcLive, rs.cfg.ProcCmd, rs.cfg.ProcHistory = false, false, false
	rs.mu.Unlock()
	tr, err := enroll.BackendTransport(proxy)
	if err != nil {
		return 0, err
	}

	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, resp, err := websocket.Dial(dialCtx, endpoint, &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		HTTPHeader: http.Header{
			"Authorization": {"Bearer " + cred},
		},
		CompressionMode: websocket.CompressionNoContextTakeover,
	})
	if err != nil {
		code := 0
		if resp != nil {
			code = resp.StatusCode
		}
		return code, err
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
		return 0, err
	}

	hbCtx, stopHB := context.WithCancel(ctx)
	defer stopHB()
	// Background lightweight change/security audit collector (auth counts, diff-only drift, kernel anomalies, daily pkg inventory).
	go func() {
		if rs.opsRunner == nil {
			return
		}
		primed := false
		if rs.auditEnabled() {
			primed = true
			if batch := rs.opsRunner.AuditCollector().CollectBatch(hbCtx, true); !batch.Empty() {
				_ = rs.send(hbCtx, "ops.audit_batch", batch)
			}
		}
		t := time.NewTicker(60 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-t.C:
				if !rs.auditEnabled() {
					continue
				}
				full := !primed
				primed = true
				if batch := rs.opsRunner.AuditCollector().CollectBatch(hbCtx, full); !batch.Empty() {
					_ = rs.send(hbCtx, "ops.audit_batch", batch)
				}
			}
		}
	}()
	go func() {
		sampleSec, reportSec := rs.telemetryIntervals()
		batchSize := reportSec / sampleSec
		if batchSize < 1 {
			batchSize = 1
		}
		ticker := time.NewTicker(time.Duration(sampleSec) * time.Second)
		defer ticker.Stop()

		previous := snap
		var lastProcAt time.Time
		detector := telemetry.NewAnomalyDetector()
		checkAnomaly := func(tk telemetry.Tick) {
			if kind, sev, reason, peak, ok := detector.Evaluate(time.Now(), tk, rs.collector.LastDiskAwaitMS()); ok {
				ticks := detector.RecentTicks(120)
				go func() {
					rs.mu.RLock()
					topK := rs.cfg.ProcTopK
					if !rs.cfg.ProcHistory {
						topK = 0
					}
					rs.mu.RUnlock()
					ev := rs.collector.BuildAnomalyEvent(tk, kind, sev, reason, peak, topK, ticks)
					_ = rs.send(hbCtx, "anomaly.event", ev)
				}()
			}
		}
		batch := make([]telemetry.Tick, 0, batchSize)
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-rs.hbWakeCh:
				ns, nr := rs.telemetryIntervals()
				if ns != sampleSec || nr != reportSec {
					sampleSec, reportSec = ns, nr
					batchSize = reportSec / sampleSec
					if batchSize < 1 {
						batchSize = 1
					}
					ticker.Reset(time.Duration(sampleSec) * time.Second)
				}
				continue
			case <-ticker.C:
			}
			if len(batch) < batchSize-1 {
				tk := rs.collector.CollectTick()
				batch = append(batch, tk)
				checkAnomaly(tk)
				continue
			}

			rs.mu.RLock()
			curCfgVer := rs.cfg.ConfigVersion
			rs.mu.RUnlock()
			tel := rs.collector.Collect()
			tsNow := time.Now().UTC().Unix()
			tkNow := telemetry.Tick{
				TS:               tsNow,
				CPUPercent:       tel.CPUPercent,
				CPUFreqMHz:       tel.CPUFreqMHz,
				MemPercent:       tel.MemPercent,
				DiskPercent:      tel.DiskPercent,
				ProcessCount:     tel.ProcessCount,
				NetRxBytesPerSec: tel.NetRxBytesPerSec,
				NetTxBytesPerSec: tel.NetTxBytesPerSec,
			}
			rs.collector.LastTickBreakdown(&tkNow)
			batch = append(batch, tkNow)
			checkAnomaly(tkNow)
			pst := rs.probeSrv.Status()
			ws := rs.currentWorkState()
			payload := HeartbeatPayload{
				WorkState:            ws,
				ProbeReady:           pst.Ready,
				TCPReady:             pst.TCPReady,
				QUICReady:            pst.QUICReady,
				QUICALPN:             pst.QUICALPN,
				QUICError:            pst.QUICError,
				ConfigAppliedVersion: curCfgVer,
				LastError:            pst.LastError,
				Telemetry:            &tel,
				TelemetryBatch:       batch,
			}
			payload.compact(previous)
			if err := rs.send(hbCtx, "agent.heartbeat", payload); err == nil {
				previous = tel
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
			batch = batch[:0]
			rs.mu.RLock()
			history := rs.cfg.ProcHistory
			procSec := rs.cfg.ProcSampleSec
			procTopK := rs.cfg.ProcTopK
			rs.mu.RUnlock()
			if !history || procSec <= 0 {
				continue
			}
			if procTopK <= 0 {
				procTopK = 10
			}
			if lastProcAt.IsZero() || time.Since(lastProcAt) >= time.Duration(procSec)*time.Second {
				lastProcAt = time.Now()
				ps := rs.collector.CollectTopProcesses(procTopK)
				if len(ps.Entries) > 0 {
					_ = rs.send(hbCtx, "proc.report", ps)
				}
			}
		}
	}()

	procSlot := make(chan struct{}, 1)
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return 0, err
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
			if json.Unmarshal(env.Payload, &trig) != nil {
				continue
			}
			if trig.Automatic {
				rs.mu.RLock()
				enabled := rs.cfg.AutoUpdate && !rs.updatePaused && rs.cfg.UpdateChannel == "stable"
				rs.mu.RUnlock()
				if !enabled || trig.Force || rs.activeProbes.Load() > 0 {
					continue
				}
			}
			go rs.runUpdate(ctx, trig.Force, trig.TargetVersion)
		case "agent.uninstall":
			ackCtx, ackCancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = rs.send(ackCtx, "agent.uninstalled", map[string]string{"status": "uninstalling"})
			ackCancel()
			_ = conn.Close(websocket.StatusNormalClosure, "uninstalling")
			_ = uninstall.Run(uninstall.Options{
				ProbePort:   rs.probeSrv.Status().BoundPort,
				Reason:      "remote uninstall requested by backend",
				IsSelf:      true,
				InContainer: detectRuntimeMode() == "container",
			})
			os.Exit(0)
		case "probe.trigger":
			var trig ProbeTriggerPayload
			if json.Unmarshal(env.Payload, &trig) == nil && trig.Schedule.TaskID > 0 {
				go rs.handleProbeTrigger(ctx, trig)
			}
		case "diag.run":
			var req diag.Request
			if json.Unmarshal(env.Payload, &req) == nil && req.Kind != "" {
				go rs.handleDiagRun(ctx, req)
			}
		case "proc.snapshot":
			var req struct {
				RequestID string `json:"request_id"`
				Command   bool   `json:"command"`
				Version   int    `json:"version"`
			}
			if json.Unmarshal(env.Payload, &req) == nil && req.RequestID != "" && len(req.RequestID) < 80 {
				select {
				case procSlot <- struct{}{}:
				default:
					continue
				}
				go func() {
					defer func() { <-procSlot }()
					rs.mu.RLock()
					allowed := rs.cfg.ProcLive && rs.cfg.ConfigVersion == req.Version
					cmd := rs.cfg.ProcCmd && req.Command
					rs.mu.RUnlock()
					var snap telemetry.ProcSnapshot
					if allowed {
						snap = rs.collector.LiveProcesses(cmd)
						rs.mu.RLock()
						allowed = rs.cfg.ProcLive && rs.cfg.ConfigVersion == req.Version && (!cmd || rs.cfg.ProcCmd)
						rs.mu.RUnlock()
						if !allowed {
							snap = telemetry.ProcSnapshot{}
						}
					}
					if hbCtx.Err() == nil {
						_ = rs.send(hbCtx, "proc.snapshot.result", map[string]any{"request_id": req.RequestID, "snapshot": snap, "allowed": allowed})
					}
				}()
			}
		case "host.snapshot":
			var req struct {
				RequestID string `json:"request_id"`
				TopK      int    `json:"top_k"`
				RunBench  bool   `json:"run_bench"`
			}
			if json.Unmarshal(env.Payload, &req) == nil {
				go func() {
					snap := rs.collector.CollectHostSnapshot(0, req.RunBench)
					_ = rs.send(ctx, "host.snapshot.result", map[string]any{
						"request_id": req.RequestID,
						"snapshot":   snap,
					})
				}()
			}
		case "health.probe":
			var req struct {
				RequestID string `json:"request_id"`
			}
			if json.Unmarshal(env.Payload, &req) == nil {
				go func() {
					h := rs.collector.RunMicroProbe()
					_ = rs.send(ctx, "health.probe.result", map[string]any{
						"request_id": req.RequestID,
						"ts":         time.Now().UTC().Unix(),
						"health":     h,
					})
				}()
			}
		case "ops.capabilities":
			var req struct {
				RequestID string `json:"request_id"`
			}
			if json.Unmarshal(env.Payload, &req) == nil && req.RequestID != "" {
				go func() {
					caps := rs.opsRunner.Capabilities(ctx)
					_ = rs.send(ctx, "ops.capabilities.result", map[string]any{
						"request_id":   req.RequestID,
						"capabilities": caps,
					})
				}()
			}
		case "ops.pkg_check":
			var req ops.PkgCheckRequest
			if json.Unmarshal(env.Payload, &req) == nil && req.RequestID != "" {
				go func() {
					res := rs.opsRunner.CheckPackages(ctx, req)
					_ = rs.send(ctx, "ops.pkg_check.result", res)
				}()
			}
		case "ops.pkg_upgrade":
			var req ops.PkgUpgradeRequest
			if json.Unmarshal(env.Payload, &req) == nil && req.RequestID != "" {
				go func() {
					res := rs.opsRunner.UpgradePackages(ctx, req)
					_ = rs.send(ctx, "ops.pkg_upgrade.result", res)
					if !res.DryRun && res.OK {
						if batch := rs.opsRunner.AuditCollector().CollectBatch(ctx, true); !batch.Empty() {
							_ = rs.send(ctx, "ops.audit_batch", batch)
						}
					}
				}()
			}
		case "shell.exec":
			var req ops.ShellExecRequest
			if json.Unmarshal(env.Payload, &req) == nil && req.RequestID != "" {
				go func() {
					res := rs.opsRunner.ExecShell(ctx, req)
					_ = rs.send(ctx, "shell.exec.result", res)
				}()
			}
		case "shell.reboot":
			var req ops.RebootRequest
			if json.Unmarshal(env.Payload, &req) == nil && req.RequestID != "" {
				go func() {
					res := rs.opsRunner.Reboot(ctx, req)
					_ = rs.send(ctx, "shell.reboot.result", res)
				}()
			}
		}
	}
}
