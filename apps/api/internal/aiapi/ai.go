package aiapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/httpapi"
	"deepwrite/api/internal/providers"
	"deepwrite/api/internal/service/rag"
	"deepwrite/api/internal/service/writing"
)

// registerAIRoutes mounts /ai.
func (m *Module) registerAIRoutes(auth *gin.RouterGroup) {
	g := auth.Group("/ai")
	g.POST("/compose", m.aiCompose)
	g.POST("/chat", m.aiChat)
}

type composeRequest struct {
	Action        string   `json:"action"`
	Instruction   string   `json:"instruction"`
	Text          string   `json:"text"`
	ContextBefore string   `json:"context_before"`
	ContextAfter  string   `json:"context_after"`
	DocumentID    string   `json:"document_id"`
	KBIDs         []string `json:"kb_ids"`
	UseSearch     bool     `json:"use_search"`
	MaxTokens     int      `json:"max_tokens"`
}

type chatRequest struct {
	ConversationID string   `json:"conversation_id"`
	Message        string   `json:"message"`
	KBIDs          []string `json:"kb_ids"`
	UseSearch      bool     `json:"use_search"`
}

// errEmptyCompletion means the provider finished without producing text.
var errEmptyCompletion = errors.New("ai: model returned no content")

// --- rate limit / concurrency / quota ---------------------------------------

// aiPreflight enforces the per-user AI rate limit (default 20/min) and the
// per-user concurrent generation slots (default 2, held with SetNX for up to
// 3 minutes). It returns a release function for the acquired slot. On failure
// it writes the JSON error (429 with Retry-After) and returns ok=false.
func (m *Module) aiPreflight(c *gin.Context, auth httpapi.AuthInfo) (func(), bool) {
	ctx := c.Request.Context()
	// Rate limit: fixed 1-minute window counter per user.
	limit := m.cfg.Quota.AIRatePerMinute
	if limit <= 0 {
		limit = 20
	}
	rateKey := "ai:rate:" + auth.UserID
	n, err := m.cache.Incr(ctx, rateKey, time.Minute)
	if err != nil {
		m.logger.Warn("ai rate limit cache error", "error", err)
	} else if n > int64(limit) {
		retry := 60
		if ttl, terr := m.cache.TTL(ctx, rateKey); terr == nil && ttl > 0 {
			retry = int(math.Ceil(ttl.Seconds()))
			if retry < 1 {
				retry = 1
			}
		}
		httpapi.WriteError(c, httpapi.TooManyRequests("AI 请求过于频繁，请稍后再试", retry))
		return nil, false
	}

	// Concurrency: N slots per user, each held with SetNX + TTL; released at
	// the end of the request (including failures and client disconnects).
	maxRuns := m.cfg.Quota.MaxConcurrentRuns
	if maxRuns <= 0 {
		maxRuns = 2
	}
	var acquired []string
	for i := 0; i < maxRuns; i++ {
		slot := fmt.Sprintf("ai:slot:%s:%d", auth.UserID, i)
		ok, serr := m.cache.SetNX(ctx, slot, []byte("1"), 3*time.Minute)
		if serr != nil {
			m.logger.Warn("ai run slot cache error", "error", serr)
			// Degrade open: release any slots we already hold so they do not
			// leak, and proceed without a slot.
			m.releaseSlots(acquired)
			return func() {}, true
		}
		if ok {
			acquired = append(acquired, slot)
			break
		}
	}
	if len(acquired) == 0 {
		httpapi.WriteError(c, httpapi.TooManyRequests("同时进行的 AI 生成过多，请稍后再试", 5))
		return nil, false
	}
	return func() { m.releaseSlots(acquired) }, true
}

func (m *Module) releaseSlots(slots []string) {
	if len(slots) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, slot := range slots {
		_ = m.cache.Delete(ctx, slot)
	}
}

// monthUsage returns the space's month-to-date token usage and enforces the
// coarse monthly quota (used >= limit). It writes 402/500 and returns ok=false
// on failure.
func (m *Module) monthUsage(c *gin.Context, auth httpapi.AuthInfo) (int, bool) {
	ctx := c.Request.Context()
	loc, err := time.LoadLocation(m.cfg.App.Timezone)
	if err != nil || loc == nil {
		loc = time.UTC
	}
	now := time.Now().In(loc)
	from := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
	to := time.Now().Add(time.Nanosecond)
	summary, err := m.store.UsageSummary(ctx, auth.SpaceID, from.UTC(), to.UTC(), m.cfg.App.Timezone)
	if err != nil {
		httpapi.WriteError(c, httpapi.Internal(err))
		return 0, false
	}
	used := 0
	if summary != nil {
		used = summary.TotalTokens
	}
	if limit := m.cfg.Quota.MonthlyTokens; limit > 0 && used >= limit {
		httpapi.WriteError(c, httpapi.QuotaExceeded("本月模型用量额度已用完，请下月再试或联系管理员"))
		return used, false
	}
	return used, true
}

// normalizeKBIDs trims, drops empties and dedupes KB ids, preserving order.
func normalizeKBIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// validateKBSelection verifies every selected KB belongs to the active space.
// Unknown/foreign KB ids become 404 before any stream starts.
func (m *Module) validateKBSelection(c *gin.Context, auth httpapi.AuthInfo, kbIDs []string) ([]string, bool) {
	if len(kbIDs) == 0 {
		return nil, true
	}
	ctx := c.Request.Context()
	out := make([]string, 0, len(kbIDs))
	for _, id := range kbIDs {
		if _, err := m.store.GetKnowledgeBase(ctx, auth.SpaceID, id); err != nil {
			httpapi.WriteError(c, err)
			return nil, false
		}
		out = append(out, id)
	}
	return out, true
}

