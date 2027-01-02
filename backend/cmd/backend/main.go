package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kardianos/service"
	"moshiro/backend/internal/console"
	"moshiro/backend/internal/installcode"
	"moshiro/backend/internal/logging"
	"moshiro/backend/internal/metrics"
	"moshiro/backend/internal/migrate"
	"moshiro/backend/internal/system"
	"moshiro/backend/internal/traffic"
	"moshiro/backend/internal/updater"
	"moshiro/internal/buildinfo"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	if len(os.Args) >= 2 && os.Args[1] == "service" {
		if err := handleServiceCommand(os.Args[2:]); err != nil {
			fatal(err)
		}
		return
	}
	if len(os.Args) >= 2 && os.Args[1] == "migrate" {
		if err := handleMigrateCommand(os.Args[2:]); err != nil {
			fatal(err)
		}
		return
	}
	listen := flag.String("listen", "127.0.0.1:8080", "HTTP listen address (guest/public entrypoint when -admin-listen is set)")
	adminListen := flag.String("admin-listen", "", "optional dedicated HTTP listen address for admin frontend and admin/MCP/agent APIs")
	webDir := flag.String("web-dir", "", "directory containing the built display frontend")
	adminWebDir := flag.String("admin-web-dir", "", "directory containing the built admin frontend")
	dbPath := flag.String("db", "data/moshiro.db", "SQLite database file")
	trafficDBPath := flag.String("traffic-db", "data/traffic.db", "SQLite database file for request traffic analytics")
	metricsDBPath := flag.String("metrics-db", "data/metrics.db", "SQLite database file for 90-day hourly telemetry and probe history")
	trustedProxies := flag.String("trusted-proxies", "127.0.0.1/32,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,fc00::/7", "comma-separated proxy CIDRs allowed to supply CF-Connecting-IP / True-Client-IP / X-Forwarded-For / X-Real-IP")
	secureCookies := flag.Bool("secure-cookies", true, "require HTTPS for browser session cookies")
	flag.Parse()

	var shutdownFn func()
	run := func() error {
		return runServer(*listen, *adminListen, *webDir, *adminWebDir, *dbPath, *trafficDBPath, *metricsDBPath, *trustedProxies, *secureCookies, &shutdownFn)
	}
	if !service.Interactive() {
		svc, err := newOSService(os.Args[1:], run, func() {
			if shutdownFn != nil {
				shutdownFn()
			}
		})
		if err != nil {
			fatal(err)
		}
		if err := svc.Run(); err != nil {
			fatal(err)
		}
		return
	}
	if err := run(); err != nil {
		fatal(err)
	}
}

