package httpapi

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// Cookie names and paths from docs/API.md. The refresh cookie is scoped to
// /api/v1/auth so it is only sent to the auth endpoints that need it; the
// access cookie is sent to the whole site.
const (
	accessCookieName  = "dw_access"
	refreshCookieName = "dw_refresh"
	accessCookiePath  = "/"
	refreshCookiePath = "/api/v1/auth"
)

// defaultAccessTTL / defaultRefreshTTL mirror config's defaults for manually
// constructed configs. auth.Service applies the same fallbacks.
const (
	defaultAccessTTL  = 15 * time.Minute
	defaultRefreshTTL = 30 * 24 * time.Hour
)

func (s *Server) accessTTL() time.Duration {
	if s.cfg.Auth.AccessTTL > 0 {
		return s.cfg.Auth.AccessTTL
	}
	return defaultAccessTTL
}

func (s *Server) refreshTTL() time.Duration {
	if s.cfg.Auth.RefreshTTL > 0 {
		return s.cfg.Auth.RefreshTTL
	}
	return defaultRefreshTTL
}

// setAuthCookie writes an HttpOnly, SameSite=Lax cookie with Secure taken from
// COOKIE_SECURE and a Max-Age matching the token/session TTL.
func (s *Server) setAuthCookie(c *gin.Context, name, value, path string, ttl time.Duration) {
	cookie := &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     path,
		MaxAge:   int(ttl.Seconds()),
		Expires:  time.Now().Add(ttl),
		HttpOnly: true,
		Secure:   s.cfg.Auth.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	}
	http.SetCookie(c.Writer, cookie)
}

// clearAuthCookie expires a cookie immediately.
func (s *Server) clearAuthCookie(c *gin.Context, name, path string) {
	cookie := &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     path,
		MaxAge:   -1,
		Expires:  time.Unix(1, 0).UTC(),
		HttpOnly: true,
		Secure:   s.cfg.Auth.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	}
	http.SetCookie(c.Writer, cookie)
}

func (s *Server) setAccessCookie(c *gin.Context, token string) {
	s.setAuthCookie(c, accessCookieName, token, accessCookiePath, s.accessTTL())
}

func (s *Server) setRefreshCookie(c *gin.Context, token string) {
	s.setAuthCookie(c, refreshCookieName, token, refreshCookiePath, s.refreshTTL())
}

// clearAuthCookies removes both cookies (logout and failed refresh).
func (s *Server) clearAuthCookies(c *gin.Context) {
	s.clearAuthCookie(c, accessCookieName, accessCookiePath)
	s.clearAuthCookie(c, refreshCookieName, refreshCookiePath)
}
