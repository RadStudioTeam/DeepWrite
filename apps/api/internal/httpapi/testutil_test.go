package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"deepwrite/api/internal/config"
	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/infra/cache"
	"deepwrite/api/internal/infra/mailer"
	"deepwrite/api/internal/repo/memory"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	os.Exit(m.Run())
}

// recordingMailer captures OTP emails instead of sending/logging them. It can
// be switched to fail, and its Name can be "smtp" or "log" to exercise the
// mailer-failure policy (log driver failures are ignored, real drivers 503).
type recordingMailer struct {
	mu    sync.Mutex
	name  string
	fail  error
	msgs  []mailer.Message
	calls int
}

func (m *recordingMailer) Name() string { return m.name }

func (m *recordingMailer) Send(ctx context.Context, msg mailer.Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	if m.fail != nil {
		return m.fail
	}
	m.msgs = append(m.msgs, msg)
	return nil
}

func (m *recordingMailer) last() (mailer.Message, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.msgs) == 0 {
		return mailer.Message{}, false
	}
	return m.msgs[len(m.msgs)-1], true
}

func (m *recordingMailer) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.msgs)
}

func (m *recordingMailer) setFail(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fail = err
}

// testConfig is a complete Config built directly (never from the process env)
// so tests are independent of any real .env / environment.
func testConfig() *config.Config {
	return &config.Config{
		App: config.AppConfig{
			Env:       config.EnvTest,
			PublicURL: "http://localhost:3000",
			Timezone:  "Asia/Shanghai",
			Version:   "0.1.0",
			AllowDemo: true,
		},
		HTTP: config.HTTPConfig{
			Addr:              ":0",
			AllowedOrigins:    []string{"http://localhost:3000", "http://127.0.0.1:3000"},
			TrustedProxies:    []string{"127.0.0.1", "::1"},
			ReadHeaderTimeout: 10 * time.Second,
			ShutdownTimeout:   20 * time.Second,
		},
		Auth: config.AuthConfig{
			JWTSecret:      "test-only-deepwrite-jwt-secret-0123456789abcdef",
			AccessTTL:      15 * time.Minute,
			RefreshTTL:     30 * 24 * time.Hour,
			OTPTTL:         10 * time.Minute,
			OTPDevMode:     true,
			CookieSecure:   false,
			OTPMaxAttempts: 5,
		},
		Store: config.StoreConfig{Mode: "memory"},
		Cache: config.CacheConfig{Driver: "memory"},
		LLM:   config.LLMConfig{Provider: "mock", Model: "deepwrite-mock", Timeout: 60 * time.Second, MaxRetries: 2},
		Embed: config.EmbedConfig{Provider: "hash", Model: "hash-ngram-384", Dimensions: 384, Timeout: 30 * time.Second},
		Search: config.SearchConfig{
			Provider: "mock", Timeout: 15 * time.Second, MaxResults: 5,
		},
		Mail: config.MailConfig{
			Driver:      "log",
			FromAddress: "no-reply@deepwrite.local",
			FromName:    "DeepWrite",
			Timeout:     5 * time.Second,
		},
		Quota: config.QuotaConfig{
			PlanName:          "free",
			MonthlyTokens:     100_000,
			MaxDocuments:      100,
			MaxKnowledgeBases: 5,
			MaxSourcesPerKB:   50,
			MaxUploadBytes:    20 * 1024 * 1024,
			MaxConcurrentRuns: 2,
			AIRatePerMinute:   20,
		},
		Observability: config.ObservabilityConfig{LogLevel: "error", Metrics: true},
	}
}

type testHarness struct {
	t          *testing.T
	cfg        *config.Config
	store      *memory.Store
	cache      cache.Cache
	mail       *recordingMailer
	registrars []RouteRegistrar
	ts         *httptest.Server
}

type harnessOption func(h *testHarness)

func withConfig(fn func(*config.Config)) harnessOption {
	return func(h *testHarness) { fn(h.cfg) }
}

func withStore(store *memory.Store) harnessOption {
	return func(h *testHarness) { h.store = store }
}

func withRegistrar(r RouteRegistrar) harnessOption {
	return func(h *testHarness) { h.registrars = append(h.registrars, r) }
}

