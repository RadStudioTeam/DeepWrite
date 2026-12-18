package httpapi

import (
	"fmt"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"deepwrite/api/internal/observability"
)

const requestIDHeader = "X-Request-ID"

// sanitizeRequestID accepts a client-supplied request id only when it is a
// short, log-safe token (letters, digits, dot, underscore, hyphen). Anything
// else is replaced by a generated id, which prevents header/log injection.
func sanitizeRequestID(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 128 {
		return ""
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.', c == '_', c == '-':
		default:
			return ""
		}
	}
	return raw
}

// requestIDMiddleware echoes a sanitized X-Request-ID or generates one
// (req_<uuid>), stores it on the context and sets it on the response.
func (s *Server) requestIDMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := sanitizeRequestID(c.GetHeader(requestIDHeader))
		if id == "" {
			id = "req_" + uuid.NewString()
		}
		c.Writer.Header().Set(requestIDHeader, id)
		SetRequestID(c, id)
		c.Next()
	}
}

// accessLogMiddleware writes one structured log line per request. It logs
// only low-risk fields: never cookies, Authorization headers, request bodies,
// OTPs or query strings (which can carry search terms or email addresses).
func (s *Server) accessLogMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		dur := time.Since(start)
		status := c.Writer.Status()
		attrs := make([]any, 0, 16)
		// trace_id equals the request id: AI runs persist this same value as
		// run.trace_id, so access logs and run traces can be joined.
		attrs = append(attrs,
			"request_id", RequestID(c),
			"trace_id", RequestID(c),
			"method", c.Request.Method,
			"path", c.Request.URL.Path,
			"status", status,
			"duration_ms", float64(dur.Microseconds())/1000.0,
		)
		if route := c.FullPath(); route != "" && route != c.Request.URL.Path {
			attrs = append(attrs, "route", route)
		}
		if info, ok := CurrentAuth(c); ok {
			attrs = append(attrs, "user_id", info.UserID, "space_id", info.SpaceID)
		}
		switch {
		case status >= 500:
			s.logger.Error("http_request", attrs...)
		case status >= 400:
			s.logger.Warn("http_request", attrs...)
		default:
			s.logger.Info("http_request", attrs...)
		}
	}
}

// metricsMiddleware records HTTP count and latency with low-cardinality
// labels: method, gin route template (or "unmatched") and status. Raw paths
// and user/space ids are never labels.
func (s *Server) metricsMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		route := c.FullPath()
		if route == "" {
			route = "unmatched"
		}
		method := c.Request.Method
		status := strconv.Itoa(c.Writer.Status())
		observability.HTTPRequestsTotal.WithLabelValues(method, route, status).Inc()
		observability.HTTPRequestDuration.WithLabelValues(method, route, status).Observe(time.Since(start).Seconds())
	}
}

// recoveryMiddleware converts a panic into the standard 500 envelope without
// leaking the stack or panic value to the client. The stack is logged.
func (s *Server) recoveryMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if rec := recover(); rec != nil {
				s.logger.Error("panic recovered",
					"request_id", RequestID(c),
					"method", c.Request.Method,
					"path", c.Request.URL.Path,
					"panic", fmt.Sprint(rec),
					"stack", string(debug.Stack()),
				)
				if !c.Writer.Written() {
					WriteError(c, Internal(fmt.Errorf("panic: %v", rec)))
				}
				c.Abort()
			}
		}()
		c.Next()
	}
}

// cacheControlMiddleware marks API responses as non-cacheable so user-scoped
// data is never stored by browsers or intermediary caches.
func (s *Server) cacheControlMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/api/") {
			c.Writer.Header().Set("Cache-Control", "no-store")
		}
		c.Next()
	}
}

// corsMiddleware adds credentialed CORS headers for allowed origins and
// answers preflights. Disallowed preflights get a 403 envelope and no CORS
// headers. Non-preflight responses from disallowed origins simply omit the
// CORS headers (browsers block reading them); unsafe methods are additionally
// rejected by originGuardMiddleware.
func (s *Server) corsMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		origin := c.GetHeader("Origin")
		if origin == "" {
			c.Next()
			return
		}
		// Responses vary on Origin whether or not this origin is allowed.
		c.Writer.Header().Add("Vary", "Origin")
		allowed := s.isAllowedOrigin(origin)
		if allowed {
			h := c.Writer.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Credentials", "true")
			h.Set("Access-Control-Expose-Headers", "X-Request-ID, Retry-After")
		}
		isPreflight := c.Request.Method == http.MethodOptions && c.GetHeader("Access-Control-Request-Method") != ""
		if isPreflight {
			if !allowed {
				WriteError(c, Forbidden("请求来源不被允许"))
				return
			}
			h := c.Writer.Header()
			h.Set("Access-Control-Allow-Methods", "GET, POST, PATCH, PUT, DELETE, OPTIONS")
			if reqHeaders := strings.TrimSpace(c.GetHeader("Access-Control-Request-Headers")); reqHeaders != "" {
				h.Set("Access-Control-Allow-Headers", reqHeaders)
				h.Add("Vary", "Access-Control-Request-Headers")
			} else {
				h.Set("Access-Control-Allow-Headers", "Content-Type, X-Request-ID, Accept, Origin")
			}
			h.Set("Access-Control-Max-Age", "600")
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

// originGuardMiddleware is the CSRF guard: unsafe methods that carry an Origin
// header must come from an allowed origin. Non-browser clients (no Origin)
// are allowed. Preflights are handled earlier by corsMiddleware.
func (s *Server) originGuardMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodPost, http.MethodPatch, http.MethodPut, http.MethodDelete:
			if origin := c.GetHeader("Origin"); origin != "" && !s.isAllowedOrigin(origin) {
				WriteError(c, Forbidden("请求来源不被允许"))
				return
			}
		}
		c.Next()
	}
}

// authMiddleware reads the dw_access cookie, validates the JWT and re-checks
// membership in the store, placing the CURRENT role and session id on the
// context. Missing/invalid/expired tokens and removed memberships are 401s.
func (s *Server) authMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		token, err := c.Cookie(accessCookieName)
		if err != nil || strings.TrimSpace(token) == "" {
			WriteError(c, Unauthorized(""))
			return
		}
		identity, aerr := s.auth.Authenticate(c.Request.Context(), token)
		if aerr != nil {
			writeServiceError(c, aerr)
			return
		}
		SetAuth(c, AuthInfo{
			UserID:    identity.UserID,
			Email:     identity.Email,
			SpaceID:   identity.SpaceID,
			Role:      identity.Role,
			SessionID: identity.SessionID,
		})
		c.Next()
	}
}
