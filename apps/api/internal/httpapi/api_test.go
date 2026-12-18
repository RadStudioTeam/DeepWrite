package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"deepwrite/api/internal/config"
	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/service/auth"
)

// ---------------------------------------------------------------------------
// ops endpoints + /meta
// ---------------------------------------------------------------------------

func TestHealthReadyMetricsMeta(t *testing.T) {
	h := newHarness(t)
	c := h.rawClient()

	// /healthz is the bare liveness payload (no envelope).
	res := c.get("/healthz").expectStatus(t, http.StatusOK)
	var health map[string]any
	if err := json.Unmarshal(res.Raw, &health); err != nil {
		t.Fatalf("healthz json: %v (%s)", err, res.Raw)
	}
	if health["status"] != "ok" || health["version"] != "0.1.0" {
		t.Fatalf("healthz = %v", health)
	}

	// /readyz checks store + cache and reports "ready".
	res = c.get("/readyz").expectStatus(t, http.StatusOK)
	var ready struct {
		Status string            `json:"status"`
		Checks map[string]string `json:"checks"`
	}
	if err := json.Unmarshal(res.Raw, &ready); err != nil {
		t.Fatalf("readyz json: %v (%s)", err, res.Raw)
	}
	if ready.Status != "ready" || ready.Checks["store"] != "ok" || ready.Checks["cache"] != "ok" {
		t.Fatalf("readyz = %+v", ready)
	}

	// /meta (public, /api/v1 prefix, envelope).
	res = c.get("/api/v1/meta").expectStatus(t, http.StatusOK)
	var meta struct {
		Name        string `json:"name"`
		Version     string `json:"version"`
		Environment string `json:"environment"`
		DemoMode    bool   `json:"demo_mode"`
		Providers   struct {
			LLM    string `json:"llm"`
			Embed  string `json:"embed"`
			Search string `json:"search"`
		} `json:"providers"`
		Features struct {
			Streaming bool `json:"streaming"`
			RAG       bool `json:"rag"`
			WebSearch bool `json:"web_search"`
			Workflows bool `json:"workflows"`
		} `json:"features"`
		Limits struct {
			MonthlyTokens         int   `json:"monthly_tokens"`
			Documents             int   `json:"documents"`
			KnowledgeBases        int   `json:"knowledge_bases"`
			SourcesPerKB          int   `json:"sources_per_kb"`
			UploadBytes           int64 `json:"upload_bytes"`
			ConcurrentGenerations int   `json:"concurrent_generations"`
			Spaces                int   `json:"spaces"`
		} `json:"limits"`
	}
	res.decode(t, &meta)
	if meta.Name != "DeepWrite" || meta.Version != "0.1.0" || meta.Environment != "test" {
		t.Fatalf("meta identity = %+v", meta)
	}
	if !meta.DemoMode {
		t.Fatalf("demo_mode should be true for mock/hash providers")
	}
	if meta.Providers.LLM != "mock" || meta.Providers.Embed != "hash" || meta.Providers.Search != "mock" {
		t.Fatalf("meta providers = %+v", meta.Providers)
	}
	if !meta.Features.Streaming || !meta.Features.RAG || !meta.Features.WebSearch || meta.Features.Workflows {
		t.Fatalf("meta features = %+v", meta.Features)
	}
	if meta.Limits.MonthlyTokens != 100000 || meta.Limits.Documents != 100 || meta.Limits.KnowledgeBases != 5 ||
		meta.Limits.SourcesPerKB != 50 || meta.Limits.UploadBytes != 20*1024*1024 ||
		meta.Limits.ConcurrentGenerations != 2 || meta.Limits.Spaces != 20 {
		t.Fatalf("meta limits = %+v", meta.Limits)
	}
	if got := res.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control on /api response = %q, want no-store", got)
	}

	// /metrics serves the default registry, including our HTTP counters.
	res = c.get("/metrics").expectStatus(t, http.StatusOK)
	body := string(res.Raw)
	for _, want := range []string{
		"deepwrite_http_requests_total",
		"deepwrite_http_request_duration_seconds",
		"deepwrite_auth_otp_events_total",
		"deepwrite_auth_refresh_events_total",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("/metrics missing %q", want)
		}
	}
	if strings.Contains(body, "req_") {
		t.Fatalf("/metrics must not contain request ids")
	}

	// Readiness reflects a failing cache: 503 not_ready, no raw error leaked.
	if err := h.cache.Close(); err != nil {
		t.Fatalf("close cache: %v", err)
	}
	res = c.get("/readyz")
	res.expectStatus(t, http.StatusServiceUnavailable)
	var notReady struct {
		Status string            `json:"status"`
		Checks map[string]string `json:"checks"`
	}
	if err := json.Unmarshal(res.Raw, &notReady); err != nil {
		t.Fatalf("not_ready json: %v (%s)", err, res.Raw)
	}
	if notReady.Status != "not_ready" || notReady.Checks["store"] != "ok" || notReady.Checks["cache"] != "unavailable" {
		t.Fatalf("readyz with closed cache = %+v", notReady)
	}
	if strings.Contains(string(res.Raw), "closed") {
		t.Fatalf("readyz leaked the cache error: %s", res.Raw)
	}
}

// ---------------------------------------------------------------------------
// OTP login, cookies, me, single-use
// ---------------------------------------------------------------------------

