package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	_ "time/tzdata" // embed the IANA database so APP_TIMEZONE works without system tzdata

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"deepwrite/api/internal/config"
	"deepwrite/api/internal/infra/cache"
	"deepwrite/api/internal/infra/mailer"
	"deepwrite/api/internal/repo"
	"deepwrite/api/internal/service/auth"
)

// Server is the core HTTP transport: auth, spaces/members, runs, usage,
// overview, audit, meta and ops endpoints. AI feature routes are mounted via
// RouteRegistrar so this package never imports the AI module.
type Server struct {
	cfg            *config.Config
	store          repo.Store
	cache          cache.Cache
	mail           mailer.Mailer
	auth           *auth.Service
	logger         *slog.Logger
	loc            *time.Location
	tzName         string
	allowedOrigins map[string]struct{}
}

// NewServer wires the core server around the configured ports. cache and mail
// may be nil (memory cache / cfg-derived mailer fallback) so bootstrap and
// tests can construct it minimally; a nil store is not usable for data routes.
func NewServer(cfg *config.Config, store repo.Store, kv cache.Cache, mail mailer.Mailer) *Server {
	if cfg == nil {
		cfg = &config.Config{}
	}
	logger := slog.Default()
	if kv == nil {
		kv = cache.NewMemory()
	}
	if mail == nil {
		m, err := mailer.New(cfg.Mail, logger)
		if err != nil {
			logger.Warn("mailer configuration invalid; falling back to log driver", "error", err)
			m, _ = mailer.New(config.MailConfig{Driver: "log", Timeout: cfg.Mail.Timeout}, logger)
		}
		mail = m
	}
	loc, tzName := loadAppLocation(cfg.App.Timezone)
	return &Server{
		cfg:            cfg,
		store:          store,
		cache:          kv,
		mail:           mail,
		auth:           auth.New(cfg, store, kv, mail, logger),
		logger:         logger,
		loc:            loc,
		tzName:         tzName,
		allowedOrigins: buildAllowedOrigins(cfg.HTTP.AllowedOrigins, cfg.App.PublicURL),
	}
}

// Engine builds a gin engine with middleware, ops routes, public routes and
// the authenticated /api/v1 group. Each registrar receives that authenticated
// group and mounts its own routes on it. Engine may be called more than once
// (for example in tests); every call returns an independent engine.
func (s *Server) Engine(registrars ...RouteRegistrar) *gin.Engine {
	engine := gin.New()
	engine.HandleMethodNotAllowed = false
	// Never trust forwarding headers unless the peer is a configured proxy;
	// an empty list means "trust no proxy" and ClientIP falls back to RemoteAddr.
	if err := engine.SetTrustedProxies(s.cfg.HTTP.TrustedProxies); err != nil {
		s.logger.Warn("invalid TRUSTED_PROXIES; disabling proxy trust", "error", err)
		_ = engine.SetTrustedProxies(nil)
	}

	// Outer → inner: request id, access log, metrics, panic recovery, cache
	// control, CORS, Origin/CSRF guard, routing.
	engine.Use(
		s.requestIDMiddleware(),
		s.accessLogMiddleware(),
		s.metricsMiddleware(),
		s.recoveryMiddleware(),
		s.cacheControlMiddleware(),
		s.corsMiddleware(),
		s.originGuardMiddleware(),
	)

	// Ops endpoints live at the root, outside /api/v1 and without auth. The
	// /metrics handler serves the default Prometheus registry, so metrics
	// registered by feature modules (e.g. the AI module) are exposed too.
	engine.GET("/healthz", s.handleHealthz)
	engine.GET("/readyz", s.handleReadyz)
	engine.GET("/metrics", gin.WrapH(promhttp.Handler()))

	v1 := engine.Group("/api/v1")

	// Public routes.
	v1.GET("/meta", s.handleMeta)
	v1.POST("/auth/otp/request", s.handleOTPRequest)
	v1.POST("/auth/otp/verify", s.handleOTPVerify)
	v1.POST("/auth/refresh", s.handleRefresh)
	v1.POST("/auth/logout", s.handleLogout)

	// Authenticated routes: every request re-validates the JWT and re-checks
	// membership in the store, so removals take effect immediately.
	authed := v1.Group("")
	authed.Use(s.authMiddleware())
	authed.GET("/auth/me", s.handleMe)
	authed.PATCH("/auth/me", s.handleUpdateMe)
	authed.POST("/auth/switch-space", s.handleSwitchSpace)

	authed.POST("/spaces", s.handleCreateSpace)
	authed.PATCH("/spaces/:id", s.handleUpdateSpace)
	authed.GET("/spaces/:id/members", s.handleListMembers)
	authed.POST("/spaces/:id/members", s.handleAddMember)
	authed.PATCH("/spaces/:id/members/:user_id", s.handleUpdateMember)
	authed.DELETE("/spaces/:id/members/:user_id", s.handleRemoveMember)

	authed.GET("/runs", s.handleListRuns)
	authed.GET("/runs/:id", s.handleGetRun)
	authed.GET("/usage/summary", s.handleUsageSummary)
	authed.GET("/overview", s.handleOverview)
	authed.GET("/audit-logs", s.handleAuditLogs)

	for _, r := range registrars {
		if r != nil {
			r.RegisterRoutes(authed)
		}
	}

	engine.NoRoute(s.handleNoRoute)
	return engine
}

