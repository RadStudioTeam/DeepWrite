package aiapi

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"deepwrite/api/internal/config"
	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/providers"
	"deepwrite/api/internal/providers/llm"
	"deepwrite/api/internal/repo"
)

// --- fake LLMs for failure/cancellation tests --------------------------------

type failingLLM struct {
	err   error
	calls atomic.Int32
}

func (f *failingLLM) Name() string  { return "mock" }
func (f *failingLLM) Model() string { return "deepwrite-mock" }
func (f *failingLLM) Complete(ctx context.Context, req providers.ChatRequest) (*providers.ChatResult, error) {
	f.calls.Add(1)
	return nil, f.err
}
func (f *failingLLM) Stream(ctx context.Context, req providers.ChatRequest, onDelta providers.StreamHandler) (*providers.ChatResult, error) {
	f.calls.Add(1)
	return nil, f.err
}

type partialLLM struct {
	text string
	err  error
}

func (p *partialLLM) Name() string  { return "mock" }
func (p *partialLLM) Model() string { return "deepwrite-mock" }
func (p *partialLLM) Complete(ctx context.Context, req providers.ChatRequest) (*providers.ChatResult, error) {
	return nil, p.err
}
func (p *partialLLM) Stream(ctx context.Context, req providers.ChatRequest, onDelta providers.StreamHandler) (*providers.ChatResult, error) {
	if p.text != "" {
		if err := onDelta(p.text); err != nil {
			return nil, err
		}
	}
	return nil, p.err
}

func providerDownErr() error {
	return &providers.Error{Provider: "mock", Message: "upstream unavailable", Retryable: true, Err: providers.ErrUnavailable}
}

func (e *testEnv) monthUsageSummary() *domain.UsageSummary {
	e.t.Helper()
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		e.t.Fatalf("load tz: %v", err)
	}
	now := time.Now().In(loc)
	from := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
	sum, err := e.store.UsageSummary(context.Background(), e.space.ID, from.UTC(), time.Now().Add(time.Nanosecond).UTC(), "Asia/Shanghai")
	if err != nil {
		e.t.Fatalf("usage summary: %v", err)
	}
	return sum
}

// --- compose tests -----------------------------------------------------------

func TestComposeSSEWithRAG(t *testing.T) {
	env := newTestEnv(t)
	env.startWorker()
	kb := env.createKB("研究资料")
	note := env.createNoteSource(kb.ID, "注意力机制笔记",
		"注意力机制是 Transformer 模型的核心组件。它通过查询、键和值计算权重，使模型能够关注输入中的相关部分。多头注意力进一步提升了模型的表达能力，是理解大语言模型的关键。")
	env.waitSource(kb.ID, note.ID, 3*time.Second, domain.SourceReady)

	w := env.request(http.MethodPost, "/api/v1/ai/compose", map[string]any{
		"action":      "custom",
		"instruction": "请总结注意力机制的核心思想，并说明它的作用",
		"kb_ids":      []string{kb.ID},
		"max_tokens":  512,
	})
	env.expectStatus(w, http.StatusOK)
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("compose content-type = %q, want text/event-stream", ct)
	}
	events := parseSSE(t, w.Body.String())
	if len(events) < 3 {
		t.Fatalf("expected meta+delta+done, got %d events: %s", len(events), w.Body.String())
	}
	if events[0].Event != "meta" {
		t.Fatalf("first SSE event = %q, want meta", events[0].Event)
	}
	meta := events[0].Data
	runID, _ := meta["run_id"].(string)
	if runID == "" || meta["provider"] != "mock" || meta["model"] != "deepwrite-mock" || meta["demo_mode"] != true {
		t.Fatalf("unexpected meta: %+v", meta)
	}
	if v, ok := meta["conversation_id"]; !ok || v != nil {
		t.Fatalf("compose meta conversation_id must be null, got %v (present=%v)", v, ok)
	}
	if _, hasWarnings := meta["warnings"]; hasWarnings {
		t.Fatalf("unexpected warnings in meta: %+v", meta)
	}
	cits, _ := meta["citations"].([]any)
	if len(cits) == 0 {
		t.Fatalf("expected RAG citations, meta=%+v", meta)
	}
	firstCit, _ := cits[0].(map[string]any)
	if firstCit["index"] != float64(1) || firstCit["source_id"] != note.ID || firstCit["source_title"] != "注意力机制笔记" || firstCit["chunk_id"] == "" || firstCit["excerpt"] == "" {
		t.Fatalf("unexpected RAG citation: %+v", firstCit)
	}
	if _, hasURL := firstCit["url"]; hasURL {
		t.Fatalf("note citation must not carry url: %+v", firstCit)
	}

	text := streamText(events)
	if strings.TrimSpace(text) == "" {
		t.Fatalf("no delta text received")
	}
	if !strings.Contains(text, "[1]") {
		t.Fatalf("mock output should cite [1] when RAG sources exist; text=%q", text)
	}
	if strings.Contains(text, "（无）") {
		t.Fatalf("prompt artifacts leaked into output: %q", text)
	}

	dones := eventsByType(events, "done")
	if len(dones) != 1 {
		t.Fatalf("expected exactly one done event, got %d", len(dones))
	}
	done := dones[0].Data
	if done["run_id"] != runID {
		t.Fatalf("done run_id mismatch: %v vs %v", done["run_id"], runID)
	}
	usage, _ := done["usage"].(map[string]any)
	prompt := int(usage["prompt_tokens"].(float64))
	completion := int(usage["completion_tokens"].(float64))
	total := int(usage["total_tokens"].(float64))
	cost := int64(usage["cost_micros"].(float64))
	if prompt <= 0 || completion <= 0 || total != prompt+completion {
		t.Fatalf("bad usage: %+v", usage)
	}
	if want := int64(prompt*2 + completion*4); cost != want {
		t.Fatalf("cost_micros = %d, want %d (prompt*2+completion*4)", cost, want)
	}
	if _, ok := done["latency_ms"]; !ok {
		t.Fatalf("done missing latency_ms")
	}
	doneCits, _ := done["citations"].([]any)
	if len(doneCits) != len(cits) {
		t.Fatalf("done citations (%d) != meta citations (%d)", len(doneCits), len(cits))
	}
	if len(eventsByType(events, "error")) != 0 {
		t.Fatalf("unexpected error event")
	}

	// Run persisted with tokens, trace, snapshots and the request id as trace_id.
	run, err := env.store.GetRun(context.Background(), env.space.ID, runID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if run.Kind != "compose" || run.Status != domain.RunSucceeded || run.Provider != "mock" || run.Model != "deepwrite-mock" {
		t.Fatalf("unexpected run: %+v", run)
	}
	if run.PromptTokens != prompt || run.CompletionTokens != completion || run.TotalTokens != total || run.CostMicros != cost {
		t.Fatalf("run usage mismatch: %+v", run)
	}
	if run.TraceID != "req_test_1" {
		t.Fatalf("run trace_id = %q, want request id", run.TraceID)
	}
	if len(run.InputSnapshot) == 0 || len(run.OutputSnapshot) == 0 {
		t.Fatalf("run snapshots missing: input=%d output=%d", len(run.InputSnapshot), len(run.OutputSnapshot))
	}
	var outSnap map[string]any
	if err := json.Unmarshal(run.OutputSnapshot, &outSnap); err != nil || outSnap["text"] == "" {
		t.Fatalf("output snapshot = %s (%v)", string(run.OutputSnapshot), err)
	}
	spans := map[string]domain.TraceSpan{}
	for _, s := range run.Trace {
		spans[s.Name] = s
	}
	for _, name := range []string{"retrieve", "search", "generate", "persist"} {
		if _, ok := spans[name]; !ok {
			t.Fatalf("run trace missing %q span: %+v", name, run.Trace)
		}
	}
	if spans["retrieve"].Attributes["chunks"].(float64) < 1 {
		t.Fatalf("retrieve span should record chunks: %+v", spans["retrieve"])
	}

	// Usage: the compose call is metered once, plus the earlier ingestion
	// embedding usage (which shares its ingest run id). Query embedding and
	// retrieval are not metered.
	sum := env.monthUsageSummary()
	ingestTotal := env.ingestTokens()
	if ingestTotal <= 0 {
		t.Fatalf("expected metered embedding usage from ingestion")
	}
	if sum.TotalTokens != total+ingestTotal || sum.Runs != 2 {
		t.Fatalf("usage summary = %+v, want compose=%d + ingest=%d and runs=2", sum, total, ingestTotal)
	}
	if sum.CostMicros <= cost {
		t.Fatalf("usage cost %d should include compose cost %d plus embedding cost", sum.CostMicros, cost)
	}

	// Audit entry: identifiers only, never the prompt/instruction body.
	var composeAudit *domain.AuditLog
	for _, a := range env.auditActions() {
		if a.Action == "ai.compose" {
			cp := a
			composeAudit = &cp
		}
	}
	if composeAudit == nil {
		t.Fatalf("missing ai.compose audit log")
	}
	if composeAudit.Metadata["action"] != "custom" || composeAudit.Metadata["run_id"] != runID || composeAudit.Metadata["provider"] != "mock" || composeAudit.Metadata["tokens"] != float64(total) {
		t.Fatalf("unexpected audit metadata: %+v", composeAudit.Metadata)
	}
	auditJSON, _ := json.Marshal(composeAudit.Metadata)
	if strings.Contains(string(auditJSON), "注意力机制的核心思想") {
		t.Fatalf("audit metadata leaked the instruction/prompt: %s", auditJSON)
	}
	for _, forbidden := range []string{"prompt", "instruction", "text", "content_md", "content_tex"} {
		if _, ok := composeAudit.Metadata[forbidden]; ok {
			t.Fatalf("audit metadata has forbidden field %q: %+v", forbidden, composeAudit.Metadata)
		}
	}
}

