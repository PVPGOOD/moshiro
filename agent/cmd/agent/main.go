package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"moshiro-agent/internal/buildinfo"
	"moshiro-agent/internal/control"
	"moshiro-agent/internal/enroll"
	"moshiro-agent/internal/localapi"
	"moshiro-agent/internal/uninstall"
)

func main() {
	if len(os.Args) >= 2 {
		if os.Args[1] == "uninstall" {
			fs := flag.NewFlagSet("uninstall", flag.ExitOnError)
			cfgPath := fs.String("config", defaultConfigPath(), "path to enrolled agent.json")
			_ = fs.Parse(os.Args[2:])
			if err := uninstall.Run(uninstall.Options{
				ConfigPath: *cfgPath,
				Reason:     "manual uninstall requested",
			}); err != nil {
				log.Fatal(err)
			}
			return
		}
		if isCLISubcommand(os.Args[1]) {
			os.Exit(runCLISubcommand(os.Args[1], os.Args[2:], os.Stdout, os.Stderr))
		}
	}
	showVersion := flag.Bool("version", false, "print version and exit")
	backend := flag.String("backend", "http://127.0.0.1:8080", "backend base URL")
	configPath := flag.String("config", "", "path to enrolled agent.json")
	enrollToken := flag.String("enroll-token", "", "one-time enrollment token (mst_...)")
	listen := flag.String("listen", "127.0.0.1:19401", "local loopback REST API address")
	updateAPI := flag.String("update-api", os.Getenv("MOSHIRO_UPDATE_API"), "optional override for GitHub Releases API base URL")
	flag.Parse()

	if *showVersion {
		fmt.Println(buildinfo.Version)
		return
	}

	fmt.Printf("moshiro-agent %s (%s/%s, %s)\n", buildinfo.String(), runtime.GOOS, runtime.GOARCH, runtime.Version())

	// One-time enrollment mode.
	if *enrollToken != "" {
		if *configPath == "" {
			*configPath = "agent.json"
		}
		client := &http.Client{Timeout: 10 * time.Second}
		cfg, err := enroll.Run(context.Background(), client, *backend, *enrollToken, buildinfo.Version, buildinfo.Commit)
		if err != nil {
			log.Fatal(err)
		}
		if err := enroll.Save(*configPath, cfg); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("Enrolled node %q (id=%d), saved to %s\n", cfg.Name, cfg.NodeID, *configPath)
		return
	}

	// Daemon mode when -config is provided.
	if *configPath != "" {
		cfg, err := loadConfig(*configPath)
		if err != nil {
			log.Fatal(err)
		}
		if cfg.BackendURL == "" {
			cfg.BackendURL = *backend
		}
		auditOn := true
		if cfg.AuditCollectEnabled != nil {
			auditOn = *cfg.AuditCollectEnabled
		}
		api := localapi.New(localapi.Snapshot{
			NodeID:     cfg.NodeID,
			Name:       cfg.Name,
			Version:    buildinfo.Version,
			Commit:     buildinfo.Commit,
			OS:         runtime.GOOS,
			Arch:       runtime.GOARCH,
			Connected:  false,
			WorkState:  "idle",
			ProbePort:  cfg.ProbePort,
			ProbeReady: false,
			Protocols:  cfg.Protocols,
		}, localapi.ConfigView{
			BackendURL:             cfg.BackendURL,
			ConfigVersion:          cfg.ConfigVersion,
			ProbePort:              cfg.ProbePort,
			Protocols:              cfg.Protocols,
			HeartbeatSec:           cfg.HeartbeatSec,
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
		})

		srv := &http.Server{Addr: *listen, Handler: api}
		go func() {
			if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				log.Printf("local api error: %v", err)
			}
		}()

		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		control.Run(ctx, cfg, api, control.Options{
			ConfigPath:    *configPath,
			UpdateAPIBase: *updateAPI,
		})
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		return
	}

	// Simple connectivity check mode.
	client := &http.Client{Timeout: 5 * time.Second}
	if err := checkBackend(client, *backend); err != nil {
		log.Fatal(err)
	}
	fmt.Println("Backend OK")
}

func defaultConfigPath() string {
	if os.Geteuid() == 0 {
		return "/etc/moshiro/agent.json"
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return home + "/.config/moshiro/agent.json"
	}
	return "agent.json"
}

func loadConfig(path string) (enroll.Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return enroll.Config{}, err
	}
	var cfg enroll.Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return enroll.Config{}, err
	}
	return cfg, nil
}

func checkBackend(client *http.Client, backend string) error {
	endpoint, err := url.JoinPath(backend, "api", "healthz")
	if err != nil {
		return fmt.Errorf("invalid backend URL: %w", err)
	}
	response, err := client.Get(endpoint)
	if err != nil {
		return fmt.Errorf("backend health check: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("backend health check: HTTP %d", response.StatusCode)
	}
	var health struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1024)).Decode(&health); err != nil {
		return fmt.Errorf("invalid backend health response: %w", err)
	}
	if health.Status != "ok" {
		return fmt.Errorf("backend health status: %q", health.Status)
	}
	return nil
}