func TestOTPVerifySetsCookiesAndIsSingleUse(t *testing.T) {
	h := newHarness(t)
	c := h.newClient()
	email := "Teacher@University.EDU" // mixed case: normalized to lower case
	code := h.requestOTP(c, email)

	// Wrong code: invalid_otp, no cookies.
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	res := c.post("/api/v1/auth/otp/verify", map[string]string{"email": email, "code": wrong})
	res.expectError(t, http.StatusBadRequest, "invalid_otp")
	if len(res.Cookies) != 0 {
		t.Fatalf("failed verify must not set cookies: %v", res.Cookies)
	}

	res = c.post("/api/v1/auth/otp/verify", map[string]string{"email": email, "code": code, "name": "老师"})
	res.expectStatus(t, http.StatusOK)

	// Cookie semantics from docs/API.md.
	access := cookieNamed(res.Cookies, "dw_access")
	refresh := cookieNamed(res.Cookies, "dw_refresh")
	if access == nil || refresh == nil {
		t.Fatalf("verify must set both cookies, got %v", res.Cookies)
	}
	if access.Path != "/" || access.HttpOnly != true || access.Secure != false || access.SameSite != http.SameSiteLaxMode {
		t.Fatalf("dw_access attributes = %+v", access)
	}
	if access.MaxAge != 900 {
		t.Fatalf("dw_access MaxAge = %d, want 900", access.MaxAge)
	}
	if refresh.Path != "/api/v1/auth" || refresh.HttpOnly != true || refresh.Secure != false || refresh.SameSite != http.SameSiteLaxMode {
		t.Fatalf("dw_refresh attributes = %+v", refresh)
	}
	if refresh.MaxAge != 30*24*3600 {
		t.Fatalf("dw_refresh MaxAge = %d, want 2592000", refresh.MaxAge)
	}
	if access.Value == "" || refresh.Value == "" || access.Value == refresh.Value {
		t.Fatalf("tokens must be distinct and non-empty")
	}

	// Body: AuthPayload, no tokens, no OTP.
	var payload mePayload
	res.decode(t, &payload)
	if payload.User.Email != "teacher@university.edu" {
		t.Fatalf("email = %q, want lower-cased", payload.User.Email)
	}
	if payload.User.Name != "老师" {
		t.Fatalf("name = %q, want 老师", payload.User.Name)
	}
	if len(payload.Spaces) != 1 {
		t.Fatalf("spaces = %+v, want exactly the personal space", payload.Spaces)
	}
	ps := payload.Spaces[0]
	if ps.Kind != domain.SpaceKindPersonal || ps.Role != domain.RoleOwner || ps.Plan != domain.PlanFree {
		t.Fatalf("personal space = %+v", ps)
	}
	if ps.Name != "老师的个人空间" {
		t.Fatalf("personal space name = %q, want 老师的个人空间", ps.Name)
	}
	if payload.ActiveSpaceID != ps.ID {
		t.Fatalf("active_space_id = %q, want personal space %q", payload.ActiveSpaceID, ps.ID)
	}
	if payload.User.ID == "" || payload.User.CreatedAt.IsZero() {
		t.Fatalf("user is incomplete: %+v", payload.User)
	}
	for _, secret := range []string{access.Value, refresh.Value, code, "dw_access", "dw_refresh", "access_token", "refresh_token"} {
		if strings.Contains(string(res.Raw), secret) {
			t.Fatalf("verify response body must not contain %q: %s", secret, res.Raw)
		}
	}

	// GET /auth/me uses the cookies from the jar.
	me := h.me(c)
	if me.User.ID != payload.User.ID || me.ActiveSpaceID != ps.ID || len(me.Spaces) != 1 {
		t.Fatalf("me = %+v", me)
	}

	// Single use: replaying the code fails.
	res = h.rawClient().post("/api/v1/auth/otp/verify", map[string]string{"email": email, "code": code})
	res.expectError(t, http.StatusBadRequest, "invalid_otp")

	// PATCH /auth/me updates the display name.
	res = c.patch("/api/v1/auth/me", map[string]string{"name": "王老师"})
	res.expectStatus(t, http.StatusOK)
	var user domain.User
	res.decode(t, &user)
	if user.Name != "王老师" || user.Email != "teacher@university.edu" {
		t.Fatalf("patched user = %+v", user)
	}
	if got := h.me(c).User.Name; got != "王老师" {
		t.Fatalf("me name after patch = %q", got)
	}

	// Name validation: empty, too long, control characters.
	c.patch("/api/v1/auth/me", map[string]string{"name": "   "}).expectError(t, http.StatusBadRequest, "validation_error")
	c.patch("/api/v1/auth/me", map[string]string{"name": strings.Repeat("长", 81)}).expectError(t, http.StatusBadRequest, "validation_error")
	c.patch("/api/v1/auth/me", map[string]string{"name": "a\nb"}).expectError(t, http.StatusBadRequest, "validation_error")
}

// TestCookieSecureFlag verifies COOKIE_SECURE is reflected on both cookies.
func TestCookieSecureFlag(t *testing.T) {
	h := newHarness(t, withConfig(func(cfg *config.Config) { cfg.Auth.CookieSecure = true }))
	c := h.newClient()
	code := h.requestOTP(c, "secure@university.edu")
	res := c.post("/api/v1/auth/otp/verify", map[string]string{"email": "secure@university.edu", "code": code}).expectStatus(t, http.StatusOK)
	for _, name := range []string{"dw_access", "dw_refresh"} {
		ck := cookieNamed(res.Cookies, name)
		if ck == nil || !ck.Secure || !ck.HttpOnly {
			t.Fatalf("%s must be Secure and HttpOnly when COOKIE_SECURE=true: %+v", name, ck)
		}
	}
}

// TestDefaultNameIsEmailLocalPart covers the default display name and personal
// space naming on first login, and that a returning login keeps the name.
func TestDefaultNameIsEmailLocalPart(t *testing.T) {
	h := newHarness(t)
	c, p := h.login("zhangsan@university.edu", "")
	if p.User.Name != "zhangsan" {
		t.Fatalf("default name = %q, want zhangsan", p.User.Name)
	}
	ps := personalSpace(t, p)
	if ps.Name != "zhangsan的个人空间" {
		t.Fatalf("personal space name = %q", ps.Name)
	}

	// Returning login on a fresh server instance (fresh cache => no cooldown)
	// with a different name: the account is reused and the name is NOT changed.
	h2 := newHarness(t, withStore(h.store))
	c2, p2 := h2.login("zhangsan@university.edu", "张三")
	if p2.User.ID != p.User.ID {
		t.Fatalf("returning login created a new user: %q vs %q", p2.User.ID, p.User.ID)
	}
	if p2.User.Name != "zhangsan" {
		t.Fatalf("returning login changed name to %q, want existing zhangsan", p2.User.Name)
	}
	if len(p2.Spaces) != 1 || p2.ActiveSpaceID != p.ActiveSpaceID {
		t.Fatalf("returning login payload = %+v", p2)
	}
	// Audit: two auth.login entries, no OTP code in the audit data.
	res := c2.get("/api/v1/audit-logs").expectStatus(t, http.StatusOK)
	if strings.Contains(string(res.Raw), "code") {
		t.Fatalf("audit logs must not contain OTP/code fields: %s", res.Raw)
	}
	_ = c
}