func (m *Module) searchLimit() int {
	n := m.cfg.Search.MaxResults
	if n <= 0 {
		n = 5
	}
	if n > 5 {
		n = 5 // API.md: up to 5 web results
	}
	return n
}

// aiTimeout is the per-call upstream timeout: cfg.LLM.Timeout for compose,
// 1.5× for chat (60s → 90s by default, per API.md).
func (m *Module) aiTimeout(chat bool) time.Duration {
	base := m.cfg.LLM.Timeout
	if base <= 0 {
		base = 60 * time.Second
	}
	if chat {
		return base * 3 / 2
	}
	return base
}

// --- retrieval / sources -----------------------------------------------------

// webSearch runs the configured search provider (best effort; the caller turns
// an error into a warning and continues). Results are bounded and sanitized.
func (m *Module) webSearch(ctx context.Context, query string) ([]providers.SearchResult, error) {
	q := truncateRunesStr(strings.TrimSpace(query), 500)
	if q == "" {
		return nil, errors.New("ai: empty search query")
	}
	start := time.Now()
	results, err := m.search.Search(ctx, q, m.searchLimit())
	observeProvider(m.search.Name(), "search", time.Since(start), err)
	if err != nil {
		return nil, err
	}
	limit := m.searchLimit()
	out := make([]providers.SearchResult, 0, minInt(len(results), limit))
	for _, r := range results {
		if len(out) >= limit {
			break
		}
		u := strings.TrimSpace(r.URL)
		if u == "" {
			continue
		}
		title := strings.TrimSpace(r.Title)
		if title == "" {
			title = hostnameOf(u)
		}
		if title == "" {
			title = "网页资料"
		}
		title = truncateRunesStr(title, 160)
		snippet := strings.Join(strings.Fields(r.Snippet), " ")
		snippet = truncateRunesStr(snippet, 600)
		out = append(out, providers.SearchResult{Title: title, URL: u, Snippet: snippet, Source: r.Source, PublishedAt: r.PublishedAt})
	}
	return out, nil
}

// buildSources numbers retrieved chunks and web results 1..N and builds both
// the prompt sources and the API citations. RAG citations carry source/chunk
// ids (URL only for URL sources); web citations carry the URL.
func buildSources(chunks []domain.RetrievedChunk, web []providers.SearchResult) ([]writing.Source, []domain.Citation) {
	sources := make([]writing.Source, 0, len(chunks)+len(web))
	citations := make([]domain.Citation, 0, len(chunks)+len(web))
	idx := 0
	for _, ch := range chunks {
		title := strings.TrimSpace(ch.SourceTitle)
		if title == "" {
			title = "未命名资料"
		}
		idx++
		sources = append(sources, writing.Source{Index: idx, Title: title, URL: ch.URL, Content: ch.Content})
		citations = append(citations, domain.Citation{
			Index:       idx,
			SourceID:    ch.SourceID,
			SourceTitle: title,
			ChunkID:     ch.ChunkID,
			URL:         ch.URL,
			Excerpt:     excerptOf(ch.Content, 140),
		})
	}
	seenURL := make(map[string]struct{}, len(web))
	for _, w := range web {
		u := strings.TrimSpace(w.URL)
		if u == "" {
			continue
		}
		if _, dup := seenURL[u]; dup {
			continue
		}
		seenURL[u] = struct{}{}
		title := strings.TrimSpace(w.Title)
		if title == "" {
			title = hostnameOf(u)
		}
		if title == "" {
			title = "网页资料"
		}
		title = truncateRunesStr(title, 160)
		content := strings.Join(strings.Fields(w.Snippet), " ")
		idx++
		sources = append(sources, writing.Source{Index: idx, Title: title, URL: u, Content: content})
		citations = append(citations, domain.Citation{
			Index:       idx,
			SourceTitle: title,
			URL:         u,
			Excerpt:     excerptOf(content, 140),
		})
	}
	return sources, citations
}

// excerptOf collapses whitespace and truncates to n runes (adding an ellipsis
// when truncated) for citation excerpts.
func excerptOf(s string, n int) string {
	plain := strings.Join(strings.Fields(s), " ")
	if n <= 0 {
		n = 140
	}
	r := []rune(plain)
	if len(r) <= n {
		return plain
	}
	return string(r[:n]) + "…"
}

func hostnameOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// composeRetrievalQuery derives a bounded retrieval query from the compose
// request: the instruction plus the most relevant text/context portion.
func composeRetrievalQuery(in writing.ComposeInput) string {
	var parts []string
	if s := strings.TrimSpace(in.Instruction); s != "" {
		parts = append(parts, s)
	}
	switch in.Action {
	case writing.ActionContinue:
		if s := lastRunesOf(in.Text, 800); s != "" {
			parts = append(parts, s)
		}
		if s := lastRunesOf(in.ContextBefore, 800); s != "" {
			parts = append(parts, s)
		}
		if s := firstRunesOf(in.ContextAfter, 400); s != "" {
			parts = append(parts, s)
		}
	default:
		if s := firstRunesOf(in.Text, 1200); s != "" {
			parts = append(parts, s)
		}
		if s := lastRunesOf(in.ContextBefore, 400); s != "" {
			parts = append(parts, s)
		}
	}
	q := strings.TrimSpace(strings.Join(parts, "\n"))
	if q == "" {
		return "学术写作"
	}
	return truncateRunesStr(q, 2000)
}

