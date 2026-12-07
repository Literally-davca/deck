package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // the image is FROM scratch: no system zone database

	"deck/internal/api"
	"deck/internal/audit"
	"deck/internal/auth"
	"deck/internal/config"
	"deck/internal/store"
	"deck/internal/widgets"
)

var version = "dev"

// Deck is a pure HTTP server binary with zero CLI subcommands; all configuration lives in
// YAML/files, DECK_* environment variables, and the Web UI.
func main() {
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	listenAddr := envOr("DECK_LISTEN", ":8090")
	dataDir := envOr("DECK_DATA_DIR", "./data")

	// Break-glass password reset via environment variable without any CLI subcommand.
	if strings.EqualFold(os.Getenv("DECK_RESET_AUTH"), "true") {
		if sec, err := config.LoadSecrets(dataDir); err == nil && sec.PasswordHash != "" {
			sec.PasswordHash = ""
			if err := config.SaveSecrets(dataDir, sec); err == nil {
				log.Warn("DECK_RESET_AUTH=true cleared auth.password_hash in secrets.yaml")
			}
		}
	}

	cfgMgr := config.NewManager(dataDir)
	db := store.NewLazy(dataDir)
	defer db.Close()

	snap, err := cfgMgr.Load()
	if err != nil && !errors.Is(err, config.ErrUninitialized) {
		log.Warn("initial deck.yaml load had errors", "err", err)
	}

	auditMode := "jsonl"
	if snap != nil && snap.Config != nil && snap.Config.Auth.AuditMode != "" {
		auditMode = snap.Config.Auth.AuditMode
	}
	auditLog := audit.NewLogger(dataDir, db, auditMode)
	authSvc := auth.NewService(cfgMgr, db)
	widgetSvc := widgets.NewService(dataDir)
	sse := api.NewSSEHub()

	if tok := authSvc.EnsureBootstrapToken(listenAddr); tok != "" {
		if authSvc.NeedsPasswordRecovery() {
			log.Warn("admin password recovery token (one-time use)", "token", tok)
		} else {
			log.Info("first-run onboarding setup token (one-time use)", "token", tok)
		}
	}

	cfgMgr.OnChange(func(s *config.Snapshot) {
		if s.Config != nil && s.Config.Auth.AuditMode != "" {
			auditLog.SetMode(s.Config.Auth.AuditMode)
		}
		if s.LastError != nil {
			sse.Broadcast("config_error", s.LastError.Error())
		} else {
			sse.Broadcast("config", s.Revision)
		}
	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if watcher, wErr := config.NewWatcher(cfgMgr, func() {
		sse.Broadcast("css", time.Now().Format("150405.000"))
	}); wErr == nil {
		go watcher.Run(ctx)
	}

	srv := api.NewServer(cfgMgr, db, authSvc, widgetSvc, auditLog, sse, version)
	httpSrv := &http.Server{
		Addr:              listenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Info("deck listening", "addr", listenAddr, "dataDir", dataDir, "version", version)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("http server failed", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
}

func envOr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}