// TestOTPDevModeOffAndMailFailure covers the non-dev flow and the documented
// 503 mail_unavailable rollback (code + cooldown deleted, so retry is immediate).
func TestOTPDevModeOffAndMailFailure(t *testing.T) {
	h := newHarness(t, withConfig(func(cfg *config.Config) { cfg.Auth.OTPDevMode = false }))
	h.mail.name = "smtp" // a real driver: failures are surfaced
	h.mail.setFail(errors.New("smtp: connection refused"))
	c := h.rawClient()
	email := "mailfail@university.edu"

	res := c.post("/api/v1/auth/otp/request", map[string]string{"email": email})
	body := res.expectError(t, http.StatusServiceUnavailable, "mail_unavailable")
	if body.Message == "" {
		t.Fatalf("mail_unavailable must carry a clear message")
	}
	if got := res.Header.Get("Retry-After"); got == "" {
		t.Fatalf("503 mail_unavailable should set Retry-After")
	}
	if strings.Contains(string(res.Raw), "dev_code") || len(res.Data) != 0 {
		t.Fatalf("failed request must not return data/dev_code: %s", res.Raw)
	}

	// Mail is healthy again: no cooldown/code may remain, so an immediate retry works.
	h.mail.setFail(nil)
	res = c.post("/api/v1/auth/otp/request", map[string]string{"email": email}).expectStatus(t, http.StatusOK)
	var out map[string]any
	res.decode(t, &out)
	if _, has := out["dev_code"]; has {
		t.Fatalf("dev_code must be absent when OTP_DEV_MODE=false: %s", res.Raw)
	}
	if out["message"] == "" {
		t.Fatalf("missing message: %s", res.Raw)
	}
	msg, ok := h.mail.last()
	if !ok {
		t.Fatalf("email was not sent")
	}
	if !strings.Contains(msg.Text, "DeepWrite") || !strings.Contains(msg.Text, "10 分钟") || !strings.Contains(msg.Text, "请勿转发") {
		t.Fatalf("OTP email text is missing required Chinese content: %s", msg.Text)
	}
	if msg.HTML == "" || !strings.Contains(msg.HTML, "DeepWrite") || !strings.Contains(msg.HTML, "请勿转发") {
		t.Fatalf("OTP email HTML is incomplete")
	}
	code := sixDigitRe.FindString(msg.Text)
	if code == "" {
		t.Fatalf("no 6-digit code found in email text: %s", msg.Text)
	}
	// The code from the email works.
	verify := h.newClient().post("/api/v1/auth/otp/verify", map[string]string{"email": email, "code": code})
	verify.expectStatus(t, http.StatusOK)
}

var sixDigitRe = regexp.MustCompile(`\b[0-9]{6}\b`)

// TestMailFailureForLogDriverIsIgnored: the development log driver never
// produces a 503; the code is stored and usable even if logging fails.
func TestMailFailureForLogDriverIsIgnored(t *testing.T) {
	h := newHarness(t)
	h.mail.name = "log"
	h.mail.setFail(errors.New("log sink unavailable"))
	c := h.newClient()
	code := h.requestOTP(c, "devlog@university.edu")
	if len(code) != 6 {
		t.Fatalf("dev_code = %q, want 6 digits", code)
	}
	verify := c.post("/api/v1/auth/otp/verify", map[string]string{"email": "devlog@university.edu", "code": code})
	verify.expectStatus(t, http.StatusOK)
}

// ---------------------------------------------------------------------------
// refresh rotation, replay rejection, logout
// ---------------------------------------------------------------------------

func TestRefreshRotationReplayAndLogout(t *testing.T) {
	h := newHarness(t)
	c, p := h.login("rotate@university.edu", "轮换")
	ps := personalSpace(t, p)

	access1 := c.cookie("/", "dw_access")
	refresh1 := c.cookie("/api/v1/auth/refresh", "dw_refresh")
	if access1 == "" || refresh1 == "" {
		t.Fatalf("login did not store cookies in the jar")
	}
	raw := h.rawClient()

	// Refresh rotates both tokens and keeps the personal active space.
	res := c.post("/api/v1/auth/refresh", nil).expectStatus(t, http.StatusOK)
	var p2 mePayload
	res.decode(t, &p2)
	if p2.User.ID != p.User.ID || p2.ActiveSpaceID != ps.ID {
		t.Fatalf("refresh payload = %+v", p2)
	}
	access2 := c.cookie("/", "dw_access")
	refresh2 := c.cookie("/api/v1/auth/refresh", "dw_refresh")
	if refresh2 == "" || refresh2 == refresh1 {
		t.Fatalf("refresh token did not rotate")
	}
	if access2 == "" || access2 == access1 {
		t.Fatalf("access token did not rotate")
	}
	for _, ck := range res.Cookies {
		if ck.Name == "dw_refresh" && ck.MaxAge != 30*24*3600 {
			t.Fatalf("rotated refresh MaxAge = %d", ck.MaxAge)
		}
	}

	// The old access token dies immediately when the session is rotated: even
	// though its JWT has not expired, its jti now points at a revoked session.
	res = raw.get("/api/v1/auth/me", func(req *http.Request) {
		req.Header.Set("Cookie", "dw_access="+access1)
	})
	res.expectError(t, http.StatusUnauthorized, "unauthenticated")

	// Replaying the old refresh token is rejected with 401 and clears cookies.
	res = raw.post("/api/v1/auth/refresh", nil, func(req *http.Request) {
		req.Header.Set("Cookie", "dw_refresh="+refresh1)
	})
	res.expectError(t, http.StatusUnauthorized, "unauthenticated")
	for _, name := range []string{"dw_access", "dw_refresh"} {
		ck := cookieNamed(res.Cookies, name)
		if ck == nil || ck.MaxAge >= 0 || ck.Value != "" {
			t.Fatalf("401 refresh must clear %s, got %+v", name, ck)
		}
	}
	if ck := cookieNamed(res.Cookies, "dw_refresh"); ck.Path != "/api/v1/auth" {
		t.Fatalf("cleared refresh cookie path = %q", ck.Path)
	}
	if ck := cookieNamed(res.Cookies, "dw_access"); ck.Path != "/" {
		t.Fatalf("cleared access cookie path = %q", ck.Path)
	}

	// The legitimate new session survived the replay attempt.
	if got := c.cookie("/api/v1/auth/refresh", "dw_refresh"); got != refresh2 {
		t.Fatalf("replay attempt changed the live refresh cookie")
	}
	h.me(c)
	res = c.post("/api/v1/auth/refresh", nil).expectStatus(t, http.StatusOK)
	refresh3 := c.cookie("/api/v1/auth/refresh", "dw_refresh")
	if refresh3 == "" || refresh3 == refresh2 {
		t.Fatalf("second rotation failed")
	}

	// Missing, garbage and tampered refresh tokens are 401 + cookie clear.
	for _, tc := range []struct {
		name   string
		cookie string
	}{
		{"missing", ""},
		{"garbage", "dw_refresh=not-a-real-token"},
		{"tampered", "dw_refresh=" + refresh3 + "x"},
	} {
		res = raw.post("/api/v1/auth/refresh", nil, func(req *http.Request) {
			if tc.cookie != "" {
				req.Header.Set("Cookie", tc.cookie)
			}
		})
		res.expectError(t, http.StatusUnauthorized, "unauthenticated")
		if cookieNamed(res.Cookies, "dw_refresh") == nil {
			t.Fatalf("%s: 401 refresh must send clearing Set-Cookie", tc.name)
		}
	}

	// Session still valid after those rejected attempts.
	h.me(c)

	// Logout revokes the session, clears both cookies and is idempotent.
	liveRefresh := c.cookie("/api/v1/auth/refresh", "dw_refresh")
	liveAccess := c.cookie("/", "dw_access")
	if liveRefresh == "" || liveAccess == "" {
		t.Fatalf("session cookies missing before logout")
	}
	res = c.post("/api/v1/auth/logout", nil).expectStatus(t, http.StatusOK)
	var ok struct {
		OK bool `json:"ok"`
	}
	res.decode(t, &ok)
	if !ok.OK {
		t.Fatalf("logout data = %s", res.Raw)
	}
	for _, name := range []string{"dw_access", "dw_refresh"} {
		if ck := cookieNamed(res.Cookies, name); ck == nil || ck.MaxAge >= 0 {
			t.Fatalf("logout must clear %s, got %+v", name, ck)
		}
	}
	c.get("/api/v1/auth/me").expectError(t, http.StatusUnauthorized, "unauthenticated")
	c.post("/api/v1/auth/refresh", nil).expectError(t, http.StatusUnauthorized, "unauthenticated")

	// A client that keeps the old access cookie (e.g. a curl jar that ignores
	// the clearing Set-Cookie) must still be rejected: /auth/me is 401 because
	// the session behind the JWT's jti is revoked.
	res = raw.get("/api/v1/auth/me", func(req *http.Request) {
		req.Header.Set("Cookie", "dw_access="+liveAccess)
	})
	res.expectError(t, http.StatusUnauthorized, "unauthenticated")

	// The refresh token captured before logout is dead too.
	res = raw.post("/api/v1/auth/refresh", nil, func(req *http.Request) {
		req.Header.Set("Cookie", "dw_refresh="+liveRefresh)
	})
	res.expectError(t, http.StatusUnauthorized, "unauthenticated")

	// Already logged out / no cookies: still ok.
	res = raw.post("/api/v1/auth/logout", nil).expectStatus(t, http.StatusOK)
	if !strings.Contains(string(res.Raw), `"ok":true`) {
		t.Fatalf("logout without cookies = %s", res.Raw)
	}
	res = raw.post("/api/v1/auth/logout", nil, func(req *http.Request) {
		req.Header.Set("Cookie", "dw_refresh=stale; dw_access=stale")
	}).expectStatus(t, http.StatusOK)
	if !strings.Contains(string(res.Raw), `"ok":true`) {
		t.Fatalf("logout with stale cookies = %s", res.Raw)
	}
}