func firstRunesOf(s string, n int) string {
	s = strings.TrimSpace(s)
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func lastRunesOf(s string, n int) string {
	s = strings.TrimSpace(s)
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[len(r)-n:])
}

// --- streaming / finalization ------------------------------------------------

// runTrace collects trace spans with offsets relative to the start of the
// request (used as the run trace timeline).
type runTrace struct {
	t0    time.Time
	spans []domain.TraceSpan
}

func newRunTrace(t0 time.Time) *runTrace {
	return &runTrace{t0: t0, spans: make([]domain.TraceSpan, 0, 5)}
}

func (t *runTrace) add(name string, start time.Time, attrs map[string]any) {
	t.spans = append(t.spans, domain.TraceSpan{
		Name:          name,
		StartOffsetMS: start.Sub(t.t0).Milliseconds(),
		DurationMS:    time.Since(start).Milliseconds(),
		Attributes:    attrs,
	})
}

// streamCompletion runs the LLM stream, emitting each delta as an SSE "delta"
// event. It returns the accumulated text and upstream usage. A provider that
// returns text without streaming still yields one delta event. Client
// disconnects abort the provider through ctx.
func (m *Module) streamCompletion(reqCtx, callCtx context.Context, sse *httpapi.SSEWriter, messages []providers.ChatMessage, maxTokens int) (string, providers.Usage, error) {
	req := providers.ChatRequest{Messages: messages, MaxTokens: maxTokens, Temperature: 0.7}
	var sb strings.Builder
	emitted := false
	res, err := m.llm.Stream(callCtx, req, func(delta string) error {
		if delta == "" {
			return nil
		}
		if reqCtx.Err() != nil {
			return reqCtx.Err()
		}
		if sse.Closed() {
			return context.Canceled
		}
		if werr := sse.Event("delta", gin.H{"text": delta}); werr != nil {
			return werr
		}
		sb.WriteString(delta)
		emitted = true
		return nil
	})
	if err != nil {
		return sb.String(), providers.Usage{}, err
	}
	usage := providers.Usage{}
	text := sb.String()
	if res != nil {
		usage = res.Usage
		if text == "" && res.Text != "" {
			text = res.Text
		}
	}
	if !emitted && text != "" {
		if reqCtx.Err() != nil {
			return text, usage, reqCtx.Err()
		}
		if werr := sse.Event("delta", gin.H{"text": text}); werr != nil {
			return text, usage, werr
		}
		emitted = true
	}
	if !emitted || strings.TrimSpace(text) == "" {
		return text, usage, errEmptyCompletion
	}
	return text, usage, nil
}

// classifyAIError maps a generation failure to the SSE error event code and a
// user-readable message.
func classifyAIError(err error) (code, message string) {
	switch {
	case err == nil:
		return "internal_error", "服务内部错误，请稍后重试"
	case errors.Is(err, errEmptyCompletion):
		return "internal_error", "模型未返回内容，请稍后重试"
	case errors.Is(err, context.DeadlineExceeded):
		return "provider_unavailable", "模型服务响应超时，请稍后重试"
	}
	var pe *providers.Error
	if errors.As(err, &pe) || errors.Is(err, providers.ErrUnavailable) {
		return "provider_unavailable", "模型服务暂时不可用，请稍后重试"
	}
	return "internal_error", "服务内部错误，请稍后重试"
}

// normalizeAIUsage fills estimated prompt/completion tokens when needed and
// computes cost_micros = prompt*input_price + completion*output_price.
func (m *Module) normalizeAIUsage(u providers.Usage, messages []providers.ChatMessage, text string) (providers.Usage, int64) {
	prompt := u.PromptTokens
	if prompt <= 0 {
		prompt = writing.EstimateMessagesTokens(messages)
	}
	completion := u.CompletionTokens
	if completion <= 0 {
		completion = writing.EstimateTokens(text)
	}
	u = providers.Usage{PromptTokens: prompt, CompletionTokens: completion, TotalTokens: prompt + completion}
	cost := writing.CostMicros(prompt, completion, m.cfg.LLM.InputPricePerM, m.cfg.LLM.OutputPricePerM)
	return u, cost
}

// newAIUsageRecord builds the billing_usage row for a compose/chat run.
func newAIUsageRecord(spaceID, userID, runID, kind string, provider, model string, u providers.Usage, cost int64) *domain.UsageRecord {
	return &domain.UsageRecord{
		ID:               uuid.NewString(),
		SpaceID:          spaceID,
		UserID:           userID,
		RunID:            runID,
		Kind:             kind,
		Provider:         provider,
		Model:            model,
		PromptTokens:     u.PromptTokens,
		CompletionTokens: u.CompletionTokens,
		TotalTokens:      u.TotalTokens,
		CostMicros:       cost,
		CreatedAt:        nowUTC(),
	}
}