func TestComposeWithWebSearch(t *testing.T) {
	env := newTestEnv(t)
	w := env.request(http.MethodPost, "/api/v1/ai/compose", map[string]any{
		"action":      "custom",
		"instruction": "讨论人工智能对高等教育的影响",
		"use_search":  true,
	})
	env.expectStatus(w, http.StatusOK)
	events := parseSSE(t, w.Body.String())
	meta := events[0].Data
	cits, _ := meta["citations"].([]any)
	if len(cits) == 0 {
		t.Fatalf("expected web citations, meta=%+v", meta)
	}
	for i, raw := range cits {
		cit := raw.(map[string]any)
		if int(cit["index"].(float64)) != i+1 {
			t.Fatalf("citation indexes must be 1-based contiguous: %+v", cits)
		}
		u, _ := cit["url"].(string)
		if !strings.HasPrefix(u, "https://example.com/") {
			t.Fatalf("web citation url = %q", u)
		}
		if title, _ := cit["source_title"].(string); !strings.Contains(title, "演示") {
			t.Fatalf("mock web result should be clearly labelled 演示: %q", title)
		}
		if _, hasSourceID := cit["source_id"]; hasSourceID {
			t.Fatalf("web citation must not carry source_id: %+v", cit)
		}
	}
	if len(cits) > 5 {
		t.Fatalf("expected up to 5 web results, got %d", len(cits))
	}
	text := streamText(events)
	if !strings.Contains(text, "[1]") {
		t.Fatalf("mock output should cite web sources: %q", text)
	}
	// Chat exposes search_used; compose meta carries no warnings when search works.
	if _, hasWarnings := meta["warnings"]; hasWarnings {
		t.Fatalf("unexpected warnings with working search: %+v", meta)
	}
}

