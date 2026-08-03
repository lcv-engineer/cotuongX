// Command server runs the cotuongX backend: the rule engine, the AI opponent,
// the live viewer and the ingest endpoint for the physical board.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"cotuongx/internal/config"
	"cotuongx/internal/httpapi"
	"cotuongx/internal/store"
)

// version is stamped at build time:
//
//	go build -ldflags "-X main.version=$(git describe --tags)" ./cmd/server
var version = "dev"

func main() {
	healthcheck := flag.Bool("healthcheck", false,
		"probe the local /healthz endpoint and exit; used by the container HEALTHCHECK")
	showVersion := flag.Bool("version", false, "print the build version and exit")
	flag.Parse()

	switch {
	case *showVersion:
		fmt.Println(buildVersion())
		return
	case *healthcheck:
		if err := probeHealth(); err != nil {
			fmt.Fprintf(os.Stderr, "unhealthy: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "fatal: %v\n", err)
		os.Exit(1)
	}
}

// probeHealth calls the server's own /healthz. The runtime image is built
// FROM scratch, so there is no curl or shell available to do this instead.
func probeHealth() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	host, port, err := net.SplitHostPort(cfg.Addr)
	if err != nil {
		return fmt.Errorf("parse %s: %w", cfg.Addr, err)
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	url := "http://" + net.JoinHostPort(host, port) + "/healthz"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s returned %s", url, res.Status)
	}
	return nil
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := newLogger(cfg)
	slog.SetDefault(log)

	log.Info("starting cotuongX",
		"version", buildVersion(),
		"addr", cfg.Addr,
		"max_sessions", cfg.MaxSessions,
		"session_ttl", cfg.SessionTTL,
		"ai_budget", cfg.AIBudget,
		"hardware_auth", cfg.HardwareToken != "",
	)
	if cfg.HardwareToken == "" {
		log.Warn("COTUONGX_HARDWARE_TOKEN is unset: the /hardware endpoint is unauthenticated")
	}

	sessions := store.New(store.Config{
		MaxSessions:   cfg.MaxSessions,
		SessionTTL:    cfg.SessionTTL,
		SweepInterval: cfg.SweepInterval,
		AIBudget:      cfg.AIBudget,
	}, log)

	// A demo session always exists so a fresh deployment has something to show.
	if _, err := sessions.Create("demo"); err != nil {
		return fmt.Errorf("seed demo session: %w", err)
	}

	api := &httpapi.Server{
		Store:         sessions,
		StaticDir:     cfg.StaticDir,
		HardwareToken: cfg.HardwareToken,
		Version:       buildVersion(),
		StartedAt:     time.Now(),
	}

	// Signals first: a Ctrl-C during startup should still shut down cleanly.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go sessions.RunJanitor(ctx)

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.Routes(cfg, log),
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
		// WriteTimeout is deliberately left at zero: SSE responses stay open for
		// the life of a match and any deadline would sever the live board feed.
		IdleTimeout: 120 * time.Second,
		ErrorLog:    slog.NewLogLogger(log.Handler(), slog.LevelError),
	}

	serveErr := make(chan error, 1)
	go func() {
		log.Info("listening", "url", "http://localhost"+cfg.Addr+"/view?session_id=demo")
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
		close(serveErr)
	}()

	select {
	case err := <-serveErr:
		if err != nil {
			return fmt.Errorf("listen: %w", err)
		}
	case <-ctx.Done():
		log.Info("shutdown signal received", "timeout", cfg.ShutdownTimeout)
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("graceful shutdown: %w", err)
	}
	log.Info("stopped cleanly")
	return nil
}

func newLogger(cfg config.Config) *slog.Logger {
	var level slog.Level
	switch cfg.LogLevel {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		level = slog.LevelInfo
	}

	opts := &slog.HandlerOptions{Level: level}
	if cfg.LogFormat == "json" {
		return slog.New(slog.NewJSONHandler(os.Stdout, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stdout, opts))
}

// buildVersion prefers the ldflags-stamped version and falls back to the VCS
// revision the Go toolchain embeds, so even an un-stamped `go build` is
// traceable to a commit.
func buildVersion() string {
	if version != "dev" {
		return version
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return version
	}
	rev, dirty := "", ""
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			if len(s.Value) > 12 {
				rev = s.Value[:12]
			} else {
				rev = s.Value
			}
		case "vcs.modified":
			if s.Value == "true" {
				dirty = "-dirty"
			}
		}
	}
	if rev == "" {
		return version
	}
	return version + "+" + rev + dirty
}
