package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"moshiro/backend/internal/console"
	"moshiro/backend/internal/logging"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	listen := flag.String("listen", "127.0.0.1:8080", "HTTP listen address")
	webDir := flag.String("web-dir", "", "directory containing the built display frontend")
	dbPath := flag.String("db", "data/moshiro.db", "SQLite database file")
	secureCookies := flag.Bool("secure-cookies", true, "require HTTPS for browser session cookies")
	bootstrap := flag.String("bootstrap-admin", "", "promote a registered username when no administrator exists")
	flag.Parse()

	if *bootstrap != "" {
		if err := console.BootstrapAdmin(context.Background(), *dbPath, *bootstrap); err != nil {
			fatal(err)
		}
		slog.Info("first administrator enabled")
		return
	}

	if *webDir != "" {
		if _, err := os.Stat(filepath.Join(*webDir, "index.html")); err != nil {
			fatal(err)
		}
	}

	management, err := console.Open(*dbPath, *secureCookies)
	if err != nil {
		fatal(err)
	}
	defer management.Close()
	server := &http.Server{
		Addr:              *listen,
		Handler:           routes(*webDir, management),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		IdleTimeout:       time.Minute,
	}
	slog.Info("backend listening", "address", *listen)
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
		console.Status(w, http.StatusOK, "ok")
	}
	api.HandleFunc("GET /api/healthz", health)
	api.HandleFunc("GET /api/v1/display/healthz", health)
	management.Mount(api)
	protection := http.NewCrossOriginProtection()
	protection.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		console.Status(w, http.StatusForbidden, "cross_origin_request")
	}))
	mux.Handle("/api/", logging.LogRequests(protection.Handler(api)))
	if webDir != "" {
		mux.Handle("/", http.FileServer(http.Dir(webDir)))
	}
	return mux
}
