package aiapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"deepwrite/api/internal/config"
	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/httpapi"
	"deepwrite/api/internal/infra/cache"
	"deepwrite/api/internal/providers"
	"deepwrite/api/internal/providers/llm"
	"deepwrite/api/internal/repo"
	"deepwrite/api/internal/repo/memory"
)

// testEnv wires the AI module with a memory store, memory cache, local temp
// storage, mock LLM/search and the hash embedder — no external network.
type testEnv struct {
	t      *testing.T
	cfg    *config.Config
	mod    *Module
	store  repo.Store
	cache  cache.Cache
	router *gin.Engine
	auth   httpapi.AuthInfo
	user   *domain.User
	space  *domain.Space
}

func defaultTestConfig(t *testing.T) *config.Config {
	t.Helper()
	return &config.Config{
		App: config.AppConfig{Env: config.EnvTest, Timezone: "Asia/Shanghai", Version: "0.1.0"},
		Storage: config.StorageConfig{
			Driver:   "local",
			LocalDir: filepath.Join(t.TempDir(), "storage"),
		},
		LLM: config.LLMConfig{
			Provider:        "mock",
			Model:           "deepwrite-mock",
			Timeout:         5 * time.Second,
			MaxRetries:      2,
			InputPricePerM:  2,
			OutputPricePerM: 4,
		},
		Embed: config.EmbedConfig{
			Provider:       "hash",
			Model:          "hash-ngram-384",
			Dimensions:     384,
			Timeout:        5 * time.Second,
			InputPricePerM: 0.5,
		},
		Search: config.SearchConfig{Provider: "mock", Timeout: 2 * time.Second, MaxResults: 5},
		Quota: config.QuotaConfig{
			PlanName:          "free",
			MonthlyTokens:     100_000,
			MaxDocuments:      100,
			MaxKnowledgeBases: 5,
			MaxSourcesPerKB:   50,
			MaxUploadBytes:    1 << 20,
			MaxConcurrentRuns: 2,
			AIRatePerMinute:   20,
		},
	}
}

func newTestEnv(t *testing.T, tweaks ...func(*config.Config)) *testEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)
	cfg := defaultTestConfig(t)
	for _, tw := range tweaks {
		tw(cfg)
	}
	store := memory.New()
	c := cache.NewMemory()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	user := &domain.User{ID: uuid.NewString(), Email: "owner@example.com", Name: "测试用户", CreatedAt: time.Now().UTC()}
	space := &domain.Space{ID: uuid.NewString(), Name: "测试空间", Kind: domain.SpaceKindTeam, Plan: domain.PlanFree, CreatedBy: user.ID, CreatedAt: time.Now().UTC()}
	membership := &domain.Membership{SpaceID: space.ID, UserID: user.ID, Role: domain.RoleOwner, CreatedAt: time.Now().UTC()}
	if err := store.CreateUserWithSpace(context.Background(), user, space, membership); err != nil {
		t.Fatalf("create user/space: %v", err)
	}
	auth := httpapi.AuthInfo{UserID: user.ID, Email: user.Email, SpaceID: space.ID, Role: domain.RoleOwner, SessionID: "sess_test"}
	mod, err := NewModule(Options{Config: cfg, Store: store, Cache: c, Logger: logger})
	if err != nil {
		t.Fatalf("NewModule: %v", err)
	}
	// Faster deterministic mock for tests: same content/citations, short cadence.
	mod.llm = llm.NewMockWithOptions(llm.MockOptions{Model: cfg.LLM.Model, ChunkRunes: 48, Delay: time.Millisecond})

	env := &testEnv{t: t, cfg: cfg, mod: mod, store: store, cache: c, user: user, space: space, auth: auth}
	r := gin.New()
	v1 := r.Group("/api/v1")
	v1.Use(func(c *gin.Context) {
		httpapi.SetRequestID(c, "req_test_1")
		httpapi.SetAuth(c, auth)
		c.Next()
	})
	mod.RegisterRoutes(v1)
	env.router = r
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = mod.Close(ctx)
	})
	return env
}