// newHarness builds an isolated stack: fresh memory store, fresh memory cache,
// recording mailer and an httptest server around Engine(). Everything is
// closed automatically at test cleanup.
func newHarness(t *testing.T, opts ...harnessOption) *testHarness {
	t.Helper()
	h := &testHarness{
		t:     t,
		cfg:   testConfig(),
		store: memory.New(),
		cache: cache.NewMemory(),
		mail:  &recordingMailer{name: "log"},
	}
	for _, opt := range opts {
		opt(h)
	}
	srv := NewServer(h.cfg, h.store, h.cache, h.mail)
	engine := srv.Engine(h.registrars...)
	h.ts = httptest.NewServer(engine)
	t.Cleanup(func() {
		h.ts.Close()
		_ = h.cache.Close()
	})
	return h
}

// apiClient is a small test HTTP client for one browser session (cookie jar
// included). Use h.rawClient() when Set-Cookie inspection or hand-crafted
// Cookie headers are needed.
type apiClient struct {
	t    *testing.T
	h    *testHarness
	http *http.Client
}

func (h *testHarness) newClient() *apiClient {
	jar, err := cookiejar.New(nil)
	if err != nil {
		h.t.Fatalf("cookie jar: %v", err)
	}
	return &apiClient{t: h.t, h: h, http: &http.Client{Jar: jar, Timeout: 20 * time.Second}}
}

// rawClient has no cookie jar: cookies are only sent when a test sets them.
func (h *testHarness) rawClient() *apiClient {
	return &apiClient{t: h.t, h: h, http: &http.Client{Timeout: 20 * time.Second}}
}

type apiErrorBody struct {
	Code      string         `json:"code"`
	Message   string         `json:"message"`
	Details   map[string]any `json:"details"`
	RequestID string         `json:"request_id"`
}

type apiResponse struct {
	Status  int
	Header  http.Header
	Cookies []*http.Cookie
	Raw     []byte
	Data    json.RawMessage
	Error   *apiErrorBody
}

