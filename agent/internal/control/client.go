package control

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"

	"github.com/coder/websocket"
	"moshiro-agent/internal/buildinfo"
	"moshiro-agent/internal/enroll"
	"moshiro-agent/internal/localapi"
)

const ProtocolVersion = 1

type Envelope struct {
	V       int             `json:"v"`
	Type    string          `json:"type"`
	TS      string          `json:"ts"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

type HelloPayload struct {
	Version     string   `json:"version"`
	Commit      string   `json:"commit"`
	BuildTime   string   `json:"build_time"`
	GoVersion   string   `json:"go_version"`
	RuntimeMode string   `json:"runtime_mode"`
	OS          string   `json:"os"`
	Arch        string   `json:"arch"`
	Protocols   []string `json:"protocols"`
	ProbePort   int      `json:"probe_port"`
}

type HeartbeatPayload struct {
	WorkState  string `json:"work_state"`
	ProbeReady bool   `json:"probe_ready"`
	LastError  string `json:"last_error,omitempty"`
}

type ConfigSyncPayload struct {
	ProbePort      int      `json:"probe_port"`
	Protocols      []string `json:"protocols"`
	HeartbeatSec   int      `json:"heartbeat_sec"`
	MaxBandwidthMB int      `json:"max_bandwidth_mb"`
	MaxConcurrency int      `json:"max_concurrency"`
	Paused         bool     `json:"paused"`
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

func sendFrame(ctx context.Context, conn *websocket.Conn, msgType string, payload any) error {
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
	wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return conn.Write(wctx, websocket.MessageText, data)
}

// Run maintains the persistent WSS control connection with exponential backoff + jitter.
func Run(ctx context.Context, cfg enroll.Config, api *localapi.Server) {
	endpoint, err := wsEndpoint(cfg.BackendURL)
	if err != nil {
		api.UpdateStatus(func(s *localapi.Snapshot) {
			s.Connected = false
			s.LastError = err.Error()
		})
		return
	}

	backoff := time.Second
	for ctx.Err() == nil {
		err := connectOnce(ctx, endpoint, &cfg, api)
		if ctx.Err() != nil {
			return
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

func connectOnce(ctx context.Context, endpoint string, cfg *enroll.Config, api *localapi.Server) error {
	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(dialCtx, endpoint, &websocket.DialOptions{
		HTTPHeader: http.Header{
			"Authorization": {"Bearer " + cfg.Credential},
		},
	})
	if err != nil {
		return err
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	conn.SetReadLimit(64 * 1024)

	api.UpdateStatus(func(s *localapi.Snapshot) {
		s.Connected = true
		s.LastError = ""
	})

	// Report running agent tag, commit, build_time, Go version, and runtime environment immediately.
	if err := sendFrame(ctx, conn, "agent.hello", HelloPayload{
		Version:     buildinfo.Version,
		Commit:      buildinfo.Commit,
		BuildTime:   buildinfo.BuildTime,
		GoVersion:   runtime.Version(),
		RuntimeMode: detectRuntimeMode(),
		OS:          runtime.GOOS,
		Arch:        runtime.GOARCH,
		Protocols:   cfg.Protocols,
		ProbePort:   cfg.ProbePort,
	}); err != nil {
		return err
	}

	interval := time.Duration(cfg.HeartbeatSec) * time.Second
	if interval < 5*time.Second {
		interval = 15 * time.Second
	}
	hbCtx, stopHB := context.WithCancel(ctx)
	defer stopHB()
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-ticker.C:
				workState := "idle"
				if cfg.Paused {
					workState = "paused"
				}
				if err := sendFrame(hbCtx, conn, "agent.heartbeat", HeartbeatPayload{
					WorkState:  workState,
					ProbeReady: true,
				}); err == nil {
					api.UpdateStatus(func(s *localapi.Snapshot) {
						s.WorkState = workState
						s.LastHeartbeatAt = time.Now().UTC().Format(time.RFC3339)
					})
				}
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
		if env.Type == "config.sync" {
			var next ConfigSyncPayload
			if json.Unmarshal(env.Payload, &next) == nil {
				cfg.ProbePort = next.ProbePort
				cfg.Protocols = next.Protocols
				cfg.HeartbeatSec = next.HeartbeatSec
				cfg.MaxBandwidthMB = next.MaxBandwidthMB
				cfg.MaxConcurrency = next.MaxConcurrency
				cfg.Paused = next.Paused
				api.UpdateConfig(localapi.ConfigView{
					BackendURL:     cfg.BackendURL,
					ProbePort:      cfg.ProbePort,
					Protocols:      cfg.Protocols,
					HeartbeatSec:   cfg.HeartbeatSec,
					MaxBandwidthMB: cfg.MaxBandwidthMB,
					MaxConcurrency: cfg.MaxConcurrency,
					Paused:         cfg.Paused,
				})
				api.UpdateStatus(func(s *localapi.Snapshot) {
					s.ProbePort = cfg.ProbePort
					s.Protocols = cfg.Protocols
					if cfg.Paused {
						s.WorkState = "paused"
					} else if s.WorkState == "paused" {
						s.WorkState = "idle"
					}
				})
			}
		}
	}
}
