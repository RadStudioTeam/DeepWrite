// Package bootstrap is the only place where concrete infrastructure, providers
// and feature modules are wired together. cmd/api stays a thin process shell.
package bootstrap

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // make APP_TIMEZONE work in minimal containers

	"deepwrite/api/internal/aiapi"
	"deepwrite/api/internal/config"
	"deepwrite/api/internal/httpapi"
	"deepwrite/api/internal/infra/cache"
	"deepwrite/api/internal/infra/mailer"
	"deepwrite/api/internal/observability"
	"deepwrite/api/internal/repo"
	"deepwrite/api/internal/repo/memory"
	"deepwrite/api/internal/repo/postgres"
)

const (
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 120 * time.Second
	shutdownTimeout   = 25 * time.Second
)

// Run loads configuration, wires the application and serves HTTP until the
// process receives SIGINT/SIGTERM. It returns nil on a clean shutdown.
func Run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	logger := observability.NewLogger(cfg.App.Env, cfg.Observability.LogLevel)
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	return serve(ctx, cfg, logger)
}

func serve(ctx context.Context, cfg *config.Config, logger *slog.Logger) error {
	// --- persistence -----------------------------------------------------
	var store repo.Store
	var closeStore func()
	switch cfg.Store.Mode {
	case "memory":
		store = memory.New()
		logger.Warn("using in-memory store: data will be lost on restart (demo/test mode)")
	case "postgres":
		if err := postgres.Migrate(ctx, cfg.Store.DatabaseURL); err != nil {
			return err
		}
		pg, err := postgres.Open(ctx, cfg.Store.DatabaseURL)
		if err != nil {
			return err
		}
		store = pg
		closeStore = pg.Close
	default:
		return errors.New("bootstrap: unsupported store mode " + cfg.Store.Mode)
	}
	if closeStore != nil {
		defer closeStore()
	}

	// --- cache & mail ----------------------------------------------------
	cacheStore, err := cache.NewFromConfig(ctx, cfg.Cache)
	if err != nil {
		return err
	}
	defer func() { _ = cacheStore.Close() }()

	mail, err := mailer.New(cfg.Mail, logger)
	if err != nil {
		return err
	}

	// --- AI feature module ----------------------------------------------
	aiModule, err := aiapi.NewModule(aiapi.Options{
		Config: cfg,
		Store:  store,
		Cache:  cacheStore,
		Logger: logger,
	})
	if err != nil {
		return err
	}
	if err := aiModule.Start(ctx); err != nil {
		return err
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := aiModule.Close(closeCtx); err != nil {
			logger.Error("ai module shutdown error", "error", err)
		}
	}()

	// --- HTTP server -----------------------------------------------------
	api := httpapi.NewServer(cfg, store, cacheStore, mail)
	engine := api.Engine(aiModule)

	server := &http.Server{
		Addr:              cfg.HTTP.Addr,
		Handler:           engine,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
		// WriteTimeout is intentionally zero: SSE generations can legitimately
		// outlive any fixed limit. Per-provider contexts and request contexts
		// bound individual calls; the edge enforces its own long timeout.
	}

	serverErr := make(chan error, 1)
	go func() {
		logger.Info("deepwrite api listening",
			"addr", cfg.HTTP.Addr,
			"env", cfg.App.Env,
			"version", cfg.App.Version,
			"store", cfg.Store.Mode,
			"cache", cfg.Cache.Driver,
			"llm", cfg.LLM.Provider,
			"embed", cfg.Embed.Provider,
			"search", cfg.Search.Provider,
			"demo_mode", cfg.DemoMode(),
		)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	select {
	case err := <-serverErr:
		return err
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Error("http shutdown error", "error", err)
		_ = server.Close()
	}
	logger.Info("deepwrite api stopped")
	return nil
}