func loadAppLocation(name string) (*time.Location, string) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Asia/Shanghai"
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		slog.Warn("invalid APP_TIMEZONE; falling back to UTC", "timezone", name, "error", err)
		return time.UTC, "UTC"
	}
	return loc, name
}

func normalizeOrigin(origin string) string {
	return strings.ToLower(strings.TrimRight(strings.TrimSpace(origin), "/"))
}

// originOfURL extracts scheme://host from APP_PUBLIC_URL (dropping any path).
func originOfURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return normalizeOrigin(raw)
	}
	return normalizeOrigin(u.Scheme + "://" + u.Host)
}

// buildAllowedOrigins is CORS_ALLOWED_ORIGINS plus the origin of APP_PUBLIC_URL.
func buildAllowedOrigins(configured []string, publicURL string) map[string]struct{} {
	out := make(map[string]struct{}, len(configured)+1)
	for _, o := range configured {
		if n := normalizeOrigin(o); n != "" {
			out[n] = struct{}{}
		}
	}
	if n := originOfURL(publicURL); n != "" {
		out[n] = struct{}{}
	}
	return out
}

func (s *Server) isAllowedOrigin(origin string) bool {
	if origin == "" {
		return false
	}
	_, ok := s.allowedOrigins[normalizeOrigin(origin)]
	return ok
}

// handleNoRoute returns the standard error envelope for unknown paths (and
// unsupported methods) instead of gin's plain-text 404.
func (s *Server) handleNoRoute(c *gin.Context) {
	WriteError(c, NotFound("接口不存在"))
}

// handleHealthz is the unauthenticated liveness probe.
func (s *Server) handleHealthz(c *gin.Context) {
	version := s.cfg.App.Version
	if version == "" {
		version = "0.1.0"
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok", "version": version})
}

// handleReadyz pings the store and cache. It never leaks underlying errors;
// the checks map only says "ok" or "unavailable".
func (s *Server) handleReadyz(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()
	checks := make(map[string]string, 2)
	ready := true
	if s.store == nil {
		checks["store"] = "unavailable"
		ready = false
	} else if err := s.store.Ping(ctx); err != nil {
		s.logger.Warn("readyz: store ping failed", "error", err)
		checks["store"] = "unavailable"
		ready = false
	} else {
		checks["store"] = "ok"
	}
	if s.cache == nil {
		checks["cache"] = "unavailable"
		ready = false
	} else if err := s.cache.Ping(ctx); err != nil {
		s.logger.Warn("readyz: cache ping failed", "error", err)
		checks["cache"] = "unavailable"
		ready = false
	} else {
		checks["cache"] = "ok"
	}
	if ready {
		c.JSON(http.StatusOK, gin.H{"status": "ready", "checks": checks})
		return
	}
	c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not_ready", "checks": checks})
}
