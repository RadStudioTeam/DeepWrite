// Package observability wires structured logging and Prometheus metrics.
// Metrics are registered once, at package init, on the default registry so
// that repeated test server constructions never double-register. Feature
// modules (for example the AI module) may register further default-registry
// metrics; /metrics exposes all of them together.
package observability

import (
	"log/slog"
	"os"
	"strings"
)

// ParseLevel maps a configured level name to a slog.Level. Unknown or empty
// values fall back to info so a typo cannot silence logs.
func ParseLevel(level string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// NewLogger returns the process logger: structured JSON on stdout with
// service/env attributes and the configured level. JSON is used in every
// environment because the API contract promises structured JSON logs and log
// shipping pipelines parse them uniformly. The caller is expected to install
// it with slog.SetDefault.
func NewLogger(env, level string) *slog.Logger {
	h := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: ParseLevel(level),
		// Keep the time in UTC with a stable, sortable layout.
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey && a.Value.Kind() == slog.KindTime {
				a.Value = slog.StringValue(a.Value.Time().UTC().Format("2006-01-02T15:04:05.000Z07:00"))
				return a
			}
			return a
		},
	})
	l := slog.New(h).With("service", "deepwrite")
	if env != "" {
		l = l.With("env", env)
	}
	return l
}
