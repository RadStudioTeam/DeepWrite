package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"deepwrite/api/internal/domain"
)

type seededUsage struct {
	at                        time.Time
	prompt, completion, total int
	cost                      int64
	runID                     string
}

type usageData struct {
	From             string              `json:"from"`
	To               string              `json:"to"`
	PromptTokens     int                 `json:"prompt_tokens"`
	CompletionTokens int                 `json:"completion_tokens"`
	TotalTokens      int                 `json:"total_tokens"`
	CostMicros       int64               `json:"cost_micros"`
	Runs             int                 `json:"runs"`
	Daily            []domain.DailyUsage `json:"daily"`
	Plan             planView            `json:"plan"`
}

type overviewData struct {
	Stats struct {
		Documents       int   `json:"documents"`
		KnowledgeBases  int   `json:"knowledge_bases"`
		MonthTokens     int   `json:"month_tokens"`
		MonthCostMicros int64 `json:"month_cost_micros"`
	} `json:"stats"`
	Plan            planView                 `json:"plan"`
	RecentDocuments []domain.DocumentSummary `json:"recent_documents"`
	RecentRuns      []domain.RunSummary      `json:"recent_runs"`
	UsageDaily      []domain.DailyUsage      `json:"usage_daily"`
	Provider        struct {
		LLM      string `json:"llm"`
		Embed    string `json:"embed"`
		Search   string `json:"search"`
		DemoMode bool   `json:"demo_mode"`
	} `json:"provider"`
}

func sumUsage(records []seededUsage, from, to time.Time) (prompt, completion, total int, cost int64, runs int) {
	seen := map[string]struct{}{}
	for _, r := range records {
		if r.at.Before(from) || !r.at.Before(to) {
			continue
		}
		prompt += r.prompt
		completion += r.completion
		total += r.total
		cost += r.cost
		if r.runID != "" {
			seen[r.runID] = struct{}{}
		}
	}
	return prompt, completion, total, cost, len(seen)
}