// finalizeRun persists a terminal run (and usage when non-nil) using a
// detached context with a timeout so a client disconnect cannot prevent
// finalization. Failures are logged, never returned, and never corrupt the SSE
// stream. Metrics for runs/tokens are recorded here.
func (m *Module) finalizeRun(ctx context.Context, run *domain.Run, usage *domain.UsageRecord) {
	now := time.Now().UTC()
	run.FinishedAt = &now
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if usage != nil {
		if err := m.store.FinishRunWithUsage(fctx, run, usage); err != nil {
			m.logger.Warn("ai: finish run with usage failed", "run_id", run.ID, "error", err)
			// Fallback: persist the terminal run and usage separately. Both
			// calls are idempotent-ish; FinishRunWithUsage was atomic so nothing
			// was committed on error.
			if ferr := m.store.FinishRun(fctx, run); ferr == nil {
				if uerr := m.store.InsertUsage(fctx, usage); uerr != nil {
					m.logger.Warn("ai: insert usage failed", "run_id", run.ID, "error", uerr)
				}
			} else {
				m.logger.Warn("ai: finish run failed", "run_id", run.ID, "error", ferr)
			}
		}
	} else {
		if err := m.store.FinishRun(fctx, run); err != nil {
			m.logger.Warn("ai: finish run failed", "run_id", run.ID, "error", err)
		}
	}
	recordRun(run.Kind, run.Status)
	if usage != nil && run.Status == domain.RunSucceeded {
		recordTokens(usage.Provider, run.Kind, usage.PromptTokens, usage.CompletionTokens)
	}
}

// auditAI records an ai.compose/ai.chat audit entry: no prompt body, just
// identifiers and token totals.
func (m *Module) auditAI(c *gin.Context, auth httpapi.AuthInfo, event, action string, run *domain.Run, tokens int, status string, extra map[string]any) {
	meta := map[string]any{
		"action":   action,
		"run_id":   run.ID,
		"provider": run.Provider,
		"tokens":   tokens,
		"status":   status,
	}
	for k, v := range extra {
		meta[k] = v
	}
	m.audit(c, auth, "ai."+event, "run", run.ID, meta)
}

// outputSnapshot bounds the generated text stored on a run.
func outputSnapshot(text string) json.RawMessage {
	return boundedSnapshot(map[string]any{"text": text}, 20000)
}

// snapshotText truncates a field for the bounded input snapshot.
func snapshotText(s string, max int) string {
	return truncateRunesStr(s, max)
}

// boundedSnapshot marshals v; when the JSON exceeds max bytes it keeps a valid
// JSON document with truncated=true and a readable preview.
func boundedSnapshot(v any, max int) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	if max <= 0 || len(b) <= max {
		return b
	}
	preview := truncateRunesStr(string(b), 4000)
	return mustJSON(map[string]any{"truncated": true, "size": len(b), "preview": preview})
}

func (m *Module) sourcesSnapshot(chunks []domain.RetrievedChunk, web []providers.SearchResult) []map[string]any {
	out := make([]map[string]any, 0, len(chunks)+len(web))
	for _, c := range chunks {
		out = append(out, map[string]any{"type": "rag", "chunk_id": c.ChunkID, "source_id": c.SourceID, "title": c.SourceTitle, "url": c.URL})
	}
	for _, w := range web {
		out = append(out, map[string]any{"type": "web", "title": w.Title, "url": w.URL})
	}
	return out
}

func (m *Module) composeInputSnapshot(in writing.ComposeInput, chunks []domain.RetrievedChunk, web []providers.SearchResult, warnings []string) json.RawMessage {
	return boundedSnapshot(map[string]any{
		"action":         in.Action,
		"instruction":    snapshotText(in.Instruction, 2000),
		"text":           snapshotText(in.Text, 8000),
		"context_before": snapshotText(in.ContextBefore, 4000),
		"context_after":  snapshotText(in.ContextAfter, 4000),
		"document_id":    in.DocumentID,
		"kb_ids":         in.KBIDs,
		"use_search":     in.UseSearch,
		"max_tokens":     in.MaxTokens,
		"sources":        m.sourcesSnapshot(chunks, web),
		"warnings":       warnings,
	}, 20000)
}

func (m *Module) chatInputSnapshot(conversationID string, message string, historyCount int, chunks []domain.RetrievedChunk, web []providers.SearchResult, warnings []string) json.RawMessage {
	return boundedSnapshot(map[string]any{
		"conversation_id":  conversationID,
		"message":          snapshotText(message, 8000),
		"history_messages": historyCount,
		"sources":          m.sourcesSnapshot(chunks, web),
		"warnings":         warnings,
	}, 20000)
}

// messagesToChat converts stored conversation messages into provider history.
func messagesToChat(msgs []domain.Message, max int) []providers.ChatMessage {
	if max > 0 && len(msgs) > max {
		msgs = msgs[len(msgs)-max:]
	}
	out := make([]providers.ChatMessage, 0, len(msgs))
	for _, msg := range msgs {
		if msg.Role != domain.RoleUser && msg.Role != domain.RoleAssistant {
			continue
		}
		out = append(out, providers.ChatMessage{Role: msg.Role, Content: msg.Content})
	}
	return out
}

// --- POST /ai/compose --------------------------------------------------------