// startWorker starts the ingestion worker pool.
func (e *testEnv) startWorker() {
	e.t.Helper()
	if err := e.mod.Start(context.Background()); err != nil {
		e.t.Fatalf("Start: %v", err)
	}
}

// addMember creates another user and adds them to the env's space, returning
// an auth principal for that user in the same space.
func (e *testEnv) addMember(email string) httpapi.AuthInfo {
	e.t.Helper()
	now := time.Now().UTC()
	u := &domain.User{ID: uuid.NewString(), Email: email, Name: "成员", CreatedAt: now}
	sp := &domain.Space{ID: uuid.NewString(), Name: "成员个人空间", Kind: domain.SpaceKindPersonal, Plan: domain.PlanFree, CreatedBy: u.ID, CreatedAt: now}
	if err := e.store.CreateUserWithSpace(context.Background(), u, sp, &domain.Membership{SpaceID: sp.ID, UserID: u.ID, Role: domain.RoleOwner, CreatedAt: now}); err != nil {
		e.t.Fatalf("create member user: %v", err)
	}
	if err := e.store.AddMembership(context.Background(), &domain.Membership{SpaceID: e.space.ID, UserID: u.ID, Role: domain.RoleMember, CreatedAt: now}); err != nil {
		e.t.Fatalf("add membership: %v", err)
	}
	return httpapi.AuthInfo{UserID: u.ID, Email: u.Email, SpaceID: e.space.ID, Role: domain.RoleMember, SessionID: "sess_member"}
}

// request performs an HTTP request against the module router. body may be nil,
// a []byte, a string, or any value marshaled as JSON.
func (e *testEnv) request(method, path string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.requestAs(e.auth, method, path, body)
}

// requestAs performs a request as a specific principal (by swapping the auth
// injected by the middleware).
func (e *testEnv) requestAs(auth httpapi.AuthInfo, method, path string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	var rdr io.Reader
	contentType := ""
	switch b := body.(type) {
	case nil:
	case []byte:
		rdr = bytes.NewReader(b)
		contentType = "application/json"
	case string:
		rdr = strings.NewReader(b)
		contentType = "application/json"
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			e.t.Fatalf("marshal body: %v", err)
		}
		rdr = bytes.NewReader(raw)
		contentType = "application/json"
	}
	req := httptest.NewRequest(method, path, rdr)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	w := httptest.NewRecorder()
	// A tiny wrapper router injects the requested principal for this call.
	gin.SetMode(gin.TestMode)
	r := gin.New()
	v1 := r.Group("/api/v1")
	v1.Use(func(c *gin.Context) {
		httpapi.SetRequestID(c, "req_test_1")
		httpapi.SetAuth(c, auth)
		c.Next()
	})
	e.mod.RegisterRoutes(v1)
	r.ServeHTTP(w, req)
	return w
}