func runServer(listen, adminListen, webDir, adminWebDir, dbPath, trafficDBPath, metricsDBPath, trustedProxies string, secureCookies bool, shutdownOut *func()) error {
	if webDir != "" {
		if _, err := os.Stat(filepath.Join(webDir, "index.html")); err != nil {
			return err
		}
	}
	resolvedAdminWeb := adminWebDir
	if resolvedAdminWeb == "" && webDir != "" {
		sibling := filepath.Join(filepath.Dir(webDir), "admin")
		if _, err := os.Stat(filepath.Join(sibling, "index.html")); err == nil {
			resolvedAdminWeb = sibling
		}
	}
	if adminListen != "" && resolvedAdminWeb != "" {
		if _, err := os.Stat(filepath.Join(resolvedAdminWeb, "index.html")); err != nil {
			return err
		}
	}

	exePath, _ := os.Executable()
	rtMode := system.DetectRuntime().Mode
	if rolled, target, err := updater.CheckBootGuard(exePath, webDir, 3); err != nil {
		slog.Error("boot guard check failed", "error", err)
	} else if rolled {
		_ = updater.RollbackDir(resolvedAdminWeb)
		_ = updater.RollbackSQLite(dbPath)
		updater.AppendBootLog(dbPath, exePath, "WARN", "启动保护检测到连续异常，已自动回退版本 "+target)
		slog.Warn("rolled back broken update", "target_version", target)
		updater.ScheduleRestart(exePath, rtMode, nil)
		select {}
	}
	updater.StartHealthyTimer(exePath, 30*time.Second)

	management, err := console.Open(dbPath, secureCookies)
	if err != nil {
		return err
	}
	defer management.Close()
	trafficStore, err := traffic.Open(trafficDBPath)
	if err != nil {
		slog.Error("traffic store open failed", "error", err)
	} else {
		defer trafficStore.Close()
		management.SetTraffic(trafficStore)
	}
	metricsStore, err := metrics.Open(metricsDBPath)
	if err != nil {
		slog.Error("metrics store open failed", "error", err)
	} else {
		defer metricsStore.Close()
		management.SetMetrics(metricsStore)
	}
	if code := management.ClaimCode(); code != "" {
		slog.Info("system awaiting initialization", "state", system.StateInitializing, "claim_code", code)
	}

	resolveDisplayDir := func() string {
		d, _ := management.ActiveWebDirs(webDir, resolvedAdminWeb)
		return d
	}
	resolveAdminDir := func() string {
		_, a := management.ActiveWebDirs(webDir, resolvedAdminWeb)
		return a
	}

	trusted := traffic.ParseTrustedProxies(trustedProxies)
	var mainHandler http.Handler
	var adminServer *http.Server
	if strings.TrimSpace(adminListen) != "" {
		mainHandler = traffic.Middleware(trafficStore, trusted, guestRoutes(resolveDisplayDir, management, trusted))
		adminServer = &http.Server{
			Addr:              strings.TrimSpace(adminListen),
			Handler:           traffic.Middleware(trafficStore, trusted, adminRoutes(resolveAdminDir, management, trusted)),
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       10 * time.Second,
			IdleTimeout:       time.Minute,
		}
	} else {
		mainHandler = traffic.Middleware(trafficStore, trusted, routesDynamic(resolveDisplayDir, management, trusted))
	}

	server := &http.Server{
		Addr:              listen,
		Handler:           mainHandler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		IdleTimeout:       time.Minute,
	}

	var shutdownOnce sync.Once
	shutdown := func() {
		shutdownOnce.Do(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = server.Shutdown(ctx)
			if adminServer != nil {
				_ = adminServer.Shutdown(ctx)
			}
			if trafficStore != nil {
				_ = trafficStore.Close()
			}
			if metricsStore != nil {
				_ = metricsStore.Close()
			}
			_ = management.Close()
		})
	}
	if shutdownOut != nil {
		*shutdownOut = shutdown
	}
	management.ConfigureUpdater(webDir, resolvedAdminWeb, func() {
		updater.ScheduleRestart(exePath, rtMode, shutdown)
	})

	info := buildinfo.Get()
	if adminServer != nil {
		errCh := make(chan error, 2)
		go func() {
			slog.Info("admin backend listening", "address", adminServer.Addr, "admin_web_dir", resolvedAdminWeb, "version", info.Version)
			if err := adminServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- err
				shutdown()
				return
			}
			errCh <- nil
		}()
		go func() {
			slog.Info("backend listening", "address", listen, "admin_address", adminServer.Addr, "state", management.SystemState(),
				"version", info.Version, "commit", info.Commit, "build_time", info.BuildTime)
			if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- err
				shutdown()
				return
			}
			errCh <- nil
		}()
		err1 := <-errCh
		err2 := <-errCh
		if err1 != nil {
			return err1
		}
		return err2
	}

	slog.Info("backend listening", "address", listen, "state", management.SystemState(),
		"version", info.Version, "commit", info.Commit, "build_time", info.BuildTime)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func fatal(err error) {
	slog.Error("backend command failed", "error", err)
	os.Exit(1)
}

func handleMigrateCommand(args []string) error {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	dbPath := fs.String("db", "data/moshiro.db", "SQLite database file")
	trafficDBPath := fs.String("traffic-db", "data/traffic.db", "SQLite database file for request traffic analytics")
	metricsDBPath := fs.String("metrics-db", "data/metrics.db", "SQLite database file for time-series metrics")
	backupDir := fs.String("backup-dir", "", "directory for pre-migration WAL-safe backups (default: <data>/backups)")
	dryRun := fs.Bool("dry-run", false, "inspect pending migrations without modifying files")
	backup := fs.Bool("backup", true, "create VACUUM INTO snapshots before mutating databases")
	allowVacuum := fs.Bool("vacuum", false, "convert legacy auto_vacuum to INCREMENTAL and run VACUUM")
	pruneLegacy := fs.Bool("prune-legacy", false, "prune unbounded legacy probe/diag detail rows per retention policy")
	if err := fs.Parse(args); err != nil {
		return err
	}
	rep, err := migrate.Run(context.Background(), migrate.Config{
		DBPath:        *dbPath,
		TrafficDBPath: *trafficDBPath,
		MetricsDBPath: *metricsDBPath,
		BackupDir:     *backupDir,
		DryRun:        *dryRun,
		Backup:        *backup,
		AllowVacuum:   *allowVacuum,
		PruneLegacy:   *pruneLegacy,
	})
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(rep)
	return err
}

func buildAPIMux(management *console.Console, guest bool) http.Handler {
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
	if guest {
		management.MountGuest(api)
	} else {
		management.Mount(api)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Gate both REST and SSE before dispatch, including escaped URL segments.
		p := path.Clean(r.URL.Path)
		if (strings.HasPrefix(p, "/api/v1/display/") && p != "/api/v1/display/healthz" || p == "/api/v1/auth/register" || p == "/api/v1/auth/login") && management.SystemState() == system.StateInitializing {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "setup_required", "state": system.StateInitializing, "state_label": system.StateLabel(system.StateInitializing)})
			return
		}
		api.ServeHTTP(w, r)
	})
}