func TestRunsUsageOverviewAndSpaceIsolation(t *testing.T) {
	h := newHarness(t)
	c, p := h.login("usage@university.edu", "用量")
	ps := personalSpace(t, p)
	spaceID, userID := ps.ID, p.User.ID
	ctx := context.Background()

	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load tz: %v", err)
	}
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	dayAfterToday := today.AddDate(0, 0, 1)
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
	yesterdayNoon := today.AddDate(0, 0, -1).Add(12 * time.Hour)
	day13Noon := today.AddDate(0, 0, -13).Add(12 * time.Hour)
	day14Noon := today.AddDate(0, 0, -14).Add(12 * time.Hour)

	// --- seed documents, KB, usage and runs directly through the store --------
	for i, title := range []string{"论文一", "论文二"} {
		updated := now.Add(-time.Duration(i+1) * time.Hour)
		doc := &domain.Document{
			ID: uuid.NewString(), SpaceID: spaceID, Title: title,
			ContentMD: "# " + title + "\n正文", WordCount: 100 + i, Version: 1,
			CreatedBy: userID, UpdatedBy: userID, CreatedAt: updated, UpdatedAt: updated,
		}
		if err := h.store.CreateDocumentWithVersion(ctx, doc, nil); err != nil {
			t.Fatalf("seed document: %v", err)
		}
	}
	kb := &domain.KnowledgeBase{ID: uuid.NewString(), SpaceID: spaceID, Name: "知识库", Description: "测试", CreatedBy: userID}
	if err := h.store.CreateKnowledgeBase(ctx, kb); err != nil {
		t.Fatalf("seed kb: %v", err)
	}

	// Usage records: today (compose + embedding sharing one run id), yesterday,
	// 13 days ago (inside overview window) and 14 days ago (outside it).
	seed := []seededUsage{
		{at: now, prompt: 100, completion: 50, total: 150, cost: 1200, runID: "run-today-1"},
		{at: now, prompt: 10, completion: 0, total: 10, cost: 5, runID: "run-today-1"},
		{at: yesterdayNoon, prompt: 200, completion: 100, total: 300, cost: 3000, runID: "run-yday"},
		{at: day13Noon, prompt: 10, completion: 5, total: 15, cost: 100, runID: "run-day13"},
		{at: day14Noon, prompt: 1, completion: 1, total: 2, cost: 7, runID: "run-day14"},
	}
	for i, r := range seed {
		u := &domain.UsageRecord{
			ID: uuid.NewString(), SpaceID: spaceID, UserID: userID, RunID: r.runID,
			Kind: "compose", Provider: "mock", Model: "deepwrite-mock",
			PromptTokens: r.prompt, CompletionTokens: r.completion, TotalTokens: r.total,
			CostMicros: r.cost, CreatedAt: r.at,
		}
		if i == 1 {
			u.Kind = "embedding"
		}
		if err := h.store.InsertUsage(ctx, u); err != nil {
			t.Fatalf("seed usage: %v", err)
		}
	}

	finished := now.Add(-30 * time.Second)
	run1 := &domain.Run{
		ID: uuid.NewString(), SpaceID: spaceID, UserID: userID,
		Kind: domain.RunKindCompose, Status: domain.RunSucceeded,
		Provider: "mock", Model: "deepwrite-mock",
		PromptTokens: 100, CompletionTokens: 50, TotalTokens: 150, CostMicros: 1200, LatencyMS: 842,
		TraceID:       "req-trace-1",
		InputSnapshot: json.RawMessage(`{"action":"continue"}`), OutputSnapshot: json.RawMessage(`{"text":"生成内容"}`),
		Trace:     []domain.TraceSpan{{Name: "generate", StartOffsetMS: 5, DurationMS: 800}},
		CreatedAt: now.Add(-1 * time.Minute), FinishedAt: &finished,
	}
	run2 := &domain.Run{
		ID: uuid.NewString(), SpaceID: spaceID, UserID: userID,
		Kind: domain.RunKindChat, Status: domain.RunFailed,
		Provider: "mock", Model: "deepwrite-mock", Error: "模型服务暂时不可用",
		CreatedAt: now.Add(-2 * time.Minute),
	}
	run3 := &domain.Run{
		ID: uuid.NewString(), SpaceID: spaceID, UserID: userID,
		Kind: domain.RunKindIngest, Status: domain.RunRunning,
		Provider: "mock", Model: "hash-ngram-384", CreatedAt: now.Add(-3 * time.Minute),
	}
	for _, r := range []*domain.Run{run1, run2, run3} {
		if err := h.store.CreateRun(ctx, r); err != nil {
			t.Fatalf("seed run: %v", err)
		}
	}

	// --- runs list: filters, pagination, summaries only -----------------------
	res := c.get("/api/v1/runs").expectStatus(t, http.StatusOK)
	var runPage struct {
		Items  []domain.RunSummary `json:"items"`
		Total  int                 `json:"total"`
		Limit  int                 `json:"limit"`
		Offset int                 `json:"offset"`
	}
	res.decode(t, &runPage)
	if runPage.Total != 3 || len(runPage.Items) != 3 || runPage.Limit != 50 || runPage.Offset != 0 {
		t.Fatalf("runs page = %+v", runPage)
	}
	if runPage.Items[0].ID != run1.ID || runPage.Items[1].ID != run2.ID || runPage.Items[2].ID != run3.ID {
		t.Fatalf("runs not newest-first: %+v", runPage.Items)
	}
	first := runPage.Items[0]
	if first.Kind != domain.RunKindCompose || first.Status != domain.RunSucceeded || first.Provider != "mock" ||
		first.Model != "deepwrite-mock" || first.PromptTokens != 100 || first.CompletionTokens != 50 ||
		first.TotalTokens != 150 || first.CostMicros != 1200 || first.LatencyMS != 842 || first.CreatedAt.IsZero() {
		t.Fatalf("run summary = %+v", first)
	}
	if strings.Contains(string(res.Raw), "trace_id") || strings.Contains(string(res.Raw), "input_snapshot") {
		t.Fatalf("runs list must return summaries only (no trace/snapshots): %s", res.Raw)
	}

	// Filters.
	res = c.get("/api/v1/runs?kind=chat").expectStatus(t, http.StatusOK)
	res.decode(t, &runPage)
	if runPage.Total != 1 || len(runPage.Items) != 1 || runPage.Items[0].ID != run2.ID || runPage.Items[0].Error != "模型服务暂时不可用" {
		t.Fatalf("kind=chat = %+v", runPage)
	}
	res = c.get("/api/v1/runs?status=failed").expectStatus(t, http.StatusOK)
	res.decode(t, &runPage)
	if runPage.Total != 1 || runPage.Items[0].ID != run2.ID {
		t.Fatalf("status=failed = %+v", runPage)
	}
	res = c.get("/api/v1/runs?kind=compose&status=failed").expectStatus(t, http.StatusOK)
	res.decode(t, &runPage)
	if runPage.Total != 0 || runPage.Items == nil || len(runPage.Items) != 0 {
		t.Fatalf("empty filter result must be items: [] : %s", res.Raw)
	}
	c.get("/api/v1/runs?kind=bogus").expectError(t, http.StatusBadRequest, "validation_error")
	c.get("/api/v1/runs?status=bogus").expectError(t, http.StatusBadRequest, "validation_error")

	// Pagination + clamping.
	res = c.get("/api/v1/runs?limit=1&offset=1").expectStatus(t, http.StatusOK)
	res.decode(t, &runPage)
	if len(runPage.Items) != 1 || runPage.Items[0].ID != run2.ID || runPage.Total != 3 || runPage.Limit != 1 || runPage.Offset != 1 {
		t.Fatalf("runs pagination = %+v", runPage)
	}
	res = c.get("/api/v1/runs?limit=500&offset=-3").expectStatus(t, http.StatusOK)
	res.decode(t, &runPage)
	if runPage.Limit != 100 || runPage.Offset != 0 || len(runPage.Items) != 3 {
		t.Fatalf("runs clamp = %+v", runPage)
	}

	// --- run detail: full run, cross-space 404 --------------------------------
	res = c.get("/api/v1/runs/"+run1.ID).expectStatus(t, http.StatusOK)
	var detail domain.Run
	res.decode(t, &detail)
	if detail.ID != run1.ID || detail.TraceID != "req-trace-1" || len(detail.Trace) != 1 ||
		detail.Trace[0].Name != "generate" || detail.FinishedAt == nil ||
		string(detail.InputSnapshot) != `{"action":"continue"}` || string(detail.OutputSnapshot) != `{"text":"生成内容"}` {
		t.Fatalf("run detail = %+v", detail)
	}
	c.get("/api/v1/runs/"+uuid.NewString()).expectError(t, http.StatusNotFound, "not_found")

	// --- create a second team space with its own run for isolation ------------
	res = c.post("/api/v1/spaces", map[string]string{"name": "另一个空间"}).expectStatus(t, http.StatusCreated)
	var team domain.Space
	res.decode(t, &team)
	teamRun := &domain.Run{
		ID: uuid.NewString(), SpaceID: team.ID, UserID: userID,
		Kind: domain.RunKindChat, Status: domain.RunSucceeded,
		Provider: "mock", Model: "deepwrite-mock", PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2,
		CreatedAt: now.Add(-1 * time.Minute),
	}
	if err := h.store.CreateRun(ctx, teamRun); err != nil {
		t.Fatalf("seed team run: %v", err)
	}
	// Still in the personal space: team run is invisible.
	c.get("/api/v1/runs/"+teamRun.ID).expectError(t, http.StatusNotFound, "not_found")
	res = c.get("/api/v1/runs").expectStatus(t, http.StatusOK)
	res.decode(t, &runPage)
	if runPage.Total != 3 {
		t.Fatalf("personal runs leaked team run: total %d", runPage.Total)
	}

	// --- usage summary: defaults, totals, plan, daily -------------------------
	monthPrompt, monthCompletion, monthTotal, monthCost, monthRuns := sumUsage(seed, monthStart, dayAfterToday)
	todayPrompt, todayCompletion, todayTotal, todayCost, todayRuns := sumUsage(seed, today, dayAfterToday)
	res = c.get("/api/v1/usage/summary").expectStatus(t, http.StatusOK)
	var usage usageData
	res.decode(t, &usage)
	if usage.From != monthStart.Format(dateLayout) || usage.To != today.Format(dateLayout) {
		t.Fatalf("default usage range = %s..%s, want %s..%s", usage.From, usage.To, monthStart.Format(dateLayout), today.Format(dateLayout))
	}
	if usage.PromptTokens != monthPrompt || usage.CompletionTokens != monthCompletion || usage.TotalTokens != monthTotal ||
		usage.CostMicros != monthCost || usage.Runs != monthRuns {
		t.Fatalf("month totals = %+v, want prompt=%d completion=%d total=%d cost=%d runs=%d",
			usage, monthPrompt, monthCompletion, monthTotal, monthCost, monthRuns)
	}
	if len(usage.Daily) != now.Day() {
		t.Fatalf("default daily buckets = %d, want %d (month start..today)", len(usage.Daily), now.Day())
	}
	if usage.Daily[0].Date != monthStart.Format(dateLayout) || usage.Daily[len(usage.Daily)-1].Date != today.Format(dateLayout) {
		t.Fatalf("default daily range = %s..%s", usage.Daily[0].Date, usage.Daily[len(usage.Daily)-1].Date)
	}
	var dailyTotal, dailyPrompt, dailyCompletion int
	var dailyCost int64
	for _, d := range usage.Daily {
		dailyTotal += d.TotalTokens
		dailyPrompt += d.PromptTokens
		dailyCompletion += d.CompletionTokens
		dailyCost += d.CostMicros
	}
	if dailyTotal != monthTotal || dailyPrompt != monthPrompt || dailyCompletion != monthCompletion || dailyCost != monthCost {
		t.Fatalf("daily buckets do not sum to totals: %d/%d/%d/%d vs %d/%d/%d/%d",
			dailyTotal, dailyPrompt, dailyCompletion, dailyCost, monthTotal, monthPrompt, monthCompletion, monthCost)
	}
	wantPlan := planView{Name: "free", MonthlyTokens: 100000, UsedTokens: monthTotal, RemainingTokens: 100000 - monthTotal}
	if usage.Plan != wantPlan {
		t.Fatalf("plan = %+v, want %+v", usage.Plan, wantPlan)
	}

	// Explicit today..today: daily has one bucket, plan stays month-to-date.
	res = c.get("/api/v1/usage/summary?from="+today.Format(dateLayout)+"&to="+today.Format(dateLayout)).expectStatus(t, http.StatusOK)
	var todayUsage usageData
	res.decode(t, &todayUsage)
	if todayUsage.From != today.Format(dateLayout) || todayUsage.To != today.Format(dateLayout) || len(todayUsage.Daily) != 1 {
		t.Fatalf("today usage range = %+v", todayUsage)
	}
	if todayUsage.PromptTokens != todayPrompt || todayUsage.CompletionTokens != todayCompletion || todayUsage.TotalTokens != todayTotal ||
		todayUsage.CostMicros != todayCost || todayUsage.Runs != todayRuns {
		t.Fatalf("today totals = %+v, want prompt=%d completion=%d total=%d cost=%d runs=%d",
			todayUsage, todayPrompt, todayCompletion, todayTotal, todayCost, todayRuns)
	}
	if todayUsage.Daily[0].Date != today.Format(dateLayout) || todayUsage.Daily[0].TotalTokens != todayTotal || todayUsage.Daily[0].Runs != todayRuns {
		t.Fatalf("today daily bucket = %+v", todayUsage.Daily[0])
	}
	if todayUsage.Plan.UsedTokens != monthTotal || todayUsage.Plan.RemainingTokens != 100000-monthTotal {
		t.Fatalf("custom-range plan should stay month-to-date: %+v", todayUsage.Plan)
	}

	// Explicit range: yesterday..today gives two buckets.
	res = c.get("/api/v1/usage/summary?from="+today.AddDate(0, 0, -1).Format(dateLayout)+"&to="+today.Format(dateLayout)).expectStatus(t, http.StatusOK)
	var twoDay usageData
	res.decode(t, &twoDay)
	if len(twoDay.Daily) != 2 {
		t.Fatalf("two-day daily buckets = %d", len(twoDay.Daily))
	}
	// sumUsage over [yesterday, day after today) already covers both days.
	yPrompt, yCompletion, yTotal, yCost, yRuns := sumUsage(seed, today.AddDate(0, 0, -1), dayAfterToday)
	if twoDay.PromptTokens != yPrompt || twoDay.TotalTokens != yTotal ||
		twoDay.CompletionTokens != yCompletion || twoDay.CostMicros != yCost || twoDay.Runs != yRuns {
		t.Fatalf("two-day totals = %+v, want prompt=%d completion=%d total=%d cost=%d runs=%d",
			twoDay, yPrompt, yCompletion, yTotal, yCost, yRuns)
	}

	// Validation of date params.
	c.get("/api/v1/usage/summary?from=2026-13-40").expectError(t, http.StatusBadRequest, "validation_error")
	c.get("/api/v1/usage/summary?to=not-a-date").expectError(t, http.StatusBadRequest, "validation_error")
	body := c.get("/api/v1/usage/summary?from="+today.Format(dateLayout)+"&to="+today.AddDate(0, 0, -1).Format(dateLayout)).expectError(t, http.StatusBadRequest, "validation_error")
	if body.Details["field"] != "from" {
		t.Fatalf("from>to details = %v", body.Details)
	}
	c.get("/api/v1/usage/summary?from="+today.AddDate(-11, 0, 0).Format(dateLayout)+"&to="+today.Format(dateLayout)).
		expectError(t, http.StatusBadRequest, "validation_error")

	// --- overview --------------------------------------------------------------
	res = c.get("/api/v1/overview").expectStatus(t, http.StatusOK)
	var overview overviewData
	res.decode(t, &overview)
	if overview.Stats.Documents != 2 || overview.Stats.KnowledgeBases != 1 ||
		overview.Stats.MonthTokens != monthTotal || overview.Stats.MonthCostMicros != monthCost {
		t.Fatalf("overview stats = %+v", overview.Stats)
	}
	if overview.Plan != wantPlan {
		t.Fatalf("overview plan = %+v, want %+v", overview.Plan, wantPlan)
	}
	if len(overview.RecentDocuments) != 2 || overview.RecentDocuments[0].Title != "论文一" || overview.RecentDocuments[1].Title != "论文二" {
		t.Fatalf("recent documents = %+v", overview.RecentDocuments)
	}
	if len(overview.RecentRuns) != 3 || overview.RecentRuns[0].ID != run1.ID || overview.RecentRuns[1].ID != run2.ID || overview.RecentRuns[2].ID != run3.ID {
		t.Fatalf("recent runs = %+v", overview.RecentRuns)
	}
	if len(overview.UsageDaily) != 14 {
		t.Fatalf("overview usage_daily length = %d, want 14", len(overview.UsageDaily))
	}
	if overview.UsageDaily[0].Date != today.AddDate(0, 0, -13).Format(dateLayout) || overview.UsageDaily[13].Date != today.Format(dateLayout) {
		t.Fatalf("overview usage_daily range = %s..%s", overview.UsageDaily[0].Date, overview.UsageDaily[13].Date)
	}
	for i := 1; i < len(overview.UsageDaily); i++ {
		if overview.UsageDaily[i].Date <= overview.UsageDaily[i-1].Date {
			t.Fatalf("overview usage_daily is not ascending: %+v", overview.UsageDaily)
		}
	}
	_, _, window14Total, _, _ := sumUsage(seed, today.AddDate(0, 0, -13), dayAfterToday)
	var overviewDailyTotal int
	for _, d := range overview.UsageDaily {
		overviewDailyTotal += d.TotalTokens
	}
	if overviewDailyTotal != window14Total {
		t.Fatalf("overview 14-day tokens = %d, want %d", overviewDailyTotal, window14Total)
	}
	if overview.Provider.LLM != "mock" || overview.Provider.Embed != "hash" || overview.Provider.Search != "mock" || !overview.Provider.DemoMode {
		t.Fatalf("overview provider = %+v", overview.Provider)
	}

	// --- space isolation: switch to the team space -----------------------------
	h.switchSpace(c, team.ID)
	res = c.get("/api/v1/runs").expectStatus(t, http.StatusOK)
	res.decode(t, &runPage)
	if runPage.Total != 1 || runPage.Items[0].ID != teamRun.ID {
		t.Fatalf("team runs = %+v", runPage)
	}
	c.get("/api/v1/runs/"+run1.ID).expectError(t, http.StatusNotFound, "not_found")
	res = c.get("/api/v1/runs/"+teamRun.ID).expectStatus(t, http.StatusOK)
	var teamDetail domain.Run
	res.decode(t, &teamDetail)
	if teamDetail.ID != teamRun.ID || teamDetail.SpaceID != team.ID {
		t.Fatalf("team run detail = %+v", teamDetail)
	}
	res = c.get("/api/v1/usage/summary").expectStatus(t, http.StatusOK)
	var teamUsage usageData
	res.decode(t, &teamUsage)
	if teamUsage.TotalTokens != 0 || teamUsage.CostMicros != 0 || teamUsage.Runs != 0 || len(teamUsage.Daily) != now.Day() {
		t.Fatalf("team usage = %+v", teamUsage)
	}
	if teamUsage.Plan.UsedTokens != 0 || teamUsage.Plan.RemainingTokens != 100000 {
		t.Fatalf("team plan = %+v", teamUsage.Plan)
	}
	res = c.get("/api/v1/overview").expectStatus(t, http.StatusOK)
	var teamOverview overviewData
	res.decode(t, &teamOverview)
	if teamOverview.Stats.Documents != 0 || teamOverview.Stats.KnowledgeBases != 0 || teamOverview.Stats.MonthTokens != 0 ||
		teamOverview.Stats.MonthCostMicros != 0 {
		t.Fatalf("team overview stats = %+v", teamOverview.Stats)
	}
	if teamOverview.RecentDocuments == nil || len(teamOverview.RecentDocuments) != 0 {
		t.Fatalf("team recent documents must be [] : %+v", teamOverview.RecentDocuments)
	}
	if len(teamOverview.RecentRuns) != 1 || teamOverview.RecentRuns[0].ID != teamRun.ID {
		t.Fatalf("team recent runs = %+v", teamOverview.RecentRuns)
	}
	for _, d := range teamOverview.UsageDaily {
		if d.TotalTokens != 0 || d.Runs != 0 {
			t.Fatalf("team usage_daily should be zero-filled: %+v", d)
		}
	}
	if teamOverview.Plan.UsedTokens != 0 {
		t.Fatalf("team plan used = %d", teamOverview.Plan.UsedTokens)
	}

	// Back to personal: data is visible again.
	h.switchSpace(c, spaceID)
	c.get("/api/v1/runs/"+run1.ID).expectStatus(t, http.StatusOK)
}
