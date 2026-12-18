package httpapi

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"deepwrite/api/internal/config"
	"deepwrite/api/internal/service/auth"
)

// metaProviders mirrors the /meta providers object.
type metaProviders struct {
	LLM    string `json:"llm"`
	Embed  string `json:"embed"`
	Search string `json:"search"`
}

type metaFeatures struct {
	Streaming bool `json:"streaming"`
	RAG       bool `json:"rag"`
	WebSearch bool `json:"web_search"`
	Workflows bool `json:"workflows"`
}

// metaLimits exposes the plan limits the UI needs to render quota hints and
// disable actions before they fail.
type metaLimits struct {
	MonthlyTokens         int   `json:"monthly_tokens"`
	Documents             int   `json:"documents"`
	KnowledgeBases        int   `json:"knowledge_bases"`
	SourcesPerKB          int   `json:"sources_per_kb"`
	UploadBytes           int64 `json:"upload_bytes"`
	ConcurrentGenerations int   `json:"concurrent_generations"`
	AIRatePerMinute       int   `json:"ai_rate_per_minute"`
	Spaces                int   `json:"spaces"`
}

type metaResponse struct {
	Name        string        `json:"name"`
	Version     string        `json:"version"`
	Environment string        `json:"environment"`
	DemoMode    bool          `json:"demo_mode"`
	Providers   metaProviders `json:"providers"`
	Features    metaFeatures  `json:"features"`
	Limits      metaLimits    `json:"limits"`
}

// handleMeta serves GET /meta (public): deployment identity, providers, feature
// flags, demo-mode labelling and plan limits.
func (s *Server) handleMeta(c *gin.Context) {
	env := s.cfg.App.Env
	if env == "" {
		env = config.EnvDevelopment
	}
	version := s.cfg.App.Version
	if version == "" {
		version = "0.1.0"
	}
	JSON(c, http.StatusOK, metaResponse{
		Name:        "DeepWrite",
		Version:     version,
		Environment: env,
		DemoMode:    s.cfg.DemoMode(),
		Providers: metaProviders{
			LLM:    s.cfg.LLM.Provider,
			Embed:  s.cfg.Embed.Provider,
			Search: s.cfg.Search.Provider,
		},
		Features: metaFeatures{
			Streaming: true,
			RAG:       true,
			WebSearch: true,
			Workflows: false,
		},
		Limits: metaLimits{
			MonthlyTokens:         s.cfg.Quota.MonthlyTokens,
			Documents:             s.cfg.Quota.MaxDocuments,
			KnowledgeBases:        s.cfg.Quota.MaxKnowledgeBases,
			SourcesPerKB:          s.cfg.Quota.MaxSourcesPerKB,
			UploadBytes:           s.cfg.Quota.MaxUploadBytes,
			ConcurrentGenerations: s.cfg.Quota.MaxConcurrentRuns,
			AIRatePerMinute:       s.cfg.Quota.AIRatePerMinute,
			Spaces:                maxSpacesPerUser,
		},
	})
}

// authBodyLimit bounds the small JSON bodies on auth endpoints. OTP emails and
// codes never approach this; it stops oversized-body abuse early.
const authBodyLimit = 16 << 10

type otpRequestBody struct {
	Email string `json:"email"`
}

// handleOTPRequest serves POST /auth/otp/request. The response is identical
// for registered and unregistered emails; dev_code appears only when
// OTP_DEV_MODE is enabled.
func (s *Server) handleOTPRequest(c *gin.Context) {
	var req otpRequestBody
	if !DecodeJSONLimit(c, &req, authBodyLimit) {
		return
	}
	result, err := s.auth.RequestOTP(c.Request.Context(), auth.RequestOTPInput{
		Email: req.Email,
		IP:    c.ClientIP(),
	})
	if err != nil {
		writeServiceError(c, err)
		return
	}
	JSON(c, http.StatusOK, result)
}

type otpVerifyBody struct {
	Email string `json:"email"`
	Code  string `json:"code"`
	Name  string `json:"name"`
}

// handleOTPVerify serves POST /auth/otp/verify: validates the code, creates
// the account + personal space on first login, starts a session and sets both
// auth cookies. Tokens never appear in the JSON body.
func (s *Server) handleOTPVerify(c *gin.Context) {
	var req otpVerifyBody
	if !DecodeJSONLimit(c, &req, authBodyLimit) {
		return
	}
	result, err := s.auth.VerifyOTP(c.Request.Context(), auth.VerifyOTPInput{
		Email:     req.Email,
		Code:      req.Code,
		Name:      req.Name,
		UserAgent: c.Request.UserAgent(),
		IP:        c.ClientIP(),
	})
	if err != nil {
		writeServiceError(c, err)
		return
	}
	s.setAccessCookie(c, result.AccessToken)
	s.setRefreshCookie(c, result.RefreshToken)
	JSON(c, http.StatusOK, result.Payload)
}