// uploadFile posts a multipart/form-data file to path.
func (e *testEnv) uploadFile(path, filename string, data []byte) *httptest.ResponseRecorder {
	e.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		e.t.Fatalf("create form file: %v", err)
	}
	if _, err := fw.Write(data); err != nil {
		e.t.Fatalf("write form file: %v", err)
	}
	if err := mw.Close(); err != nil {
		e.t.Fatalf("close multipart: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

// data unmarshals the {data: ...} envelope of a response into dst.
func (e *testEnv) data(w *httptest.ResponseRecorder, dst any) {
	e.t.Helper()
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		e.t.Fatalf("response is not JSON envelope (status %d): %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(env.Data, dst); err != nil {
		e.t.Fatalf("unmarshal data (status %d): %v body=%s", w.Code, err, w.Body.String())
	}
}

// errorBody unmarshals the {error: ...} envelope.
func (e *testEnv) errorBody(w *httptest.ResponseRecorder) (code, message string) {
	e.t.Helper()
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		e.t.Fatalf("response is not an error envelope (status %d): %s", w.Code, w.Body.String())
	}
	return env.Error.Code, env.Error.Message
}

// expectStatus asserts the response status and returns the body for debugging.
func (e *testEnv) expectStatus(w *httptest.ResponseRecorder, want int) {
	e.t.Helper()
	if w.Code != want {
		e.t.Fatalf("status = %d, want %d; body=%s", w.Code, want, w.Body.String())
	}
}

// SSE parsing ---------------------------------------------------------------

type sseEvent struct {
	Event string
	Data  map[string]any
	Raw   string
}

// parseSSE parses an SSE body into events, failing the test on malformed JSON.
func parseSSE(t *testing.T, body string) []sseEvent {
	t.Helper()
	var out []sseEvent
	for _, frame := range strings.Split(body, "\n\n") {
		frame = strings.TrimSpace(frame)
		if frame == "" {
			continue
		}
		var ev sseEvent
		var dataLines []string
		for _, line := range strings.Split(frame, "\n") {
			switch {
			case strings.HasPrefix(line, "event:"):
				ev.Event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			case strings.HasPrefix(line, "data:"):
				dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			}
		}
		ev.Raw = strings.Join(dataLines, "\n")
		if ev.Event == "" {
			continue
		}
		if err := json.Unmarshal([]byte(ev.Raw), &ev.Data); err != nil {
			t.Fatalf("SSE %q data is not JSON: %v (raw=%q)", ev.Event, err, ev.Raw)
		}
		out = append(out, ev)
	}
	return out
}

// eventsByType filters SSE events by name.
func eventsByType(events []sseEvent, name string) []sseEvent {
	var out []sseEvent
	for _, ev := range events {
		if ev.Event == name {
			out = append(out, ev)
		}
	}
	return out
}

// streamText concatenates all delta events' text.
func streamText(events []sseEvent) string {
	var b strings.Builder
	for _, ev := range events {
		if ev.Event == "delta" {
			if s, ok := ev.Data["text"].(string); ok {
				b.WriteString(s)
			}
		}
	}
	return b.String()
}

// waitFor polls cond until it returns true or the timeout expires.
func waitFor(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("condition not met within %s", timeout)
}

// --- domain helpers ----------------------------------------------------------

// createNoteSource creates a text source and returns it.
func (e *testEnv) createNoteSource(kbID, title, content string) domain.Source {
	e.t.Helper()
	w := e.request(http.MethodPost, "/api/v1/knowledge-bases/"+kbID+"/sources/text", map[string]any{"title": title, "content": content})
	if w.Code != http.StatusAccepted {
		e.t.Fatalf("create note source: status %d body=%s", w.Code, w.Body.String())
	}
	var src domain.Source
	e.data(w, &src)
	return src
}

// waitSource waits until a source reaches one of the wanted statuses and
// returns it.
func (e *testEnv) waitSource(kbID, sourceID string, timeout time.Duration, wanted ...string) domain.Source {
	e.t.Helper()
	var got domain.Source
	waitFor(e.t, timeout, func() bool {
		src, err := e.store.GetSource(context.Background(), e.space.ID, sourceID)
		if err != nil {
			return false
		}
		for _, st := range wanted {
			if src.Status == st {
				got = *src
				return true
			}
		}
		return false
	})
	return got
}

// createKB creates a knowledge base.
func (e *testEnv) createKB(name string) domain.KnowledgeBase {
	e.t.Helper()
	w := e.request(http.MethodPost, "/api/v1/knowledge-bases", map[string]any{"name": name})
	if w.Code != http.StatusCreated {
		e.t.Fatalf("create KB: status %d body=%s", w.Code, w.Body.String())
	}
	var kb domain.KnowledgeBase
	e.data(w, &kb)
	return kb
}

// createDoc creates a document.
func (e *testEnv) createDoc(title, content string) domain.Document {
	e.t.Helper()
	w := e.request(http.MethodPost, "/api/v1/documents", map[string]any{"title": title, "content_md": content})
	if w.Code != http.StatusCreated {
		e.t.Fatalf("create document: status %d body=%s", w.Code, w.Body.String())
	}
	var doc domain.Document
	e.data(w, &doc)
	return doc
}

// auditActions returns the audit actions recorded for the space.
func (e *testEnv) auditActions() []domain.AuditLog {
	e.t.Helper()
	logs, _, err := e.store.ListAuditLogs(context.Background(), e.space.ID, 100, 0)
	if err != nil {
		e.t.Fatalf("list audit logs: %v", err)
	}
	return logs
}

// usageRecords returns all billing usage records for the space.
func (e *testEnv) usageRecords() []domain.UsageRecord {
	e.t.Helper()
	sum, err := e.store.UsageSummary(context.Background(), e.space.ID,
		time.Now().Add(-24*time.Hour), time.Now().Add(time.Nanosecond), "Asia/Shanghai")
	if err != nil {
		e.t.Fatalf("usage summary: %v", err)
	}
	if sum == nil {
		return nil
	}
	return []domain.UsageRecord{}
}

// --- test doubles -------------------------------------------------------------

// failingEmbedder always fails with a normalized provider error.
type failingEmbedder struct {
	calls int
	err   error
}

func (f *failingEmbedder) Name() string    { return "hash" }
func (f *failingEmbedder) Model() string   { return "hash-ngram-384" }
func (f *failingEmbedder) Dimensions() int { return 384 }
func (f *failingEmbedder) Embed(ctx context.Context, texts []string) (*providers.EmbedResult, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return nil, &providers.Error{Provider: "hash", Message: "upstream unavailable", Retryable: true, Err: providers.ErrUnavailable}
}

// fakeSearch is an injectable search provider for URL-ingestion tests (no
// network). Fetch returns page or err.
type fakeSearch struct {
	page  *providers.FetchedPage
	err   error
	query string
}

func (f *fakeSearch) Name() string { return "mock" }
func (f *fakeSearch) Search(ctx context.Context, query string, limit int) ([]providers.SearchResult, error) {
	f.query = query
	return []providers.SearchResult{{
		Title:   "演示结果：关于「" + query + "」的资料",
		URL:     "https://example.com/demo?q=" + query,
		Snippet: "这是一条演示检索结果。",
		Source:  "test",
	}}, nil
}
func (f *fakeSearch) Fetch(ctx context.Context, rawURL string) (*providers.FetchedPage, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.page == nil {
		return nil, &providers.Error{Provider: "mock", Message: "no page configured"}
	}
	cp := *f.page
	cp.URL = rawURL
	return &cp, nil
}

// addOutsider creates a user with their own personal space (not a member of
// env.space), for cross-space isolation tests.
func (e *testEnv) addOutsider(email string) httpapi.AuthInfo {
	e.t.Helper()
	now := time.Now().UTC()
	u := &domain.User{ID: uuid.NewString(), Email: email, Name: "外部用户", CreatedAt: now}
	sp := &domain.Space{ID: uuid.NewString(), Name: "外部空间", Kind: domain.SpaceKindPersonal, Plan: domain.PlanFree, CreatedBy: u.ID, CreatedAt: now}
	if err := e.store.CreateUserWithSpace(context.Background(), u, sp, &domain.Membership{SpaceID: sp.ID, UserID: u.ID, Role: domain.RoleOwner, CreatedAt: now}); err != nil {
		e.t.Fatalf("create outsider: %v", err)
	}
	return httpapi.AuthInfo{UserID: u.ID, Email: u.Email, SpaceID: sp.ID, Role: domain.RoleOwner, SessionID: "sess_outsider"}
}
