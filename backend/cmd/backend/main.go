package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"moshiro/backend/internal/console"
	"moshiro/backend/internal/logging"
	"moshiro/backend/internal/system"
	"moshiro/backend/internal/updater"
	"moshiro/internal/buildinfo"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	listen := flag.String("listen", "127.0.0.1:8080", "HTTP listen address")
	webDir := flag.String("web-dir", "", "directory containing the built display frontend")
	adminWebDir := flag.String("admin-web-dir", "", "optional directory containing the built admin frontend for updater replacement")
	dbPath := flag.String("db", "data/moshiro.db", "SQLite database file")
	secureCookies := flag.Bool("secure-cookies", true, "require HTTPS for browser session cookies")
	flag.Parse()

	if *webDir != "" {
		if _, err := os.Stat(filepath.Join(*webDir, "index.html")); err != nil {
			fatal(err)
		}
	}

	exePath, _ := os.Executable()
	rtMode := system.DetectRuntime().Mode
	if rolled, target, err := updater.CheckBootGuard(exePath, *webDir, 3); err != nil {
		slog.Error("boot guard check failed", "error", err)
	} else if rolled {
		slog.Warn("rolled back broken update", "target_version", target)
		updater.ScheduleRestart(exePath, rtMode, nil)
		select {}
	}
	updater.StartHealthyTimer(exePath, 30*time.Second)

	management, err := console.Open(*dbPath, *secureCookies)
	if err != nil {
		fatal(err)
	}
	defer management.Close()
	if code := management.ClaimCode(); code != "" {
		slog.Info("system awaiting initialization", "state", system.StateInitializing, "claim_code", code)
	}
	server := &http.Server{
		Addr:              *listen,
		Handler:           routes(*webDir, management),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		IdleTimeout:       time.Minute,
	}
	resolvedAdminWeb := *adminWebDir
	if resolvedAdminWeb == "" && *webDir != "" {
		sibling := filepath.Join(filepath.Dir(*webDir), "admin")
		if _, err := os.Stat(filepath.Join(sibling, "index.html")); err == nil {
			resolvedAdminWeb = sibling
		}
	}
	management.ConfigureUpdater(*webDir, resolvedAdminWeb, func() {
		updater.ScheduleRestart(exePath, rtMode, func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = server.Shutdown(ctx)
			_ = management.Close()
		})
	})
	info := buildinfo.Get()
	slog.Info("backend listening", "address", *listen, "state", management.SystemState(),
		"version", info.Version, "commit", info.Commit, "build_time", info.BuildTime)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fatal(err)
	}
}

func fatal(err error) {
	slog.Error("backend command failed", "error", err)
	os.Exit(1)
}

func routes(webDir string, management *console.Console) http.Handler {
	mux := http.NewServeMux()
	api := http.NewServeMux()
	health := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		state := management.SystemState()
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status":      "ok",
			"state":       state,
			"state_label": system.StateLabel(state),
		})
	}
	api.HandleFunc("GET /api/healthz", health)
	api.HandleFunc("GET /api/v1/display/healthz", health)
	management.Mount(api)
	mux.Handle("/api/", logging.LogRequests(management.OriginGuard(api)))
	if webDir != "" {
		mux.Handle("/", http.FileServer(http.Dir(webDir)))
	}
	return mux
}