// aiCompose handles POST /ai/compose: validate, rate limit, quota, retrieve
// RAG/web sources, stream the draft over SSE and meter the run.
func (m *Module) aiCompose(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	var req composeRequest
	if !httpapi.DecodeJSON(c, &req) {
		return
	}
	if len(req.KBIDs) > writing.MaxKBIDs {
		m.writeServiceError(c, &writing.ValidationError{Field: "kb_ids", Message: "最多同时选择 10 个知识库"})
		return
	}
	in := writing.ComposeInput{
		Action:        req.Action,
		Instruction:   req.Instruction,
		Text:          req.Text,
		ContextBefore: req.ContextBefore,
		ContextAfter:  req.ContextAfter,
		DocumentID:    strings.TrimSpace(req.DocumentID),
		KBIDs:         normalizeKBIDs(req.KBIDs),
		UseSearch:     req.UseSearch,
		MaxTokens:     req.MaxTokens,
	}
	if err := writing.NormalizeCompose(&in); err != nil {
		m.writeServiceError(c, err)
		return
	}
	t0 := time.Now()
	release, ok := m.aiPreflight(c, auth)
	if !ok {
		return
	}
	defer release()
	ctx := c.Request.Context()

	// Ownership checks before any quota/retrieval work.
	if in.DocumentID != "" {
		if _, derr := m.store.GetDocument(ctx, auth.SpaceID, in.DocumentID); derr != nil {
			httpapi.WriteError(c, derr)
			return
		}
	}
	kbs, ok := m.validateKBSelection(c, auth, in.KBIDs)
	if !ok {
		return
	}
	in.KBIDs = kbs
	if refs, _, rerr := m.store.ListReferences(ctx, auth.SpaceID, "", maxComposeRefHints, 0); rerr != nil {
		m.logger.Warn("ai compose: list references failed", "error", rerr)
	} else {
		in.ReferenceHints = referenceHintsForCompose(refs)
	}
	used, ok := m.monthUsage(c, auth)
	if !ok {
		return
	}

	trace := newRunTrace(t0)
	query := composeRetrievalQuery(in)

	// --- retrieval (RAG cache + query embedding cache) ---
	retrieveStart := time.Now()
	var chunks []domain.RetrievedChunk
	if len(in.KBIDs) > 0 {
		var rerr error
		chunks, _, rerr = m.rag.Retrieve(ctx, auth.SpaceID, in.KBIDs, query, rag.PerKBTopK, rag.MaxTotalChunks)
		if rerr != nil {
			m.writeRetrievalError(c, rerr)
			return
		}
	}
	trace.add("retrieve", retrieveStart, map[string]any{"kb_count": len(in.KBIDs), "chunks": len(chunks)})

	// --- optional web search (best effort) ---
	searchStart := time.Now()
	var (
		webResults []providers.SearchResult
		warnings   []string
		searchUsed bool
	)
	if in.UseSearch {
		results, serr := m.webSearch(ctx, query)
		if serr != nil {
			m.logger.Warn("ai compose: web search failed", "error", serr)
			warnings = append(warnings, "网页搜索暂时不可用，本次未使用网络资料")
		} else {
			webResults = results
			searchUsed = len(results) > 0
		}
	}
	trace.add("search", searchStart, map[string]any{"used": searchUsed, "results": len(webResults)})

	sources, citations := buildSources(chunks, webResults)
	messages := writing.ComposeMessages(in, sources)

	// Precise quota check after prompt construction, before any stream starts.
	estimated := writing.EstimateTotalTokens(messages, in.MaxTokens)
	if limit := m.cfg.Quota.MonthlyTokens; limit > 0 && used+estimated > limit {
		httpapi.WriteError(c, httpapi.QuotaExceeded("本月模型用量额度不足，请下月再试或联系管理员"))
		return
	}

	// Persist the run (running) before generation.
	tID := traceID(c)
	now := nowUTC()
	run := &domain.Run{
		ID:            uuid.NewString(),
		SpaceID:       auth.SpaceID,
		UserID:        auth.UserID,
		Kind:          domain.RunKindCompose,
		Status:        domain.RunRunning,
		Provider:      m.llm.Name(),
		Model:         m.llm.Model(),
		TraceID:       tID,
		InputSnapshot: m.composeInputSnapshot(in, chunks, webResults, warnings),
		DocumentID:    in.DocumentID,
		CreatedAt:     now,
	}
	if err := m.store.CreateRun(ctx, run); err != nil {
		httpapi.WriteError(c, httpapi.Internal(err))
		return
	}

	// --- SSE start ---
	sse, err := httpapi.NewSSEWriter(c)
	if err != nil {
		trace.add("persist", time.Now(), map[string]any{"usage": false})
		run.Status = domain.RunFailed
		run.Error = "无法建立流式连接"
		run.LatencyMS = time.Since(t0).Milliseconds()
		run.Trace = trace.spans
		m.finalizeRun(ctx, run, nil)
		httpapi.WriteError(c, httpapi.Internal(err))
		return
	}
	meta := gin.H{
		"run_id":          run.ID,
		"provider":        m.llm.Name(),
		"model":           m.llm.Model(),
		"demo_mode":       m.demoMode,
		"citations":       citations,
		"conversation_id": nil,
	}
	if len(warnings) > 0 {
		meta["warnings"] = warnings
	}
	if werr := sse.Event("meta", meta); werr != nil {
		// Client gone before any delta: finalize as cancelled.
		persistStart := time.Now()
		run.Status = domain.RunCancelled
		run.Error = "客户端已断开"
		run.LatencyMS = time.Since(t0).Milliseconds()
		run.OutputSnapshot = outputSnapshot("")
		trace.add("persist", persistStart, map[string]any{"usage": false})
		run.Trace = trace.spans
		m.finalizeRun(ctx, run, nil)
		recordStream("compose", "cancelled")
		m.auditAI(c, auth, "compose", in.Action, run, 0, "cancelled", nil)
		return
	}

	// --- generation ---
	genStart := time.Now()
	genCtx, cancel := context.WithTimeout(ctx, m.aiTimeout(false))
	text, rawUsage, gerr := m.streamCompletion(ctx, genCtx, sse, messages, in.MaxTokens)
	cancel()
	trace.add("generate", genStart, map[string]any{"provider": m.llm.Name(), "model": m.llm.Model(), "chars": len([]rune(text))})

	cancelled := ctx.Err() != nil || sse.Closed() || errors.Is(gerr, context.Canceled)
	persistStart := time.Now()

	if cancelled {
		run.Status = domain.RunCancelled
		run.Error = "客户端已断开"
		run.LatencyMS = time.Since(t0).Milliseconds()
		run.OutputSnapshot = outputSnapshot(text)
		trace.add("persist", persistStart, map[string]any{"usage": false})
		run.Trace = trace.spans
		m.finalizeRun(ctx, run, nil)
		recordStream("compose", "cancelled")
		m.auditAI(c, auth, "compose", in.Action, run, 0, "cancelled", nil)
		return
	}

	if gerr != nil {
		code, msg := classifyAIError(gerr)
		run.Status = domain.RunFailed
		run.Error = msg
		run.LatencyMS = time.Since(t0).Milliseconds()
		run.OutputSnapshot = outputSnapshot(text)
		trace.add("persist", persistStart, map[string]any{"usage": false})
		run.Trace = trace.spans
		m.finalizeRun(ctx, run, nil)
		_ = sse.Event("error", gin.H{"error": gin.H{"code": code, "message": msg}})
		recordStream("compose", "error")
		m.auditAI(c, auth, "compose", in.Action, run, 0, "failed", nil)
		return
	}

	// --- success: meter, finalize, emit done ---
	usage, cost := m.normalizeAIUsage(rawUsage, messages, text)
	latency := time.Since(t0).Milliseconds()
	run.Status = domain.RunSucceeded
	run.PromptTokens = usage.PromptTokens
	run.CompletionTokens = usage.CompletionTokens
	run.TotalTokens = usage.TotalTokens
	run.CostMicros = cost
	run.LatencyMS = latency
	run.OutputSnapshot = outputSnapshot(text)
	trace.add("persist", persistStart, map[string]any{"usage": true})
	run.Trace = trace.spans
	usageRec := newAIUsageRecord(auth.SpaceID, auth.UserID, run.ID, domain.RunKindCompose, m.llm.Name(), m.llm.Model(), usage, cost)
	// Calculate cost after normalize; usageRec.CostMicros needs the same cost.
	usageRec.CostMicros = cost
	m.finalizeRun(ctx, run, usageRec)

	done := gin.H{
		"run_id": run.ID,
		"usage": gin.H{
			"prompt_tokens":     usage.PromptTokens,
			"completion_tokens": usage.CompletionTokens,
			"total_tokens":      usage.TotalTokens,
			"cost_micros":       cost,
		},
		"latency_ms": latency,
		"citations":  citations,
	}
	if werr := sse.Event("done", done); werr != nil {
		m.logger.Warn("ai compose: done event write failed", "run_id", run.ID, "error", werr)
	}
	recordStream("compose", "success")
	m.auditAI(c, auth, "compose", in.Action, run, usage.TotalTokens, "succeeded", nil)
}