// clearOnUnauthorized clears both cookies for 401s from refresh/logout flows
// so a dead session cannot keep being replayed by the browser.
func (s *Server) clearOnUnauthorized(c *gin.Context, err error) {
	var ae *auth.Error
	if errors.As(err, &ae) && ae.Status == http.StatusUnauthorized {
		s.clearAuthCookies(c)
	}
}

// handleRefresh serves POST /auth/refresh (refresh cookie only, no body):
// rotates the refresh token, re-issues the access token for the session's
// active space (falling back to personal) and sets both cookies. Any 401
// clears the cookies.
func (s *Server) handleRefresh(c *gin.Context) {
	refresh, _ := c.Cookie(refreshCookieName)
	result, err := s.auth.Refresh(c.Request.Context(), refresh, c.Request.UserAgent(), c.ClientIP())
	if err != nil {
		s.clearOnUnauthorized(c, err)
		writeServiceError(c, err)
		return
	}
	s.setAccessCookie(c, result.AccessToken)
	s.setRefreshCookie(c, result.RefreshToken)
	JSON(c, http.StatusOK, result.Payload)
}

// handleLogout serves POST /auth/logout. It is idempotent and public: it
// revokes the session behind the refresh cookie (and the access cookie's
// session when it differs), always clears both cookies and returns ok.
func (s *Server) handleLogout(c *gin.Context) {
	refresh, _ := c.Cookie(refreshCookieName)
	access, _ := c.Cookie(accessCookieName)
	accessSessionID := s.auth.SessionIDFromAccessToken(access)
	if err := s.auth.Logout(c.Request.Context(), refresh, accessSessionID); err != nil {
		// Logout stays best-effort from the client's point of view: cookies are
		// cleared and the call reports ok, but the failure is logged.
		s.logger.Warn("logout: session revocation incomplete",
			"request_id", RequestID(c),
			"error", err,
		)
	}
	s.clearAuthCookies(c)
	JSON(c, http.StatusOK, gin.H{"ok": true})
}

// handleMe serves GET /auth/me for the current session.
func (s *Server) handleMe(c *gin.Context) {
	info, ok := MustAuth(c)
	if !ok {
		return
	}
	payload, err := s.auth.Me(c.Request.Context(), info.UserID, info.SpaceID)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	JSON(c, http.StatusOK, payload)
}

type updateMeBody struct {
	Name string `json:"name"`
}

// handleUpdateMe serves PATCH /auth/me: updates the display name (1–80 chars).
func (s *Server) handleUpdateMe(c *gin.Context) {
	info, ok := MustAuth(c)
	if !ok {
		return
	}
	var req updateMeBody
	if !DecodeJSONLimit(c, &req, authBodyLimit) {
		return
	}
	user, err := s.auth.UpdateName(c.Request.Context(), info.UserID, req.Name)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	JSON(c, http.StatusOK, user)
}

type switchSpaceBody struct {
	SpaceID string `json:"space_id"`
}

// handleSwitchSpace serves POST /auth/switch-space. It updates the active
// space on the current session, issues a new access cookie and returns the
// new AuthPayload; the refresh token is untouched. When the browser holds a
// valid refresh session (the normal case), that session is targeted, so a
// stale access token from just before a rotation cannot desynchronise them.
func (s *Server) handleSwitchSpace(c *gin.Context) {
	info, ok := MustAuth(c)
	if !ok {
		return
	}
	var req switchSpaceBody
	if !DecodeJSONLimit(c, &req, authBodyLimit) {
		return
	}
	sessionID := info.SessionID
	if refresh, cerr := c.Cookie(refreshCookieName); cerr == nil && refresh != "" {
		if sid, uid := s.auth.ActiveSession(c.Request.Context(), refresh); sid != "" && uid == info.UserID {
			sessionID = sid
		}
	}
	result, err := s.auth.SwitchSpace(c.Request.Context(), sessionID, info.UserID, req.SpaceID)
	if err != nil {
		writeServiceError(c, err)
		return
	}
	s.setAccessCookie(c, result.AccessToken)
	JSON(c, http.StatusOK, result.Payload)
}