func TestComposeValidationAndResourceErrors(t *testing.T) {
	env := newTestEnv(t)
	cases := []struct {
		name string
		body map[string]any
		want int
		code string
	}{
		{"bad action", map[string]any{"action": "translate", "text": "x"}, http.StatusBadRequest, "validation_error"},
		{"custom no instruction", map[string]any{"action": "custom"}, http.StatusBadRequest, "validation_error"},
		{"rewrite no text", map[string]any{"action": "rewrite", "instruction": "改得更简洁"}, http.StatusBadRequest, "validation_error"},
		{"polish no text", map[string]any{"action": "polish"}, http.StatusBadRequest, "validation_error"},
		{"continue empty", map[string]any{"action": "continue"}, http.StatusBadRequest, "validation_error"},
		{"outline empty", map[string]any{"action": "outline"}, http.StatusBadRequest, "validation_error"},
		{"instruction too long", map[string]any{"action": "custom", "instruction": strings.Repeat("长", 2001)}, http.StatusBadRequest, "validation_error"},
		{"text too long", map[string]any{"action": "rewrite", "text": strings.Repeat("长", 12001)}, http.StatusBadRequest, "validation_error"},
		{"context too long", map[string]any{"action": "continue", "context_before": strings.Repeat("长", 8001)}, http.StatusBadRequest, "validation_error"},
		{"max_tokens too small", map[string]any{"action": "continue", "context_before": "前文", "max_tokens": 10}, http.StatusBadRequest, "validation_error"},
		{"max_tokens too large", map[string]any{"action": "continue", "context_before": "前文", "max_tokens": 2001}, http.StatusBadRequest, "validation_error"},
		{"too many kb ids", map[string]any{"action": "custom", "instruction": "x", "kb_ids": []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11"}}, http.StatusBadRequest, "validation_error"},
		{"unknown kb", map[string]any{"action": "custom", "instruction": "x", "kb_ids": []string{"00000000-0000-0000-0000-000000000000"}}, http.StatusNotFound, "not_found"},
		{"unknown document", map[string]any{"action": "custom", "instruction": "x", "document_id": "00000000-0000-0000-0000-000000000000"}, http.StatusNotFound, "not_found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := env.request(http.MethodPost, "/api/v1/ai/compose", tc.body)
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d; body=%s", w.Code, tc.want, w.Body.String())
			}
			if ct := w.Header().Get("Content-Type"); strings.HasPrefix(ct, "text/event-stream") {
				t.Fatalf("validation error must be JSON, not SSE")
			}
			if code, _ := env.errorBody(w); code != tc.code {
				t.Fatalf("error code = %q, want %q", code, tc.code)
			}
		})
	}
	// Nothing was streamed or persisted for rejected requests.
	sum := env.monthUsageSummary()
	if sum.TotalTokens != 0 || sum.Runs != 0 {
		t.Fatalf("rejected requests were metered: %+v", sum)
	}
}

func TestComposeRateLimitAndConcurrency(t *testing.T) {
	t.Run("rate limit", func(t *testing.T) {
		env := newTestEnv(t, func(c *config.Config) { c.Quota.AIRatePerMinute = 2 })
		for i := 0; i < 2; i++ {
			w := env.request(http.MethodPost, "/api/v1/ai/compose", map[string]any{"action": "continue", "context_before": "人工智能正在改变教育。"})
			env.expectStatus(w, http.StatusOK)
		}
		w := env.request(http.MethodPost, "/api/v1/ai/compose", map[string]any{"action": "continue", "context_before": "人工智能正在改变教育。"})
		env.expectStatus(w, http.StatusTooManyRequests)
		if code, _ := env.errorBody(w); code != "rate_limited" {
			t.Fatalf("rate limit code = %q", code)
		}
		if ra := w.Header().Get("Retry-After"); ra == "" {
			t.Fatalf("429 must include Retry-After")
		}
		if ct := w.Header().Get("Content-Type"); strings.HasPrefix(ct, "text/event-stream") {
			t.Fatalf("rate limited response must be JSON")
		}
	})

	t.Run("concurrency slots", func(t *testing.T) {
		env := newTestEnv(t)
		// Occupy both slots for this user.
		for i := 0; i < 2; i++ {
			key := fmt.Sprintf("ai:slot:%s:%d", env.auth.UserID, i)
			ok, err := env.cache.SetNX(context.Background(), key, []byte("1"), time.Minute)
			if err != nil || !ok {
				t.Fatalf("seed slot %d: ok=%v err=%v", i, ok, err)
			}
		}
		w := env.request(http.MethodPost, "/api/v1/ai/compose", map[string]any{"action": "continue", "context_before": "人工智能正在改变教育。"})
		env.expectStatus(w, http.StatusTooManyRequests)
		if code, _ := env.errorBody(w); code != "rate_limited" {
			t.Fatalf("concurrency code = %q", code)
		}
		if ra := w.Header().Get("Retry-After"); ra == "" {
			t.Fatalf("concurrency 429 must include Retry-After")
		}
		// Free one slot -> request succeeds and the slot is released afterwards.
		if err := env.cache.Delete(context.Background(), fmt.Sprintf("ai:slot:%s:1", env.auth.UserID)); err != nil {
			t.Fatalf("release slot: %v", err)
		}
		w = env.request(http.MethodPost, "/api/v1/ai/compose", map[string]any{"action": "continue", "context_before": "人工智能正在改变教育。"})
		env.expectStatus(w, http.StatusOK)
		// Slot 1 (acquired by the request) is released; slot 0 is still held by
		// the test's seed and must not have been touched by the handler.
		if _, ok, _ := env.cache.Get(context.Background(), fmt.Sprintf("ai:slot:%s:1", env.auth.UserID)); ok {
			t.Fatalf("slot 1 was not released after the request")
		}
		if _, ok, _ := env.cache.Get(context.Background(), fmt.Sprintf("ai:slot:%s:0", env.auth.UserID)); !ok {
			t.Fatalf("pre-seeded slot 0 should still be held")
		}
	})
}

func TestComposeMonthlyQuota(t *testing.T) {
	env := newTestEnv(t)
	// Coarse check: usage already at the limit -> 402 before any work.
	env.cfg.Quota.MonthlyTokens = 100
	if err := env.store.InsertUsage(context.Background(), &domain.UsageRecord{
		ID: "seed-usage", SpaceID: env.space.ID, UserID: env.user.ID, RunID: "seed-run",
		Kind: "compose", Provider: "mock", Model: "deepwrite-mock", PromptTokens: 60, CompletionTokens: 40, TotalTokens: 100, CostMicros: 0, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("seed usage: %v", err)
	}
	w := env.request(http.MethodPost, "/api/v1/ai/compose", map[string]any{"action": "custom", "instruction": "写一段引言"})
	env.expectStatus(w, http.StatusPaymentRequired)
	if code, _ := env.errorBody(w); code != "quota_exceeded" {
		t.Fatalf("quota code = %q", code)
	}
	// Precise check: used < limit but prompt + max_tokens would exceed it.
	env.cfg.Quota.MonthlyTokens = 200 // used 100; estimate (prompt > 0 + default 800) > 100
	w = env.request(http.MethodPost, "/api/v1/ai/compose", map[string]any{"action": "custom", "instruction": "写一段引言"})
	env.expectStatus(w, http.StatusPaymentRequired)
	if code, _ := env.errorBody(w); code != "quota_exceeded" {
		t.Fatalf("precise quota code = %q", code)
	}
	if ct := w.Header().Get("Content-Type"); strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("quota failure must not start SSE")
	}
	// No new run was persisted for the rejected calls.
	totalRuns := env.countRuns()
	if totalRuns != 0 {
		t.Fatalf("rejected calls created %d runs", totalRuns)
	}
}

