// Command migrate applies DeepWrite's embedded database migrations and exits.
// The API also runs migrations at startup; this command exists for CI checks
// and pre-deploy jobs where migrations should run before new code is rolled
// out. It uses the same configuration loader as the API (root .env files +
// process environment) and requires STORE_MODE=postgres.
package main

import (
	"context"
	"log/slog"
	"os"
	"time"
	_ "time/tzdata"

	"deepwrite/api/internal/config"
	"deepwrite/api/internal/observability"
	"deepwrite/api/internal/repo/postgres"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("migrate: invalid configuration", "error", err)
		os.Exit(1)
	}
	logger := observability.NewLogger(cfg.App.Env, cfg.Observability.LogLevel)
	slog.SetDefault(logger)
	if cfg.Store.Mode != "postgres" {
		logger.Error("migrate: STORE_MODE must be postgres", "store_mode", cfg.Store.Mode)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := postgres.Migrate(ctx, cfg.Store.DatabaseURL); err != nil {
		logger.Error("migrate: failed", "error", err)
		os.Exit(1)
	}
	logger.Info("migrate: database is up to date")
}