// --- POST /ai/chat -----------------------------------------------------------

// aiChat handles POST /ai/chat: validate, rate limit, quota, conversation and
// history, retrieval/search, user message + run persistence, then stream the
// assistant reply. The assistant message is persisted before "done".
func (m *Module) aiChat(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	var req chatRequest
	if !httpapi.DecodeJSON(c, &req) {
		return
	}
	if len(req.KBIDs) > writing.MaxKBIDs {
		m.writeServiceError(c, &writing.ValidationError{Field: "kb_ids", Message: "最多同时选择 10 个知识库"})
		return
	}
	in := writing.ChatInput{
		ConversationID: strings.TrimSpace(req.ConversationID),
		Message:        strings.TrimSpace(req.Message),
		KBIDs:          normalizeKBIDs(req.KBIDs),
		UseSearch:      req.UseSearch,
	}
	if err := writing.NormalizeChat(&in); err != nil {
		m.writeServiceError(c, err)
		return
	}
	t0 := time.Now()
	release, ok := m.aiPreflight(c, auth)
	if !ok {
		return
	}
	defer release()
	ctx := c.Request.Context()

	kbs, ok := m.validateKBSelection(c, auth, in.KBIDs)
	if !ok {
		return
	}
	in.KBIDs = kbs

	// Load (and verify ownership of) the conversation and its history.
	var (
		conv    *domain.Conversation
		history []providers.ChatMessage
	)
	if in.ConversationID != "" {
		conv, ok = m.loadOwnConversation(c, auth, in.ConversationID)
		if !ok {
			return
		}
		msgs, merr := m.store.ListMessages(ctx, conv.ID)
		if merr != nil {
			httpapi.WriteError(c, merr)
			return
		}
		history = messagesToChat(msgs, 12)
	}
	used, ok := m.monthUsage(c, auth)
	if !ok {
		return
	}

	trace := newRunTrace(t0)
	query := truncateRunesStr(in.Message, 2000)

	retrieveStart := time.Now()
	var chunks []domain.RetrievedChunk
	if len(in.KBIDs) > 0 {
		var rerr error
		chunks, _, rerr = m.rag.Retrieve(ctx, auth.SpaceID, in.KBIDs, query, rag.PerKBTopK, rag.MaxTotalChunks)
		if rerr != nil {
			m.writeRetrievalError(c, rerr)
			return
		}
	}
	trace.add("retrieve", retrieveStart, map[string]any{"kb_count": len(in.KBIDs), "chunks": len(chunks)})

	searchStart := time.Now()
	var (
		webResults []providers.SearchResult
		warnings   []string
		searchUsed bool
	)
	if in.UseSearch {
		results, serr := m.webSearch(ctx, query)
		if serr != nil {
			m.logger.Warn("ai chat: web search failed", "error", serr)
			warnings = append(warnings, "网页搜索暂时不可用，本次未使用网络资料")
		} else {
			webResults = results
			searchUsed = len(results) > 0
		}
	}
	trace.add("search", searchStart, map[string]any{"used": searchUsed, "results": len(webResults)})

	sources, citations := buildSources(chunks, webResults)
	messages := writing.ChatMessages(history, in.Message, sources)

	estimated := writing.EstimateTotalTokens(messages, in.MaxTokens)
	if limit := m.cfg.Quota.MonthlyTokens; limit > 0 && used+estimated > limit {
		httpapi.WriteError(c, httpapi.QuotaExceeded("本月模型用量额度不足，请下月再试或联系管理员"))
		return
	}

	// Create the conversation for a new chat (title from the first 40 chars).
	newConversation := conv == nil
	now := nowUTC()
	if newConversation {
		conv = &domain.Conversation{
			ID:        uuid.NewString(),
			SpaceID:   auth.SpaceID,
			UserID:    auth.UserID,
			Title:     writing.ChatTitle(in.Message),
			CreatedAt: now,
			UpdatedAt: now,
		}
		if cerr := m.store.CreateConversation(ctx, conv); cerr != nil {
			httpapi.WriteError(c, cerr)
			return
		}
	}

	// Persist run (running) then the user message, before generation.
	tID := traceID(c)
	run := &domain.Run{
		ID:             uuid.NewString(),
		SpaceID:        auth.SpaceID,
		UserID:         auth.UserID,
		Kind:           domain.RunKindChat,
		Status:         domain.RunRunning,
		Provider:       m.llm.Name(),
		Model:          m.llm.Model(),
		TraceID:        tID,
		InputSnapshot:  m.chatInputSnapshot(conv.ID, in.Message, len(history), chunks, webResults, warnings),
		ConversationID: conv.ID,
		CreatedAt:      now,
	}
	if cerr := m.store.CreateRun(ctx, run); cerr != nil {
		if newConversation {
			dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			_ = m.store.DeleteConversation(dctx, auth.SpaceID, conv.ID)
			cancel()
		}
		httpapi.WriteError(c, httpapi.Internal(cerr))
		return
	}
	userMsg := &domain.Message{
		ID:             uuid.NewString(),
		ConversationID: conv.ID,
		Role:           domain.RoleUser,
		Content:        in.Message,
		Citations:      []domain.Citation{},
		CreatedAt:      nowUTC(),
	}
	if cerr := m.store.CreateMessage(ctx, userMsg); cerr != nil {
		trace.add("persist", time.Now(), map[string]any{"usage": false})
		run.Status = domain.RunFailed
		run.Error = "保存用户消息失败"
		run.LatencyMS = time.Since(t0).Milliseconds()
		run.Trace = trace.spans
		m.finalizeRun(ctx, run, nil)
		httpapi.WriteError(c, httpapi.Internal(cerr))
		return
	}
	assistantMsgID := uuid.NewString()

	// --- SSE start ---
	sse, err := httpapi.NewSSEWriter(c)
	if err != nil {
		trace.add("persist", time.Now(), map[string]any{"usage": false})
		run.Status = domain.RunFailed
		run.Error = "无法建立流式连接"
		run.LatencyMS = time.Since(t0).Milliseconds()
		run.Trace = trace.spans
		m.finalizeRun(ctx, run, nil)
		httpapi.WriteError(c, httpapi.Internal(err))
		return
	}
	meta := gin.H{
		"run_id":               run.ID,
		"conversation_id":      conv.ID,
		"user_message_id":      userMsg.ID,
		"assistant_message_id": assistantMsgID,
		"provider":             m.llm.Name(),
		"model":                m.llm.Model(),
		"demo_mode":            m.demoMode,
		"citations":            citations,
		"search_used":          searchUsed,
	}
	if len(warnings) > 0 {
		meta["warnings"] = warnings
	}
	if werr := sse.Event("meta", meta); werr != nil {
		persistStart := time.Now()
		run.Status = domain.RunCancelled
		run.Error = "客户端已断开"
		run.LatencyMS = time.Since(t0).Milliseconds()
		run.OutputSnapshot = outputSnapshot("")
		trace.add("persist", persistStart, map[string]any{"usage": false})
		run.Trace = trace.spans
		m.finalizeRun(ctx, run, nil)
		recordStream("chat", "cancelled")
		m.auditAI(c, auth, "chat", "chat", run, 0, "cancelled", map[string]any{"conversation_id": conv.ID})
		return
	}

	// --- generation ---
	genStart := time.Now()
	genCtx, cancel := context.WithTimeout(ctx, m.aiTimeout(true))
	text, rawUsage, gerr := m.streamCompletion(ctx, genCtx, sse, messages, in.MaxTokens)
	cancel()
	trace.add("generate", genStart, map[string]any{"provider": m.llm.Name(), "model": m.llm.Model(), "chars": len([]rune(text))})

	// Detached context for persistence: a disconnect after generation started
	// must not lose the assistant message or the run finalization.
	fctx, fcancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer fcancel()
	persistStart := time.Now()
	// persistAssistant stores an assistant message (partial on failure/cancel,
	// full on success). It returns true when there was nothing to persist or
	// persistence succeeded.
	persistAssistant := func(content string) bool {
		if strings.TrimSpace(content) == "" {
			return true
		}
		msg := &domain.Message{
			ID:             assistantMsgID,
			ConversationID: conv.ID,
			Role:           domain.RoleAssistant,
			Content:        content,
			Citations:      citations,
			RunID:          run.ID,
			CreatedAt:      nowUTC(),
		}
		if cerr := m.store.CreateMessage(fctx, msg); cerr != nil {
			m.logger.Warn("ai chat: cannot persist assistant message", "run_id", run.ID, "error", cerr)
			return false
		}
		return true
	}

	cancelled := ctx.Err() != nil || sse.Closed() || errors.Is(gerr, context.Canceled)

	if cancelled {
		partial := persistAssistant(text)
		trace.add("persist", persistStart, map[string]any{"usage": false, "partial": partial && strings.TrimSpace(text) != ""})
		run.Status = domain.RunCancelled
		run.Error = "客户端已断开"
		run.LatencyMS = time.Since(t0).Milliseconds()
		run.OutputSnapshot = outputSnapshot(text)
		run.Trace = trace.spans
		m.finalizeRun(ctx, run, nil)
		recordStream("chat", "cancelled")
		m.auditAI(c, auth, "chat", "chat", run, 0, "cancelled", map[string]any{"conversation_id": conv.ID})
		return
	}

	if gerr != nil {
		code, msg := classifyAIError(gerr)
		partial := persistAssistant(text)
		trace.add("persist", persistStart, map[string]any{"usage": false, "partial": partial && strings.TrimSpace(text) != ""})
		run.Status = domain.RunFailed
		run.Error = msg
		run.LatencyMS = time.Since(t0).Milliseconds()
		run.OutputSnapshot = outputSnapshot(text)
		run.Trace = trace.spans
		m.finalizeRun(ctx, run, nil)
		_ = sse.Event("error", gin.H{"error": gin.H{"code": code, "message": msg}})
		recordStream("chat", "error")
		m.auditAI(c, auth, "chat", "chat", run, 0, "failed", map[string]any{"conversation_id": conv.ID})
		return
	}

	// --- success: persist assistant message, run+usage, then done ---
	usage, cost := m.normalizeAIUsage(rawUsage, messages, text)
	latency := time.Since(t0).Milliseconds()
	if !persistAssistant(text) {
		// The answer could not be stored: report an in-stream error and fail the
		// run rather than pretending the conversation was saved.
		code, msg := "internal_error", "保存回答失败，请稍后重试"
		run.Status = domain.RunFailed
		run.Error = msg
		run.LatencyMS = latency
		run.OutputSnapshot = outputSnapshot(text)
		trace.add("persist", persistStart, map[string]any{"usage": false, "assistant_message": false})
		run.Trace = trace.spans
		m.finalizeRun(ctx, run, nil)
		_ = sse.Event("error", gin.H{"error": gin.H{"code": code, "message": msg}})
		recordStream("chat", "error")
		m.auditAI(c, auth, "chat", "chat", run, 0, "failed", map[string]any{"conversation_id": conv.ID})
		return
	}
	run.Status = domain.RunSucceeded
	run.PromptTokens = usage.PromptTokens
	run.CompletionTokens = usage.CompletionTokens
	run.TotalTokens = usage.TotalTokens
	run.CostMicros = cost
	run.LatencyMS = latency
	run.OutputSnapshot = outputSnapshot(text)
	trace.add("persist", persistStart, map[string]any{"usage": true, "assistant_message": true})
	run.Trace = trace.spans
	usageRec := newAIUsageRecord(auth.SpaceID, auth.UserID, run.ID, domain.RunKindChat, m.llm.Name(), m.llm.Model(), usage, cost)
	m.finalizeRun(ctx, run, usageRec)

	done := gin.H{
		"run_id":               run.ID,
		"conversation_id":      conv.ID,
		"assistant_message_id": assistantMsgID,
		"usage": gin.H{
			"prompt_tokens":     usage.PromptTokens,
			"completion_tokens": usage.CompletionTokens,
			"total_tokens":      usage.TotalTokens,
			"cost_micros":       cost,
		},
		"latency_ms": latency,
		"citations":  citations,
	}
	if werr := sse.Event("done", done); werr != nil {
		m.logger.Warn("ai chat: done event write failed", "run_id", run.ID, "error", werr)
	}
	recordStream("chat", "success")
	m.auditAI(c, auth, "chat", "chat", run, usage.TotalTokens, "succeeded", map[string]any{"conversation_id": conv.ID})
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