func (c *apiClient) do(method, path string, body any, mutate ...func(*http.Request)) *apiResponse {
	c.t.Helper()
	var reader io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		reader = bytes.NewReader(b)
	case string:
		reader = strings.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			c.t.Fatalf("marshal request body: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, c.h.ts.URL+path, reader)
	if err != nil {
		c.t.Fatalf("build request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, m := range mutate {
		m(req)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		c.t.Fatalf("read response: %v", err)
	}
	out := &apiResponse{
		Status:  resp.StatusCode,
		Header:  resp.Header.Clone(),
		Cookies: resp.Cookies(),
		Raw:     raw,
	}
	var env struct {
		Data  json.RawMessage `json:"data"`
		Error *apiErrorBody   `json:"error"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &env) == nil {
		out.Data = env.Data
		out.Error = env.Error
	}
	return out
}

func (c *apiClient) get(path string, mutate ...func(*http.Request)) *apiResponse {
	c.t.Helper()
	return c.do(http.MethodGet, path, nil, mutate...)
}

func (c *apiClient) post(path string, body any, mutate ...func(*http.Request)) *apiResponse {
	c.t.Helper()
	return c.do(http.MethodPost, path, body, mutate...)
}

func (c *apiClient) patch(path string, body any, mutate ...func(*http.Request)) *apiResponse {
	c.t.Helper()
	return c.do(http.MethodPatch, path, body, mutate...)
}

func (c *apiClient) delete(path string, mutate ...func(*http.Request)) *apiResponse {
	c.t.Helper()
	return c.do(http.MethodDelete, path, nil, mutate...)
}

func (r *apiResponse) expectStatus(t *testing.T, status int) *apiResponse {
	t.Helper()
	if r.Status != status {
		t.Fatalf("status = %d, want %d; body: %s", r.Status, status, r.Raw)
	}
	return r
}

// expectError asserts the status and error code and that the envelope carries
// a request id, then returns the error body.
func (r *apiResponse) expectError(t *testing.T, status int, code string) *apiErrorBody {
	t.Helper()
	if r.Status != status {
		t.Fatalf("status = %d, want %d; body: %s", r.Status, status, r.Raw)
	}
	if r.Error == nil {
		t.Fatalf("expected error envelope, got: %s", r.Raw)
	}
	if r.Error.Code != code {
		t.Fatalf("error code = %q, want %q; body: %s", r.Error.Code, code, r.Raw)
	}
	if r.Error.Message == "" {
		t.Fatalf("error message is empty; body: %s", r.Raw)
	}
	if r.Error.RequestID == "" {
		t.Fatalf("error request_id is empty; body: %s", r.Raw)
	}
	return r.Error
}

// decode unmarshals the {data: ...} payload into dst.
func (r *apiResponse) decode(t *testing.T, dst any) {
	t.Helper()
	if len(r.Data) == 0 {
		t.Fatalf("response has no data: %s", r.Raw)
	}
	if err := json.Unmarshal(r.Data, dst); err != nil {
		t.Fatalf("decode data: %v; body: %s", err, r.Raw)
	}
}

func (c *apiClient) jar() http.CookieJar {
	jar, _ := c.http.Jar.(http.CookieJar)
	return jar
}

// cookie returns a cookie value currently held by the client's jar for any
// path under prefix.
func (c *apiClient) cookie(prefix, name string) string {
	c.t.Helper()
	u, err := url.Parse(c.h.ts.URL + prefix)
	if err != nil {
		c.t.Fatalf("parse url: %v", err)
	}
	for _, ck := range c.jar().Cookies(u) {
		if ck.Name == name {
			return ck.Value
		}
	}
	return ""
}

func cookieNamed(cookies []*http.Cookie, name string) *http.Cookie {
	for _, ck := range cookies {
		if ck.Name == name {
			return ck
		}
	}
	return nil
}

type otpRequestData struct {
	Message string `json:"message"`
	DevCode string `json:"dev_code"`
}

type mePayload struct {
	User          domain.User    `json:"user"`
	Spaces        []domain.Space `json:"spaces"`
	ActiveSpaceID string         `json:"active_space_id"`
}

func (h *testHarness) requestOTP(c *apiClient, email string) string {
	h.t.Helper()
	res := c.post("/api/v1/auth/otp/request", map[string]string{"email": email}).expectStatus(h.t, http.StatusOK)
	var out otpRequestData
	res.decode(h.t, &out)
	if out.Message == "" {
		h.t.Fatalf("otp request message is empty: %s", res.Raw)
	}
	return out.DevCode
}

// login drives the real OTP flow (request -> dev_code -> verify) and returns
// the authenticated client plus the AuthPayload. name may be empty.
func (h *testHarness) login(email, name string) (*apiClient, *mePayload) {
	h.t.Helper()
	c := h.newClient()
	code := h.requestOTP(c, email)
	if len(code) != 6 {
		h.t.Fatalf("dev_code = %q, want 6 digits (OTP_DEV_MODE=true)", code)
	}
	body := map[string]string{"email": email, "code": code}
	if name != "" {
		body["name"] = name
	}
	res := c.post("/api/v1/auth/otp/verify", body).expectStatus(h.t, http.StatusOK)
	var p mePayload
	res.decode(h.t, &p)
	if p.ActiveSpaceID == "" || len(p.Spaces) == 0 {
		h.t.Fatalf("verify payload is incomplete: %s", res.Raw)
	}
	return c, &p
}

// me calls GET /auth/me for an authenticated client.
func (h *testHarness) me(c *apiClient) *mePayload {
	h.t.Helper()
	res := c.get("/api/v1/auth/me").expectStatus(h.t, http.StatusOK)
	var p mePayload
	res.decode(h.t, &p)
	return &p
}

func (h *testHarness) switchSpace(c *apiClient, spaceID string) *mePayload {
	h.t.Helper()
	res := c.post("/api/v1/auth/switch-space", map[string]string{"space_id": spaceID}).expectStatus(h.t, http.StatusOK)
	var p mePayload
	res.decode(h.t, &p)
	if p.ActiveSpaceID != spaceID {
		h.t.Fatalf("switch-space active = %q, want %q", p.ActiveSpaceID, spaceID)
	}
	return &p
}

// personalSpace returns the personal space of a payload.
func personalSpace(t *testing.T, p *mePayload) domain.Space {
	t.Helper()
	for _, sp := range p.Spaces {
		if sp.Kind == domain.SpaceKindPersonal {
			return sp
		}
	}
	t.Fatalf("payload has no personal space: %+v", p.Spaces)
	return domain.Space{}
}

// spaceByID finds a space in a payload.
func spaceByID(p *mePayload, id string) (domain.Space, bool) {
	for _, sp := range p.Spaces {
		if sp.ID == id {
			return sp, true
		}
	}
	return domain.Space{}, false
}