func (e *testEnv) countRuns() int {
	e.t.Helper()
	_, total, err := e.store.ListRuns(context.Background(), e.space.ID, repo.RunFilter{}, 100, 0)
	if err != nil {
		e.t.Fatalf("list runs: %v", err)
	}
	return total
}

func TestComposeProviderFailureAfterPartialDelta(t *testing.T) {
	env := newTestEnv(t)
	env.mod.llm = &partialLLM{text: "已经生成的部分内容", err: providerDownErr()}
	w := env.request(http.MethodPost, "/api/v1/ai/compose", map[string]any{"action": "continue", "context_before": "人工智能正在改变教育。"})
	env.expectStatus(w, http.StatusOK)
	events := parseSSE(t, w.Body.String())
	if events[0].Event != "meta" {
		t.Fatalf("first event = %q", events[0].Event)
	}
	txt := streamText(events)
	if txt != "已经生成的部分内容" {
		t.Fatalf("partial delta text = %q", txt)
	}
	errs := eventsByType(events, "error")
	if len(errs) != 1 {
		t.Fatalf("expected one error event, got %d: %s", len(errs), w.Body.String())
	}
	errObj := errs[0].Data["error"].(map[string]any)
	if errObj["code"] != "provider_unavailable" || errObj["message"] == "" {
		t.Fatalf("unexpected SSE error: %+v", errObj)
	}
	if len(eventsByType(events, "done")) != 0 {
		t.Fatalf("failed stream must not emit done")
	}
	runID := events[0].Data["run_id"].(string)
	run, err := env.store.GetRun(context.Background(), env.space.ID, runID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if run.Status != domain.RunFailed || run.Error != "模型服务暂时不可用，请稍后重试" || run.PromptTokens != 0 || run.CostMicros != 0 {
		t.Fatalf("unexpected failed run: %+v", run)
	}
	if sum := env.monthUsageSummary(); sum.TotalTokens != 0 || sum.Runs != 0 {
		t.Fatalf("failed run must not be metered: %+v", sum)
	}
	foundAudit := false
	for _, a := range env.auditActions() {
		if a.Action == "ai.compose" && a.Metadata["status"] == "failed" && a.Metadata["run_id"] == runID {
			foundAudit = true
		}
	}
	if !foundAudit {
		t.Fatalf("missing failed ai.compose audit")
	}
}

// TestComposeClientDisconnect exercises a real HTTP connection: the client
// cancels after the first delta; the handler must stop the provider, finalize
// the run as cancelled, release the slot and not meter usage.
func TestComposeClientDisconnect(t *testing.T) {
	env := newTestEnv(t)
	// Slow mock so the cancel lands mid-stream.
	env.mod.llm = llm.NewMockWithOptions(llm.MockOptions{Model: "deepwrite-mock", ChunkRunes: 4, Delay: 25 * time.Millisecond})
	srv := httptest.NewServer(env.router)
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	body := strings.NewReader(`{"action":"continue","context_before":"人工智能正在改变教育。","max_tokens":128}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/api/v1/ai/compose", body)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d body=%s", resp.StatusCode, b)
	}
	// Read until the first delta, then disconnect.
	sc := bufio.NewScanner(resp.Body)
	var runID string
	gotDelta := false
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "data: ") {
			var payload map[string]any
			if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &payload) == nil {
				if id, ok := payload["run_id"].(string); ok && runID == "" {
					runID = id
				}
			}
		}
		if strings.HasPrefix(line, "event: delta") {
			gotDelta = true
			cancel()
			break
		}
	}
	if runID == "" || !gotDelta {
		_ = resp.Body.Close()
		t.Fatalf("did not observe meta+delta before disconnect (runID=%q gotDelta=%v)", runID, gotDelta)
	}
	_ = resp.Body.Close()
	cancel()

	waitFor(t, 5*time.Second, func() bool {
		run, err := env.store.GetRun(context.Background(), env.space.ID, runID)
		return err == nil && run.Status == domain.RunCancelled
	})
	run, _ := env.store.GetRun(context.Background(), env.space.ID, runID)
	if run.Error == "" {
		t.Fatalf("cancelled run should record an error/trace reason")
	}
	if run.PromptTokens != 0 || run.CostMicros != 0 {
		t.Fatalf("cancelled run must not be metered: %+v", run)
	}
	if sum := env.monthUsageSummary(); sum.TotalTokens != 0 || sum.Runs != 0 {
		t.Fatalf("cancelled run must not appear in usage: %+v", sum)
	}
	// The concurrency slot is released once the handler returns.
	waitFor(t, 3*time.Second, func() bool {
		for i := 0; i < 2; i++ {
			key := fmt.Sprintf("ai:slot:%s:%d", env.auth.UserID, i)
			if _, ok, _ := env.cache.Get(context.Background(), key); ok {
				return false
			}
		}
		return true
	})
	found := false
	for _, a := range env.auditActions() {
		if a.Action == "ai.compose" && a.Metadata["status"] == "cancelled" && a.Metadata["run_id"] == runID {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing cancelled ai.compose audit")
	}
}

// --- chat tests --------------------------------------------------------------

func TestChatConversationFlow(t *testing.T) {
	env := newTestEnv(t)
	env.startWorker()
	kb := env.createKB("研究资料")
	note := env.createNoteSource(kb.ID, "注意力机制笔记",
		"注意力机制是 Transformer 模型的核心组件。它通过查询、键和值计算权重。多头注意力提升了表达能力。")
	env.waitSource(kb.ID, note.ID, 3*time.Second, domain.SourceReady)

	// First turn: new conversation, RAG, title from first 40 chars.
	msg := "请解释注意力机制的核心思想，并说明多头注意力的作用。"
	w := env.request(http.MethodPost, "/api/v1/ai/chat", map[string]any{"message": msg, "kb_ids": []string{kb.ID}})
	env.expectStatus(w, http.StatusOK)
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("chat content-type = %q", ct)
	}
	events := parseSSE(t, w.Body.String())
	meta := events[0].Data
	convID := meta["conversation_id"].(string)
	runID := meta["run_id"].(string)
	userMsgID := meta["user_message_id"].(string)
	assistantMsgID := meta["assistant_message_id"].(string)
	if convID == "" || runID == "" || userMsgID == "" || assistantMsgID == "" {
		t.Fatalf("meta missing ids: %+v", meta)
	}
	if meta["demo_mode"] != true || meta["provider"] != "mock" || meta["model"] != "deepwrite-mock" || meta["search_used"] != false {
		t.Fatalf("unexpected chat meta: %+v", meta)
	}
	cits, _ := meta["citations"].([]any)
	if len(cits) == 0 {
		t.Fatalf("expected RAG citations in chat meta: %+v", meta)
	}
	text := streamText(events)
	if strings.TrimSpace(text) == "" || !strings.Contains(text, "[1]") {
		t.Fatalf("unexpected assistant text: %q", text)
	}
	dones := eventsByType(events, "done")
	if len(dones) != 1 {
		t.Fatalf("expected one done, got %d", len(dones))
	}
	done := dones[0].Data
	if done["run_id"] != runID || done["conversation_id"] != convID || done["assistant_message_id"] != assistantMsgID {
		t.Fatalf("done ids mismatch: %+v", done)
	}
	usage := done["usage"].(map[string]any)
	if int(usage["prompt_tokens"].(float64)) <= 0 || int(usage["completion_tokens"].(float64)) <= 0 {
		t.Fatalf("bad chat usage: %+v", usage)
	}
	// The assistant message was persisted before done, with citations and run id.
	w = env.request(http.MethodGet, "/api/v1/conversations/"+convID, nil)
	env.expectStatus(w, http.StatusOK)
	var detail struct {
		ID           string           `json:"id"`
		Title        string           `json:"title"`
		MessageCount int              `json:"message_count"`
		Messages     []domain.Message `json:"messages"`
	}
	env.data(w, &detail)
	if detail.Title != msg || detail.MessageCount != 2 || len(detail.Messages) != 2 {
		t.Fatalf("unexpected conversation detail: %+v", detail)
	}
	if detail.Messages[0].ID != userMsgID || detail.Messages[0].Role != "user" || detail.Messages[0].Content != msg {
		t.Fatalf("unexpected user message: %+v", detail.Messages[0])
	}
	asst := detail.Messages[1]
	if asst.ID != assistantMsgID || asst.Role != "assistant" || asst.Content != text || asst.RunID != runID {
		t.Fatalf("unexpected assistant message: %+v", asst)
	}
	if len(asst.Citations) != len(cits) || asst.Citations[0].SourceID != note.ID {
		t.Fatalf("assistant citations not persisted: %+v", asst.Citations)
	}

	// Run row: chat kind, succeeds, tokens equal done usage, conversation id set.
	run, err := env.store.GetRun(context.Background(), env.space.ID, runID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if run.Kind != "chat" || run.Status != domain.RunSucceeded || run.ConversationID != convID {
		t.Fatalf("unexpected chat run: %+v", run)
	}
	if run.PromptTokens != int(usage["prompt_tokens"].(float64)) || run.CompletionTokens != int(usage["completion_tokens"].(float64)) {
		t.Fatalf("chat run usage mismatch: %+v vs %+v", run, usage)
	}
	if run.TraceID != "req_test_1" {
		t.Fatalf("chat trace_id = %q", run.TraceID)
	}
	names := map[string]bool{}
	for _, s := range run.Trace {
		names[s.Name] = true
	}
	for _, want := range []string{"retrieve", "search", "generate", "persist"} {
		if !names[want] {
			t.Fatalf("chat run trace missing %q: %+v", want, run.Trace)
		}
	}

	// Conversation list: only own, newest first, message_count filled.
	w = env.request(http.MethodGet, "/api/v1/conversations", nil)
	env.expectStatus(w, http.StatusOK)
	var list struct {
		Items  []domain.Conversation `json:"items"`
		Total  int                   `json:"total"`
		Limit  int                   `json:"limit"`
		Offset int                   `json:"offset"`
	}
	env.data(w, &list)
	if list.Total != 1 || len(list.Items) != 1 || list.Items[0].ID != convID || list.Items[0].MessageCount != 2 {
		t.Fatalf("unexpected conversation list: %+v", list)
	}

	// Second turn with conversation_id: history retained; 4 messages ascending.
	w = env.request(http.MethodPost, "/api/v1/ai/chat", map[string]any{"conversation_id": convID, "message": "它有哪些常见变体？"})
	env.expectStatus(w, http.StatusOK)
	events2 := parseSSE(t, w.Body.String())
	meta2 := events2[0].Data
	if meta2["conversation_id"] != convID {
		t.Fatalf("second turn conversation id = %v", meta2["conversation_id"])
	}
	if meta2["search_used"] != false {
		t.Fatalf("search_used should be false without use_search")
	}
	env.expectStatus(env.request(http.MethodGet, "/api/v1/conversations/"+convID, nil), http.StatusOK)
	w = env.request(http.MethodGet, "/api/v1/conversations/"+convID, nil)
	var detail2 struct {
		Messages []domain.Message `json:"messages"`
	}
	env.data(w, &detail2)
	if len(detail2.Messages) != 4 {
		t.Fatalf("expected 4 messages after second turn, got %d", len(detail2.Messages))
	}
	roles := []string{detail2.Messages[0].Role, detail2.Messages[1].Role, detail2.Messages[2].Role, detail2.Messages[3].Role}
	if strings.Join(roles, ",") != "user,assistant,user,assistant" {
		t.Fatalf("message roles = %v", roles)
	}

	// Third turn with web search: meta.search_used true and web citations URLs.
	w = env.request(http.MethodPost, "/api/v1/ai/chat", map[string]any{"conversation_id": convID, "message": "高等教育如何应对人工智能？", "use_search": true})
	env.expectStatus(w, http.StatusOK)
	events3 := parseSSE(t, w.Body.String())
	meta3 := events3[0].Data
	if meta3["search_used"] != true {
		t.Fatalf("search_used should be true: %+v", meta3)
	}
	hasWebURL := false
	for _, raw := range meta3["citations"].([]any) {
		if u, _ := raw.(map[string]any)["url"].(string); strings.HasPrefix(u, "https://example.com/") {
			hasWebURL = true
		}
	}
	if !hasWebURL {
		t.Fatalf("expected web citation url in chat meta: %+v", meta3["citations"])
	}

	// Audit ai.chat exists with no prompt body.
	foundAudit := false
	for _, a := range env.auditActions() {
		if a.Action == "ai.chat" && a.Metadata["run_id"] == runID {
			foundAudit = true
			aj, _ := json.Marshal(a.Metadata)
			if strings.Contains(string(aj), "注意力机制的核心思想") {
				t.Fatalf("audit leaked chat message: %s", aj)
			}
			if _, hasMsg := a.Metadata["message"]; hasMsg {
				t.Fatalf("audit metadata must not include message")
			}
		}
	}
	if !foundAudit {
		t.Fatalf("missing ai.chat audit")
	}

	// Usage: 3 successful chat runs plus the ingestion embedding usage row;
	// retrieval/query embeddings are not metered.
	chatTotal := 0
	for _, evs := range [][]sseEvent{events, events2, events3} {
		ds := eventsByType(evs, "done")
		if len(ds) != 1 {
			t.Fatalf("expected one done event per turn")
		}
		chatTotal += int(ds[0].Data["usage"].(map[string]any)["total_tokens"].(float64))
	}
	sum := env.monthUsageSummary()
	ingestTotal := env.ingestTokens()
	if ingestTotal <= 0 || sum.Runs != 4 || sum.TotalTokens != chatTotal+ingestTotal {
		t.Fatalf("unexpected usage summary after 3 chat runs: %+v (chat=%d ingest=%d)", sum, chatTotal, ingestTotal)
	}
	if sum.CompletionTokens <= 0 || sum.PromptTokens <= 0 || sum.CostMicros <= 0 {
		t.Fatalf("usage should include prompt+completion+cost: %+v", sum)
	}

	// Patch title.
	w = env.request(http.MethodPatch, "/api/v1/conversations/"+convID, map[string]any{"title": "注意力机制讨论"})
	env.expectStatus(w, http.StatusOK)
	var renamed domain.Conversation
	env.data(w, &renamed)
	if renamed.Title != "注意力机制讨论" {
		t.Fatalf("title not updated: %+v", renamed)
	}
	env.expectStatus(env.request(http.MethodPatch, "/api/v1/conversations/"+convID, map[string]any{"title": "  "}), http.StatusBadRequest)

	// Ownership: another member of the same space cannot read/patch/delete/continue it.
	member := env.addMember("member@example.com")
	env.expectStatus(env.requestAs(member, http.MethodGet, "/api/v1/conversations/"+convID, nil), http.StatusNotFound)
	env.expectStatus(env.requestAs(member, http.MethodPatch, "/api/v1/conversations/"+convID, map[string]any{"title": "偷改"}), http.StatusNotFound)
	env.expectStatus(env.requestAs(member, http.MethodDelete, "/api/v1/conversations/"+convID, nil), http.StatusNotFound)
	w = env.requestAs(member, http.MethodPost, "/api/v1/ai/chat", map[string]any{"conversation_id": convID, "message": "越权提问"})
	env.expectStatus(w, http.StatusNotFound)
	if ct := w.Header().Get("Content-Type"); strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("foreign conversation must fail before SSE")
	}
	// The foreign user's list is empty; own list still has the conversation.
	w = env.requestAs(member, http.MethodGet, "/api/v1/conversations", nil)
	env.expectStatus(w, http.StatusOK)
	var memberList struct {
		Items []domain.Conversation `json:"items"`
		Total int                   `json:"total"`
	}
	env.data(w, &memberList)
	if memberList.Total != 0 {
		t.Fatalf("member sees %d conversations", memberList.Total)
	}
	// A foreign user cannot reference another space's KB either.
	outsider := env.addOutsider("outsider@example.com")
	env.expectStatus(env.requestAs(outsider, http.MethodPost, "/api/v1/ai/chat", map[string]any{"message": "hi", "kb_ids": []string{kb.ID}}), http.StatusNotFound)

	// Delete conversation.
	w = env.request(http.MethodDelete, "/api/v1/conversations/"+convID, nil)
	env.expectStatus(w, http.StatusNoContent)
	env.expectStatus(env.request(http.MethodGet, "/api/v1/conversations/"+convID, nil), http.StatusNotFound)
	env.expectStatus(env.request(http.MethodDelete, "/api/v1/conversations/"+convID, nil), http.StatusNotFound)
}

func TestConversationCRUDAndTitleTruncation(t *testing.T) {
	env := newTestEnv(t)
	// POST /conversations with default title.
	w := env.request(http.MethodPost, "/api/v1/conversations", map[string]any{})
	env.expectStatus(w, http.StatusCreated)
	var conv domain.Conversation
	env.data(w, &conv)
	if conv.Title != "新对话" || conv.UserID != env.user.ID || conv.SpaceID != env.space.ID {
		t.Fatalf("unexpected created conversation: %+v", conv)
	}
	// POST with explicit title and validation.
	w = env.request(http.MethodPost, "/api/v1/conversations", map[string]any{"title": "文献综述"})
	env.expectStatus(w, http.StatusCreated)
	env.expectStatus(env.request(http.MethodPost, "/api/v1/conversations", map[string]any{"title": strings.Repeat("长", 161)}), http.StatusBadRequest)

	// New chat conversation title = first 40 chars of the message (rune-safe).
	msg := strings.Repeat("研", 45) + "究问题"
	w = env.request(http.MethodPost, "/api/v1/ai/chat", map[string]any{"message": msg})
	env.expectStatus(w, http.StatusOK)
	events := parseSSE(t, w.Body.String())
	convID := events[0].Data["conversation_id"].(string)
	w = env.request(http.MethodGet, "/api/v1/conversations/"+convID, nil)
	env.expectStatus(w, http.StatusOK)
	var detail struct {
		Title string `json:"title"`
	}
	env.data(w, &detail)
	if want := strings.Repeat("研", 40); detail.Title != want {
		t.Fatalf("auto title = %q (runes=%d), want first 40 runes", detail.Title, len([]rune(detail.Title)))
	}

	// Pagination and ordering: newest updated first.
	w = env.request(http.MethodGet, "/api/v1/conversations?limit=2&offset=0", nil)
	env.expectStatus(w, http.StatusOK)
	var page struct {
		Items  []domain.Conversation `json:"items"`
		Total  int                   `json:"total"`
		Limit  int                   `json:"limit"`
		Offset int                   `json:"offset"`
	}
	env.data(w, &page)
	if page.Total != 3 || len(page.Items) != 2 || page.Limit != 2 {
		t.Fatalf("unexpected conversation page: %+v", page)
	}
	if page.Items[0].ID != convID {
		t.Fatalf("newest updated conversation should be first, got %s", page.Items[0].ID)
	}
	// Limit clamps to 100.
	env.data(env.request(http.MethodGet, "/api/v1/conversations?limit=500", nil), &page)
	if page.Limit != 100 {
		t.Fatalf("limit not clamped: %d", page.Limit)
	}
	// Deleting one conversation leaves the others.
	env.expectStatus(env.request(http.MethodDelete, "/api/v1/conversations/"+conv.ID, nil), http.StatusNoContent)
	w = env.request(http.MethodGet, "/api/v1/conversations", nil)
	env.expectStatus(w, http.StatusOK)
	env.data(w, &page)
	if page.Total != 2 {
		t.Fatalf("total after delete = %d, want 2", page.Total)
	}
}

func TestChatProviderErrors(t *testing.T) {
	t.Run("failure before any delta", func(t *testing.T) {
		env := newTestEnv(t)
		env.mod.llm = &failingLLM{err: providerDownErr()}
		w := env.request(http.MethodPost, "/api/v1/ai/chat", map[string]any{"message": "研究问题一"})
		env.expectStatus(w, http.StatusOK)
		events := parseSSE(t, w.Body.String())
		if events[0].Event != "meta" {
			t.Fatalf("first event = %q", events[0].Event)
		}
		meta := events[0].Data
		convID := meta["conversation_id"].(string)
		runID := meta["run_id"].(string)
		if len(streamText(events)) != 0 {
			t.Fatalf("no delta expected")
		}
		errs := eventsByType(events, "error")
		if len(errs) != 1 || errs[0].Data["error"].(map[string]any)["code"] != "provider_unavailable" {
			t.Fatalf("unexpected error events: %+v", errs)
		}
		if len(eventsByType(events, "done")) != 0 {
			t.Fatalf("failed chat must not emit done")
		}
		// User message persisted; no assistant message; run failed; no usage.
		w = env.request(http.MethodGet, "/api/v1/conversations/"+convID, nil)
		env.expectStatus(w, http.StatusOK)
		var detail struct {
			Messages []domain.Message `json:"messages"`
		}
		env.data(w, &detail)
		if len(detail.Messages) != 1 || detail.Messages[0].Role != "user" {
			t.Fatalf("unexpected messages after pre-delta failure: %+v", detail.Messages)
		}
		run, err := env.store.GetRun(context.Background(), env.space.ID, runID)
		if err != nil {
			t.Fatalf("get run: %v", err)
		}
		if run.Status != domain.RunFailed || run.Error == "" || run.TotalTokens != 0 {
			t.Fatalf("unexpected failed chat run: %+v", run)
		}
		if sum := env.monthUsageSummary(); sum.TotalTokens != 0 || sum.Runs != 0 {
			t.Fatalf("failed chat was metered: %+v", sum)
		}
	})

	t.Run("failure after partial delta persists partial assistant message", func(t *testing.T) {
		env := newTestEnv(t)
		env.mod.llm = &partialLLM{text: "这是已经生成的部分回答。", err: providerDownErr()}
		w := env.request(http.MethodPost, "/api/v1/ai/chat", map[string]any{"message": "研究问题二"})
		env.expectStatus(w, http.StatusOK)
		events := parseSSE(t, w.Body.String())
		meta := events[0].Data
		convID := meta["conversation_id"].(string)
		runID := meta["run_id"].(string)
		assistantMsgID := meta["assistant_message_id"].(string)
		if streamText(events) != "这是已经生成的部分回答。" {
			t.Fatalf("partial delta = %q", streamText(events))
		}
		if len(eventsByType(events, "error")) != 1 {
			t.Fatalf("expected one error event")
		}
		w = env.request(http.MethodGet, "/api/v1/conversations/"+convID, nil)
		env.expectStatus(w, http.StatusOK)
		var detail struct {
			Messages []domain.Message `json:"messages"`
		}
		env.data(w, &detail)
		if len(detail.Messages) != 2 {
			t.Fatalf("expected user+partial assistant messages, got %d", len(detail.Messages))
		}
		asst := detail.Messages[1]
		if asst.ID != assistantMsgID || asst.Role != "assistant" || asst.Content != "这是已经生成的部分回答。" || asst.RunID != runID {
			t.Fatalf("unexpected partial assistant message: %+v", asst)
		}
		run, _ := env.store.GetRun(context.Background(), env.space.ID, runID)
		if run.Status != domain.RunFailed || run.TotalTokens != 0 {
			t.Fatalf("unexpected failed run: %+v", run)
		}
		if sum := env.monthUsageSummary(); sum.TotalTokens != 0 || sum.Runs != 0 {
			t.Fatalf("partial-failed chat was metered: %+v", sum)
		}
	})

	t.Run("chat validation", func(t *testing.T) {
		env := newTestEnv(t)
		env.expectStatus(env.request(http.MethodPost, "/api/v1/ai/chat", map[string]any{"message": "   "}), http.StatusBadRequest)
		env.expectStatus(env.request(http.MethodPost, "/api/v1/ai/chat", map[string]any{"message": strings.Repeat("长", 8001)}), http.StatusBadRequest)
		env.expectStatus(env.request(http.MethodPost, "/api/v1/ai/chat", map[string]any{"message": "hi", "kb_ids": []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11"}}), http.StatusBadRequest)
		env.expectStatus(env.request(http.MethodPost, "/api/v1/ai/chat", map[string]any{"message": "hi", "conversation_id": "00000000-0000-0000-0000-000000000000"}), http.StatusNotFound)
	})
}

func TestChatSearchFailureDegradesWithWarning(t *testing.T) {
	env := newTestEnv(t)
	env.mod.search = failingSearch{err: &providers.Error{Provider: "mock", Message: "search down", Err: providers.ErrUnavailable}}
	w := env.request(http.MethodPost, "/api/v1/ai/chat", map[string]any{"message": "人工智能与教育", "use_search": true})
	env.expectStatus(w, http.StatusOK)
	events := parseSSE(t, w.Body.String())
	meta := events[0].Data
	if meta["search_used"] != false {
		t.Fatalf("search_used should be false on failure: %+v", meta)
	}
	warns, _ := meta["warnings"].([]any)
	if len(warns) == 0 {
		t.Fatalf("expected a search warning in meta: %+v", meta)
	}
	if len(eventsByType(events, "done")) != 1 {
		t.Fatalf("search failure must not fail the chat")
	}
	if strings.TrimSpace(streamText(events)) == "" {
		t.Fatalf("chat produced no text after search failure")
	}
}

type failingSearch struct{ err error }

func (f failingSearch) Name() string { return "mock" }
func (f failingSearch) Search(ctx context.Context, query string, limit int) ([]providers.SearchResult, error) {
	return nil, f.err
}
func (f failingSearch) Fetch(ctx context.Context, rawURL string) (*providers.FetchedPage, error) {
	return nil, f.err
}

// ingestTokens sums the tokens of ingest runs (the embedding usage rows share
// the ingest run id), used to reconcile usage summaries in RAG tests.
func (e *testEnv) ingestTokens() int {
	e.t.Helper()
	runs, _, err := e.store.ListRuns(context.Background(), e.space.ID, repo.RunFilter{Kind: "ingest"}, 50, 0)
	if err != nil {
		e.t.Fatalf("list ingest runs: %v", err)
	}
	total := 0
	for _, r := range runs {
		total += r.TotalTokens
	}
	return total
}

// TestChatClientDisconnect exercises cancellation mid-stream for chat: the
// run is finalized as cancelled, the slot is released, no usage is metered and
// any partial assistant text is preserved for conversation reload.
func TestChatClientDisconnect(t *testing.T) {
	env := newTestEnv(t)
	env.mod.llm = llm.NewMockWithOptions(llm.MockOptions{Model: "deepwrite-mock", ChunkRunes: 4, Delay: 25 * time.Millisecond})
	srv := httptest.NewServer(env.router)
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	body := strings.NewReader(`{"message":"请详细解释注意力机制的原理与应用场景"}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/api/v1/ai/chat", body)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d body=%s", resp.StatusCode, b)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	var runID, convID string
	gotDelta := false
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "data: ") {
			var payload map[string]any
			if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &payload) == nil {
				if id, ok := payload["run_id"].(string); ok && runID == "" {
					runID = id
				}
				if id, ok := payload["conversation_id"].(string); ok && convID == "" {
					convID = id
				}
			}
		}
		if strings.HasPrefix(line, "event: delta") {
			gotDelta = true
			cancel()
			break
		}
	}
	if runID == "" || convID == "" || !gotDelta {
		_ = resp.Body.Close()
		t.Fatalf("did not observe meta+delta before disconnect (run=%q conv=%q delta=%v)", runID, convID, gotDelta)
	}
	_ = resp.Body.Close()
	cancel()

	waitFor(t, 5*time.Second, func() bool {
		run, err := env.store.GetRun(context.Background(), env.space.ID, runID)
		return err == nil && run.Status == domain.RunCancelled
	})
	run, _ := env.store.GetRun(context.Background(), env.space.ID, runID)
	if run.Kind != "chat" || run.ConversationID != convID || run.PromptTokens != 0 || run.CostMicros != 0 {
		t.Fatalf("unexpected cancelled chat run: %+v", run)
	}
	if sum := env.monthUsageSummary(); sum.TotalTokens != 0 || sum.Runs != 0 {
		t.Fatalf("cancelled chat was metered: %+v", sum)
	}
	// The conversation exists with the user turn and, if any text streamed, a
	// partial assistant message carrying the run id.
	waitFor(t, 2*time.Second, func() bool {
		msgs, err := env.store.ListMessages(context.Background(), convID)
		if err != nil {
			return false
		}
		if len(msgs) == 0 || msgs[0].Role != "user" {
			return false
		}
		if len(msgs) >= 2 {
			return msgs[1].Role == "assistant" && msgs[1].RunID == runID && msgs[1].Content != ""
		}
		return false
	})
	// Slots are released after the handler returns.
	waitFor(t, 3*time.Second, func() bool {
		for i := 0; i < 2; i++ {
			key := fmt.Sprintf("ai:slot:%s:%d", env.auth.UserID, i)
			if _, ok, _ := env.cache.Get(context.Background(), key); ok {
				return false
			}
		}
		return true
	})
	found := false
	for _, a := range env.auditActions() {
		if a.Action == "ai.chat" && a.Metadata["status"] == "cancelled" && a.Metadata["run_id"] == runID {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing cancelled ai.chat audit")
	}
}

// TestComposeSearchFailureContinuesWithWarning covers best-effort web search on
// compose: the stream still succeeds and meta carries a warning.
func TestComposeSearchFailureContinuesWithWarning(t *testing.T) {
	env := newTestEnv(t)
	env.mod.search = failingSearch{err: &providers.Error{Provider: "mock", Message: "search down", Err: providers.ErrUnavailable}}
	w := env.request(http.MethodPost, "/api/v1/ai/compose", map[string]any{"action": "custom", "instruction": "写一段引言", "use_search": true})
	env.expectStatus(w, http.StatusOK)
	events := parseSSE(t, w.Body.String())
	meta := events[0].Data
	warns, _ := meta["warnings"].([]any)
	if len(warns) == 0 {
		t.Fatalf("expected a search warning in compose meta: %+v", meta)
	}
	if cits, _ := meta["citations"].([]any); len(cits) != 0 {
		t.Fatalf("search failure should yield no web citations, got %+v", cits)
	}
	if len(eventsByType(events, "done")) != 1 || strings.TrimSpace(streamText(events)) == "" {
		t.Fatalf("compose should still produce a draft after search failure")
	}
}