// ---------------------------------------------------------------------------
// request id + structured logs (no secrets)
// ---------------------------------------------------------------------------

var generatedRequestID = regexp.MustCompile(`^req_[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func TestRequestIDAndAccessLogs(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)

	h := newHarness(t)
	c := h.newClient()

	// Client-supplied id is sanitized and echoed, including in error bodies.
	res := c.get("/api/v1/meta", func(req *http.Request) { req.Header.Set("X-Request-ID", "trace-abc_123") })
	res.expectStatus(t, http.StatusOK)
	if got := res.Header.Get("X-Request-ID"); got != "trace-abc_123" {
		t.Fatalf("echoed request id = %q", got)
	}
	res = c.get("/api/v1/no-such-route", func(req *http.Request) { req.Header.Set("X-Request-ID", "trace-abc_123") })
	errBody := res.expectError(t, http.StatusNotFound, "not_found")
	if errBody.RequestID != "trace-abc_123" || res.Header.Get("X-Request-ID") != "trace-abc_123" {
		t.Fatalf("error request_id = %q, header = %q", errBody.RequestID, res.Header.Get("X-Request-ID"))
	}

	// Unsafe client ids are replaced, never reflected. (Newlines cannot be sent
	// by net/http at all, so that case is covered by the sanitizer unit check
	// below.)
	for _, bad := range []string{"bad id!", strings.Repeat("a", 200), "evil;drop"} {
		res = c.get("/api/v1/no-such-route", func(req *http.Request) { req.Header.Set("X-Request-ID", bad) })
		errBody = res.expectError(t, http.StatusNotFound, "not_found")
		got := res.Header.Get("X-Request-ID")
		if !generatedRequestID.MatchString(got) || errBody.RequestID != got {
			t.Fatalf("bad request id %q was not replaced: header=%q body=%q", bad, got, errBody.RequestID)
		}
	}

	// No header at all: generated req_<uuid>.
	res = c.get("/healthz")
	if got := res.Header.Get("X-Request-ID"); !generatedRequestID.MatchString(got) {
		t.Fatalf("generated request id = %q", got)
	}
	// The sanitizer rejects control characters and over-long ids.
	for _, bad := range []string{"x\ny", "a\rb", "tab\there", "with space", strings.Repeat("a", 129), "semi;colon"} {
		if got := sanitizeRequestID(bad); got != "" {
			t.Fatalf("sanitizeRequestID(%q) = %q, want empty", bad, got)
		}
	}
	for _, good := range []string{"req_abc-123", "trace.abc_XYZ", "A1"} {
		if got := sanitizeRequestID(good); got != good {
			t.Fatalf("sanitizeRequestID(%q) = %q, want unchanged", good, got)
		}
	}

	// Login + authenticated request: the access log carries identity but no
	// cookies, tokens, email or OTP.
	email := "logs@university.edu"
	client, p := h.login(email, "日志")
	otpEmail, _ := h.mail.last()
	code := sixDigitRe.FindString(otpEmail.Text)
	accessToken := client.cookie("/", "dw_access")
	refreshToken := client.cookie("/api/v1/auth/refresh", "dw_refresh")

	res = client.get("/api/v1/auth/me", func(req *http.Request) { req.Header.Set("X-Request-ID", "trace-auth-1") })
	res.expectStatus(t, http.StatusOK)

	// Parse the JSON log lines.
	type logLine struct {
		Msg        string  `json:"msg"`
		RequestID  string  `json:"request_id"`
		TraceID    string  `json:"trace_id"`
		Method     string  `json:"method"`
		Path       string  `json:"path"`
		Status     int     `json:"status"`
		DurationMS float64 `json:"duration_ms"`
		UserID     string  `json:"user_id"`
		SpaceID    string  `json:"space_id"`
	}
	var accessLog *logLine
	var verifyLog *logLine
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var parsed logLine
		if err := json.Unmarshal([]byte(line), &parsed); err != nil {
			t.Fatalf("log line is not JSON: %q (%v)", line, err)
		}
		if parsed.Msg != "http_request" {
			continue
		}
		if parsed.RequestID == "trace-auth-1" {
			l := parsed
			accessLog = &l
		}
		if parsed.Path == "/api/v1/auth/otp/verify" {
			l := parsed
			verifyLog = &l
		}
	}
	if accessLog == nil {
		t.Fatalf("no access log entry for trace-auth-1; logs: %s", buf.String())
	}
	if accessLog.Method != http.MethodGet || accessLog.Path != "/api/v1/auth/me" || accessLog.Status != 200 ||
		accessLog.DurationMS < 0 || accessLog.UserID != p.User.ID || accessLog.SpaceID != p.ActiveSpaceID {
		t.Fatalf("access log entry = %+v", *accessLog)
	}
	if accessLog.TraceID != "trace-auth-1" || accessLog.TraceID != accessLog.RequestID {
		t.Fatalf("trace_id = %q (request_id %q), want both trace-auth-1", accessLog.TraceID, accessLog.RequestID)
	}
	if verifyLog == nil || verifyLog.UserID != "" {
		t.Fatalf("verify request log should not have identity yet: %+v", verifyLog)
	}

	logs := buf.String()
	for _, secret := range []string{accessToken, refreshToken, code, email, "dw_access=", "dw_refresh=", "Cookie", "Authorization"} {
		if strings.Contains(logs, secret) {
			t.Fatalf("logs leaked %q", secret)
		}
	}

	// Metrics stay low-cardinality: route templates only, and never user ids,
	// emails, tokens or request ids.
	metricsRes := client.get("/metrics").expectStatus(t, http.StatusOK)
	metricsBody := string(metricsRes.Raw)
	if !strings.Contains(metricsBody, `route="/api/v1/auth/me"`) {
		t.Fatalf("/metrics is missing the auth/me route series")
	}
	for _, secret := range []string{p.User.ID, p.ActiveSpaceID, email, accessToken, refreshToken, "trace-auth-1"} {
		if strings.Contains(metricsBody, secret) {
			t.Fatalf("/metrics leaked high-cardinality value %q", secret)
		}
	}
}

// ---------------------------------------------------------------------------
// CORS + Origin/CSRF guard
// ---------------------------------------------------------------------------

func TestCORSAndOriginGuard(t *testing.T) {
	h := newHarness(t)
	raw := h.rawClient()

	// Preflight from an allowed origin.
	pre := func(origin, method string) *apiResponse {
		return raw.do(http.MethodOptions, "/api/v1/auth/otp/request", nil, func(req *http.Request) {
			req.Header.Set("Origin", origin)
			req.Header.Set("Access-Control-Request-Method", method)
			req.Header.Set("Access-Control-Request-Headers", "content-type,x-request-id,x-custom")
		})
	}
	res := pre("http://localhost:3000", "POST")
	res.expectStatus(t, http.StatusNoContent)
	hdr := res.Header
	if hdr.Get("Access-Control-Allow-Origin") != "http://localhost:3000" ||
		hdr.Get("Access-Control-Allow-Credentials") != "true" ||
		!strings.Contains(hdr.Get("Access-Control-Allow-Methods"), "POST") ||
		hdr.Get("Access-Control-Allow-Headers") != "content-type,x-request-id,x-custom" ||
		!strings.Contains(hdr.Get("Vary"), "Origin") {
		t.Fatalf("preflight headers = %v", hdr)
	}

	// Preflight from a disallowed origin: 403, no CORS grant.
	res = pre("http://evil.example", "POST")
	res.expectError(t, http.StatusForbidden, "forbidden")
	if res.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("disallowed preflight must not get ACAO")
	}

	// Simple request from an allowed origin gets ACAO + credentials + expose.
	res = raw.get("/api/v1/meta", func(req *http.Request) { req.Header.Set("Origin", "http://localhost:3000") })
	res.expectStatus(t, http.StatusOK)
	if res.Header.Get("Access-Control-Allow-Origin") != "http://localhost:3000" ||
		res.Header.Get("Access-Control-Allow-Credentials") != "true" ||
		!strings.Contains(res.Header.Get("Access-Control-Expose-Headers"), "X-Request-ID") {
		t.Fatalf("simple CORS headers = %v", res.Header)
	}

	// Simple request from a disallowed origin: no CORS grant (browser blocks).
	res = raw.get("/api/v1/meta", func(req *http.Request) { req.Header.Set("Origin", "http://evil.example") })
	res.expectStatus(t, http.StatusOK)
	if res.Header.Get("Access-Control-Allow-Origin") != "" || !strings.Contains(res.Header.Get("Vary"), "Origin") {
		t.Fatalf("disallowed simple request headers = %v", res.Header)
	}

	// Unsafe methods with Origin must come from an allowed origin.
	otpBody := map[string]string{"email": "csrf@university.edu"}
	for _, origin := range []string{"http://evil.example", "null", "http://localhost:3000.evil.example"} {
		res = raw.post("/api/v1/auth/otp/request", otpBody, func(req *http.Request) { req.Header.Set("Origin", origin) })
		res.expectError(t, http.StatusForbidden, "forbidden")
	}
	if h.mail.count() != 0 {
		t.Fatalf("CSRF-blocked requests must not send email")
	}

	// Non-browser clients (no Origin) are allowed.
	res = raw.post("/api/v1/auth/otp/request", otpBody).expectStatus(t, http.StatusOK)
	var out otpRequestData
	res.decode(t, &out)
	if len(out.DevCode) != 6 {
		t.Fatalf("no-Origin request should succeed in dev mode: %s", res.Raw)
	}

	// Allowed Origin is accepted on unsafe methods.
	res = raw.post("/api/v1/auth/otp/request", map[string]string{"email": "csrf2@university.edu"}, func(req *http.Request) {
		req.Header.Set("Origin", "http://localhost:3000")
	}).expectStatus(t, http.StatusOK)
	_ = res

	// Authenticated unsafe methods are guarded too.
	c, _ := h.login("csrf3@university.edu", "CSRF")
	c.patch("/api/v1/auth/me", map[string]string{"name": "黑客"}, func(req *http.Request) {
		req.Header.Set("Origin", "http://evil.example")
	}).expectError(t, http.StatusForbidden, "forbidden")
	if got := h.me(c).User.Name; got != "CSRF" {
		t.Fatalf("CSRF PATCH changed the name to %q", got)
	}
	c.patch("/api/v1/auth/me", map[string]string{"name": "安全"}, func(req *http.Request) {
		req.Header.Set("Origin", "http://localhost:3000")
	}).expectStatus(t, http.StatusOK)
	if got := h.me(c).User.Name; got != "安全" {
		t.Fatalf("allowed-origin PATCH did not apply, name = %q", got)
	}

	// APP_PUBLIC_URL's origin is allowed in addition to CORS_ALLOWED_ORIGINS.
	h2 := newHarness(t, withConfig(func(cfg *config.Config) {
		cfg.App.PublicURL = "https://deepwrite.example/app"
		cfg.HTTP.AllowedOrigins = []string{"http://localhost:3000"}
	}))
	raw2 := h2.rawClient()
	res = raw2.do(http.MethodOptions, "/api/v1/meta", nil, func(req *http.Request) {
		req.Header.Set("Origin", "https://deepwrite.example")
		req.Header.Set("Access-Control-Request-Method", "GET")
	})
	res.expectStatus(t, http.StatusNoContent)
	if res.Header.Get("Access-Control-Allow-Origin") != "https://deepwrite.example" {
		t.Fatalf("APP_PUBLIC_URL origin not allowed: %v", res.Header)
	}
	// A path prefix of the public URL is not an allowed origin.
	raw2.post("/api/v1/auth/logout", nil, func(req *http.Request) {
		req.Header.Set("Origin", "https://deepwrite.example/app")
	}).expectError(t, http.StatusForbidden, "forbidden")
}

// ---------------------------------------------------------------------------
// auth isolation, malformed input, tampered / expired tokens
// ---------------------------------------------------------------------------

func signAccessToken(t *testing.T, secret string, claims auth.Claims) string {
	t.Helper()
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
	if err != nil {
		t.Fatalf("sign test token: %v", err)
	}
	return signed
}

func testClaims(user domain.User, spaceID, role, sessionID string, expires time.Time) auth.Claims {
	now := time.Now().UTC()
	return auth.Claims{
		SpaceID: spaceID,
		Role:    role,
		Email:   user.Email,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    auth.Issuer,
			Subject:   user.ID,
			ExpiresAt: jwt.NewNumericDate(expires),
			IssuedAt:  jwt.NewNumericDate(now.Add(-time.Minute)),
			ID:        sessionID,
		},
	}
}

func TestUnauthenticatedAndMalformedRequests(t *testing.T) {
	h := newHarness(t)
	raw := h.rawClient()

	// Every protected endpoint requires a valid session.
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/auth/me"},
		{http.MethodPatch, "/api/v1/auth/me"},
		{http.MethodPost, "/api/v1/auth/switch-space"},
		{http.MethodPost, "/api/v1/spaces"},
		{http.MethodPatch, "/api/v1/spaces/abc"},
		{http.MethodGet, "/api/v1/spaces/abc/members"},
		{http.MethodPost, "/api/v1/spaces/abc/members"},
		{http.MethodPatch, "/api/v1/spaces/abc/members/def"},
		{http.MethodDelete, "/api/v1/spaces/abc/members/def"},
		{http.MethodGet, "/api/v1/runs"},
		{http.MethodGet, "/api/v1/runs/abc"},
		{http.MethodGet, "/api/v1/usage/summary"},
		{http.MethodGet, "/api/v1/overview"},
		{http.MethodGet, "/api/v1/audit-logs"},
	} {
		res := raw.do(tc.method, tc.path, nil)
		res.expectError(t, http.StatusUnauthorized, "unauthenticated")
	}

	// Unknown route and unsupported method -> JSON 404 envelope, never gin text.
	raw.get("/api/v1/nope").expectError(t, http.StatusNotFound, "not_found")
	raw.do(http.MethodPut, "/api/v1/auth/me", map[string]string{"name": "x"}).expectError(t, http.StatusNotFound, "not_found")

	// Malformed / empty bodies.
	raw.post("/api/v1/auth/otp/request", "{not json").expectError(t, http.StatusBadRequest, "validation_error")
	raw.post("/api/v1/auth/otp/request", "").expectError(t, http.StatusBadRequest, "validation_error")

	// Invalid email (syntactically) is a validation error with field details.
	for _, bad := range []string{"", "not-an-email", "a@b", "a b@c.com", "@x.com", "x@.com", "x@y..com", strings.Repeat("a", 65) + "@x.com"} {
		res := raw.post("/api/v1/auth/otp/request", map[string]string{"email": bad})
		body := res.expectError(t, http.StatusBadRequest, "validation_error")
		if body.Details["field"] != "email" {
			t.Fatalf("email validation details = %v for %q", body.Details, bad)
		}
		if body.Message != "请输入有效的邮箱地址" {
			t.Fatalf("email validation message = %q", body.Message)
		}
	}
	if h.mail.count() != 0 {
		t.Fatalf("invalid emails must not send mail")
	}

	// Oversized JSON body -> 413, not 500.
	big := `{"email":"` + strings.Repeat("a", 20_000) + `"}`
	raw.post("/api/v1/auth/otp/request", big).expectError(t, http.StatusRequestEntityTooLarge, "request_too_large")

	// Missing/garbage access cookie.
	for _, cookie := range []string{"", "dw_access=garbage"} {
		res := raw.get("/api/v1/auth/me", func(req *http.Request) {
			if cookie != "" {
				req.Header.Set("Cookie", cookie)
			}
		})
		res.expectError(t, http.StatusUnauthorized, "unauthenticated")
	}

	// Build a real user/space to forge tokens for.
	client, p := h.login("forge@university.edu", "伪造")
	ps := personalSpace(t, p)
	_ = client
	secret := h.cfg.Auth.JWTSecret

	// Expired token -> 401.
	expired := signAccessToken(t, secret, testClaims(p.User, ps.ID, domain.RoleOwner, "sess-x", time.Now().Add(-time.Minute)))
	raw.get("/api/v1/auth/me", func(req *http.Request) {
		req.Header.Set("Cookie", "dw_access="+expired)
	}).expectError(t, http.StatusUnauthorized, "unauthenticated")

	// Wrong signing key -> 401.
	forged := signAccessToken(t, "another-secret-that-is-not-the-real-one-0123456789", testClaims(p.User, ps.ID, domain.RoleOwner, "sess-x", time.Now().Add(time.Hour)))
	raw.get("/api/v1/auth/me", func(req *http.Request) {
		req.Header.Set("Cookie", "dw_access="+forged)
	}).expectError(t, http.StatusUnauthorized, "unauthenticated")

	// Valid signature but not a member of the claimed space -> 401.
	otherSpace := uuid.NewString()
	stranger := signAccessToken(t, secret, testClaims(p.User, otherSpace, domain.RoleOwner, "sess-x", time.Now().Add(time.Hour)))
	raw.get("/api/v1/auth/me", func(req *http.Request) {
		req.Header.Set("Cookie", "dw_access="+stranger)
	}).expectError(t, http.StatusUnauthorized, "unauthenticated")

	// Missing required claims -> 401.
	noSID := signAccessToken(t, secret, testClaims(p.User, "", domain.RoleOwner, "sess-x", time.Now().Add(time.Hour)))
	raw.get("/api/v1/auth/me", func(req *http.Request) {
		req.Header.Set("Cookie", "dw_access="+noSID)
	}).expectError(t, http.StatusUnauthorized, "unauthenticated")

	// No-store on error responses too.
	res := raw.get("/api/v1/nope")
	if res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("error response Cache-Control = %q", res.Header.Get("Cache-Control"))
	}
}

// ---------------------------------------------------------------------------
// route mounting (registrars receive the authenticated /api/v1 group)
// ---------------------------------------------------------------------------

type dummyRegistrar struct{}

func (dummyRegistrar) RegisterRoutes(authGroup *gin.RouterGroup) {
	authGroup.GET("/dummy/ping", func(c *gin.Context) {
		info, ok := CurrentAuth(c)
		if !ok {
			WriteError(c, Unauthorized(""))
			return
		}
		JSON(c, http.StatusOK, gin.H{"pong": true, "user_id": info.UserID, "space_id": info.SpaceID})
	})
}

func TestRegistrarMountingUsesAuthenticatedGroup(t *testing.T) {
	h := newHarness(t, withRegistrar(dummyRegistrar{}))
	anon := h.rawClient()
	anon.get("/api/v1/dummy/ping").expectError(t, http.StatusUnauthorized, "unauthenticated")

	c, p := h.login("mounted@university.edu", "挂载")
	res := c.get("/api/v1/dummy/ping").expectStatus(t, http.StatusOK)
	var out struct {
		Pong    bool   `json:"pong"`
		UserID  string `json:"user_id"`
		SpaceID string `json:"space_id"`
	}
	res.decode(t, &out)
	if !out.Pong || out.UserID != p.User.ID || out.SpaceID != p.ActiveSpaceID {
		t.Fatalf("registrar route output = %+v", out)
	}

}

// ---------------------------------------------------------------------------
// panic recovery + internal error sanitization
// ---------------------------------------------------------------------------

type panicRegistrar struct{}

func (panicRegistrar) RegisterRoutes(g *gin.RouterGroup) {
	g.GET("/dummy/panic", func(c *gin.Context) {
		panic("panic-secret-should-not-leak")
	})
	g.GET("/dummy/boom", func(c *gin.Context) {
		WriteError(c, Internal(fmt.Errorf("db password=topsecret")))
	})
	g.GET("/dummy/sse-panic", func(c *gin.Context) {
		w, err := NewSSEWriter(c)
		if err != nil {
			return
		}
		_ = w.Event("meta", gin.H{"run_id": "r1"})
		panic("after-headers-panic-detail")
	})
}

// TestPanicRecoveryAndInternalErrorsHideDetails: a panic becomes a generic 500
// envelope (never a stack or panic value), is logged with the stack, and an
// Internal error's cause is logged but never returned. A panic after SSE
// headers were sent must not append a JSON error to the event stream.
func TestPanicRecoveryAndInternalErrorsHideDetails(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)

	h := newHarness(t, withRegistrar(panicRegistrar{}))
	c, _ := h.login("panic@university.edu", "异常")

	// Panic before anything is written -> generic 500 JSON envelope.
	res := c.get("/api/v1/dummy/panic", func(req *http.Request) { req.Header.Set("X-Request-ID", "trace-panic") })
	body := res.expectError(t, http.StatusInternalServerError, "internal_error")
	if body.Message != "服务内部错误，请稍后重试" {
		t.Fatalf("500 message = %q", body.Message)
	}
	if body.RequestID != "trace-panic" || res.Header.Get("X-Request-ID") != "trace-panic" {
		t.Fatalf("panic 500 lost the request id: body=%q header=%q", body.RequestID, res.Header.Get("X-Request-ID"))
	}
	raw := string(res.Raw)
	for _, leak := range []string{"panic-secret", "goroutine", "runtime/debug", "debug.Stack", "panic:"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("500 response leaked %q: %s", leak, raw)
		}
	}
	logs := buf.String()
	if !strings.Contains(logs, "panic recovered") || !strings.Contains(logs, "panic-secret-should-not-leak") {
		t.Fatalf("panic was not logged with its value: %s", logs)
	}
	if strings.Contains(raw, "trace-panic") && !strings.Contains(raw, `"request_id":"trace-panic"`) {
		t.Fatalf("unexpected request id placement: %s", raw)
	}

	// Internal(err): the cause is logged but never sent to the client.
	res = c.get("/api/v1/dummy/boom")
	res.expectError(t, http.StatusInternalServerError, "internal_error")
	if strings.Contains(string(res.Raw), "topsecret") || strings.Contains(string(res.Raw), "db password") {
		t.Fatalf("internal error leaked its cause: %s", res.Raw)
	}
	if !strings.Contains(buf.String(), "topsecret") {
		t.Fatalf("internal error cause was not logged for operators")
	}

	// Panic after SSE headers: the stream is not corrupted with a JSON envelope.
	res = c.get("/api/v1/dummy/sse-panic")
	if res.Status != http.StatusOK {
		t.Fatalf("SSE panic response status = %d, want 200 (headers already sent)", res.Status)
	}
	sseBody := string(res.Raw)
	if !strings.Contains(sseBody, "event: meta") || strings.Contains(sseBody, `"error"`) {
		t.Fatalf("SSE panic response was corrupted: %q", sseBody)
	}
	if strings.Contains(sseBody, "after-headers-panic-detail") {
		t.Fatalf("SSE panic response leaked the panic value: %q", sseBody)
	}

	// The server keeps serving after recovered panics.
	h.rawClient().get("/healthz").expectStatus(t, http.StatusOK)
	h.me(c)
}

// TestOTPRateLimitHTTPAndNoAccountReveal covers the documented 429 +
// Retry-After on OTP requests and that registered/unregistered emails get an
// indistinguishable response.
func TestOTPRateLimitHTTPAndNoAccountReveal(t *testing.T) {
	h := newHarness(t)
	raw := h.rawClient()
	email := "throttle@university.edu"

	res := raw.post("/api/v1/auth/otp/request", map[string]string{"email": email}).expectStatus(t, http.StatusOK)
	var first otpRequestData
	res.decode(t, &first)
	if first.Message == "" || len(first.DevCode) != 6 {
		t.Fatalf("first OTP response = %s", res.Raw)
	}
	// Immediate retry: 429 rate_limited with Retry-After in 1..60 seconds.
	res = raw.post("/api/v1/auth/otp/request", map[string]string{"email": email})
	body := res.expectError(t, http.StatusTooManyRequests, "rate_limited")
	if body.Message == "" {
		t.Fatalf("429 message is empty")
	}
	retryAfter, err := strconv.Atoi(res.Header.Get("Retry-After"))
	if err != nil || retryAfter < 1 || retryAfter > 60 {
		t.Fatalf("Retry-After = %q, want 1..60", res.Header.Get("Retry-After"))
	}
	if h.mail.count() != 1 {
		t.Fatalf("throttled request must not send mail")
	}
	// A different email is not throttled by this cooldown.
	raw.post("/api/v1/auth/otp/request", map[string]string{"email": "other-throttle@university.edu"}).expectStatus(t, http.StatusOK)

	// Account-existence oracle check: one email has an account, the other does
	// not; both get the identical success shape.
	h2 := newHarness(t, withStore(h.store))
	h2.login("existing-user@university.edu", "已注册")
	h3 := newHarness(t, withStore(h.store))
	existingRes := h3.rawClient().post("/api/v1/auth/otp/request", map[string]string{"email": "existing-user@university.edu"}).expectStatus(t, http.StatusOK)
	newRes := h3.rawClient().post("/api/v1/auth/otp/request", map[string]string{"email": "brand-new-user@university.edu"}).expectStatus(t, http.StatusOK)
	var a, b otpRequestData
	existingRes.decode(t, &a)
	newRes.decode(t, &b)
	if a.Message != b.Message || len(a.DevCode) != 6 || len(b.DevCode) != 6 {
		t.Fatalf("registered vs unregistered responses differ: %s vs %s", existingRes.Raw, newRes.Raw)
	}
}

// TestLogoutWithSingleCookie exercises logout revocation through each cookie:
// an access cookie alone (jti session id) and a refresh cookie alone.
func TestLogoutWithSingleCookie(t *testing.T) {
	h := newHarness(t)
	raw := h.rawClient()

	// Access cookie only: the session behind jti is revoked and /auth/me fails.
	c, _ := h.login("logout-access@university.edu", "只访问")
	access := c.cookie("/", "dw_access")
	refresh := c.cookie("/api/v1/auth/refresh", "dw_refresh")
	res := raw.post("/api/v1/auth/logout", nil, func(req *http.Request) {
		req.Header.Set("Cookie", "dw_access="+access)
	}).expectStatus(t, http.StatusOK)
	if !strings.Contains(string(res.Raw), `"ok":true`) {
		t.Fatalf("logout body = %s", res.Raw)
	}
	for _, name := range []string{"dw_access", "dw_refresh"} {
		if ck := cookieNamed(res.Cookies, name); ck == nil || ck.MaxAge >= 0 {
			t.Fatalf("logout must clear %s, got %+v", name, ck)
		}
	}
	raw.get("/api/v1/auth/me", func(req *http.Request) {
		req.Header.Set("Cookie", "dw_access="+access)
	}).expectError(t, http.StatusUnauthorized, "unauthenticated")
	raw.post("/api/v1/auth/refresh", nil, func(req *http.Request) {
		req.Header.Set("Cookie", "dw_refresh="+refresh)
	}).expectError(t, http.StatusUnauthorized, "unauthenticated")

	// Refresh cookie only: logout is public and still revokes the session.
	c2, _ := h.login("logout-refresh@university.edu", "只刷新")
	refresh2 := c2.cookie("/api/v1/auth/refresh", "dw_refresh")
	raw.post("/api/v1/auth/logout", nil, func(req *http.Request) {
		req.Header.Set("Cookie", "dw_refresh="+refresh2)
	}).expectStatus(t, http.StatusOK)
	raw.post("/api/v1/auth/refresh", nil, func(req *http.Request) {
		req.Header.Set("Cookie", "dw_refresh="+refresh2)
	}).expectError(t, http.StatusUnauthorized, "unauthenticated")
	// The session's access cookie cookie jar in c2 still holds a now-dead access token.
	c2.get("/api/v1/auth/me").expectError(t, http.StatusUnauthorized, "unauthenticated")
}

// TestTrustedProxiesForAuditIP verifies X-Forwarded-For is only honoured from
// configured proxy peers: audit rows record the forwarded client IP behind a
// trusted proxy and the socket peer otherwise.
func TestTrustedProxiesForAuditIP(t *testing.T) {
	collect := func(h *testHarness) domain.AuditLog {
		t.Helper()
		c, _ := h.login("proxy-ip@university.edu", "代理")
		res := c.post("/api/v1/spaces", map[string]string{"name": "代理空间"}, func(req *http.Request) {
			req.Header.Set("X-Forwarded-For", "203.0.113.99")
		}).expectStatus(t, http.StatusCreated)
		var team domain.Space
		res.decode(t, &team)
		h.switchSpace(c, team.ID)
		res = c.get("/api/v1/audit-logs").expectStatus(t, http.StatusOK)
		var page struct {
			Items []domain.AuditLog `json:"items"`
		}
		res.decode(t, &page)
		for _, entry := range page.Items {
			if entry.Action == "space.create" {
				return entry
			}
		}
		t.Fatalf("space.create audit entry not found: %+v", page.Items)
		return domain.AuditLog{}
	}

	// Trusted proxy (the httptest peer 127.0.0.1 is in TRUSTED_PROXIES).
	h := newHarness(t)
	entry := collect(h)
	if entry.IP != "203.0.113.99" {
		t.Fatalf("audit ip behind trusted proxy = %q, want 203.0.113.99", entry.IP)
	}
	if entry.UserEmail != "proxy-ip@university.edu" || entry.ResourceType != "space" || entry.Metadata["name"] != "代理空间" {
		t.Fatalf("space.create audit entry = %+v", entry)
	}

	// No trusted proxies: the forwarding header is ignored.
	h2 := newHarness(t, withConfig(func(cfg *config.Config) { cfg.HTTP.TrustedProxies = nil }))
	entry = collect(h2)
	if entry.IP != "127.0.0.1" {
		t.Fatalf("audit ip without trusted proxies = %q, want 127.0.0.1", entry.IP)
	}
}