func writeNotFoundJSON(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte(`{"status":"not_found"}`))
}

func allowAPIOnly(next http.Handler, allow func(p string) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allow(r.URL.Path) {
			writeNotFoundJSON(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isGuestAPIPath(p string) bool {
	return p == "/api/healthz" ||
		strings.HasPrefix(p, "/api/v1/display/") ||
		strings.HasPrefix(p, "/api/v1/auth/")
}

func isAdminAPIPath(p string) bool {
	return p == "/api/healthz" ||
		strings.HasPrefix(p, "/api/v1/admin/") ||
		strings.HasPrefix(p, "/api/v1/auth/") ||
		strings.HasPrefix(p, "/api/v1/agent/") ||
		p == "/api/v1/mcp"
}

func newStaticHandler(resolveDir func() string, spaFallback bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api" {
			writeNotFoundJSON(w)
			return
		}
		// A single domain can route root requests to the display server and
		// agent requests to the admin server. Never resolve credentials here.
		if r.Method == http.MethodGet && len(r.URL.Path) == 6 && installcode.Valid(r.URL.Path[1:]) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			http.Redirect(w, r, "/api/v1/agent/install/"+r.URL.Path[1:], http.StatusFound)
			return
		}
		dir := strings.TrimSpace(resolveDir())
		if dir == "" {
			http.NotFound(w, r)
			return
		}
		clean := path.Clean("/" + r.URL.Path)
		if clean == "/" {
			w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
			http.ServeFile(w, r, filepath.Join(dir, "index.html"))
			return
		}
		rel := strings.TrimPrefix(clean, "/")
		target := filepath.Join(dir, filepath.FromSlash(rel))
		absRoot, err1 := filepath.Abs(dir)
		absTarget, err2 := filepath.Abs(target)
		if err1 != nil || err2 != nil || (!strings.HasPrefix(absTarget, absRoot+string(filepath.Separator)) && absTarget != absRoot) {
			http.NotFound(w, r)
			return
		}
		info, err := os.Stat(absTarget)
		if err == nil && !info.IsDir() {
			if strings.HasPrefix(clean, "/assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else if strings.HasSuffix(clean, ".html") {
				w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
			}
			http.ServeFile(w, r, absTarget)
			return
		}
		if spaFallback && !strings.HasPrefix(clean, "/assets/") {
			indexPath := filepath.Join(dir, "index.html")
			if _, idxErr := os.Stat(indexPath); idxErr == nil {
				w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
				http.ServeFile(w, r, indexPath)
				return
			}
		}
		http.NotFound(w, r)
	})
}

// routes constructs the unified single-port handler (used in tests and legacy callers).
func routes(webDir string, management *console.Console, trusted []*net.IPNet) http.Handler {
	return routesDynamic(func() string { return webDir }, management, trusted)
}

func routesDynamic(resolveWebDir func() string, management *console.Console, trusted []*net.IPNet) http.Handler {
	mux := http.NewServeMux()
	api := buildAPIMux(management, false)
	mux.Handle("/api/", logging.LogRequests(traffic.AttachClient(trusted, management.OriginGuard(api))))
	mux.Handle("/", newStaticHandler(resolveWebDir, false))
	return mux
}

// guestRoutes serves the public display frontend and guest/auth APIs only,
// blocking /api/v1/admin/*, /api/v1/agent/*, and /api/v1/mcp so the guest port can be exposed directly via Tunnel.
func guestRoutes(resolveWebDir func() string, management *console.Console, trusted []*net.IPNet) http.Handler {
	mux := http.NewServeMux()
	api := buildAPIMux(management, true)
	guarded := allowAPIOnly(management.OriginGuard(api), func(p string) bool {
		if path.Clean(p) == "/api/v1/auth/initialize" && management.SystemState() != system.StateInitializing {
			return false
		}
		return isGuestAPIPath(p)
	})
	mux.HandleFunc("GET /setup", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if management.SystemState() != system.StateInitializing {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "/", http.StatusFound)
	})
	mux.Handle("/api/", logging.LogRequests(traffic.AttachClient(trusted, guarded)))
	mux.Handle("/", newStaticHandler(resolveWebDir, false))
	return mux
}

// adminRoutes serves the admin SPA frontend and admin/auth/agent/MCP APIs on a dedicated port
// suitable for binding to a separate domain or private Cloudflare Tunnel.
func adminRoutes(resolveAdminDir func() string, management *console.Console, trusted []*net.IPNet) http.Handler {
	mux := http.NewServeMux()
	api := buildAPIMux(management, false)
	guarded := allowAPIOnly(management.OriginGuard(api), isAdminAPIPath)
	mux.Handle("/api/", logging.LogRequests(traffic.AttachClient(trusted, guarded)))
	mux.Handle("/", newStaticHandler(resolveAdminDir, true))
	return mux
}
