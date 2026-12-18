package httpapi

import (
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo"
)

const (
	// maxUsageRangeDays caps /usage/summary ranges so a single request cannot
	// ask the store to materialize millions of daily buckets. Ten years is far
	// beyond any UI need while staying bounded.
	maxUsageRangeDays = 3660
	dateLayout        = "2006-01-02"
)

// planView is the plan object shared by /usage/summary and /overview.
type planView struct {
	Name            string `json:"name"`
	MonthlyTokens   int    `json:"monthly_tokens"`
	UsedTokens      int    `json:"used_tokens"`
	RemainingTokens int    `json:"remaining_tokens"`
}

// usageSummaryResponse flattens domain.UsageSummary (from, to, totals, runs,
// daily) and adds the plan object.
type usageSummaryResponse struct {
	domain.UsageSummary
	Plan planView `json:"plan"`
}

type overviewStats struct {
	Documents       int   `json:"documents"`
	KnowledgeBases  int   `json:"knowledge_bases"`
	MonthTokens     int   `json:"month_tokens"`
	MonthCostMicros int64 `json:"month_cost_micros"`
}

type overviewProvider struct {
	LLM      string `json:"llm"`
	Embed    string `json:"embed"`
	Search   string `json:"search"`
	DemoMode bool   `json:"demo_mode"`
}

type overviewResponse struct {
	Stats           overviewStats            `json:"stats"`
	Plan            planView                 `json:"plan"`
	RecentDocuments []domain.DocumentSummary `json:"recent_documents"`
	RecentRuns      []domain.RunSummary      `json:"recent_runs"`
	UsageDaily      []domain.DailyUsage      `json:"usage_daily"`
	Provider        overviewProvider         `json:"provider"`
}

// today returns local midnight for now (now must already be in s.loc).
func (s *Server) today(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, s.loc)
}

// monthStart returns local midnight on the first day of now's month.
func (s *Server) monthStart(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, s.loc)
}

func (s *Server) planView(usedMonthTokens int) planView {
	name := s.cfg.Quota.PlanName
	if name == "" {
		name = domain.PlanFree
	}
	monthly := s.cfg.Quota.MonthlyTokens
	remaining := monthly - usedMonthTokens
	if remaining < 0 {
		remaining = 0
	}
	return planView{
		Name:            name,
		MonthlyTokens:   monthly,
		UsedTokens:      usedMonthTokens,
		RemainingTokens: remaining,
	}
}

// parseUsageRange resolves the inclusive from/to date query parameters in the
// deployment timezone. Defaults: first day of the current month through today.
// from > to or a range over ten years is a 400.
func (s *Server) parseUsageRange(c *gin.Context, now time.Time) (from, to time.Time, aerr *APIError) {
	from = s.monthStart(now)
	to = s.today(now)
	if raw := strings.TrimSpace(c.Query("from")); raw != "" {
		d, err := time.ParseInLocation(dateLayout, raw, s.loc)
		if err != nil {
			return time.Time{}, time.Time{}, validationError("from 日期格式无效，应为 YYYY-MM-DD", map[string]any{"field": "from"})
		}
		from = d
	}
	if raw := strings.TrimSpace(c.Query("to")); raw != "" {
		d, err := time.ParseInLocation(dateLayout, raw, s.loc)
		if err != nil {
			return time.Time{}, time.Time{}, validationError("to 日期格式无效，应为 YYYY-MM-DD", map[string]any{"field": "to"})
		}
		to = d
	}
	if from.After(to) {
		return time.Time{}, time.Time{}, validationError("开始日期不能晚于结束日期", map[string]any{"field": "from"})
	}
	if int(to.Sub(from)/(24*time.Hour)) > maxUsageRangeDays {
		return time.Time{}, time.Time{}, validationError("查询时间范围不能超过 10 年", map[string]any{"field": "to"})
	}
	return from, to, nil
}

// handleUsageSummary serves GET /usage/summary?from=&to=. from/to are
// inclusive dates in APP_TIMEZONE (default: current month through today). The
// store's half-open [from, to) API is fed start-of-from and the day after to.
// plan.used_tokens is always the current month-to-date total.
func (s *Server) handleUsageSummary(c *gin.Context) {
	info, ok := MustAuth(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	now := time.Now().In(s.loc)
	from, to, aerr := s.parseUsageRange(c, now)
	if aerr != nil {
		WriteError(c, aerr)
		return
	}
	summary, err := s.store.UsageSummary(ctx, info.SpaceID, from, to.AddDate(0, 0, 1), s.tzName)
	if err != nil {
		WriteError(c, Internal(err))
		return
	}
	monthSummary, err := s.store.UsageSummary(ctx, info.SpaceID, s.monthStart(now), s.today(now).AddDate(0, 0, 1), s.tzName)
	if err != nil {
		WriteError(c, Internal(err))
		return
	}
	if summary == nil {
		summary = &domain.UsageSummary{
			From:  from.Format(dateLayout),
			To:    to.Format(dateLayout),
			Daily: []domain.DailyUsage{},
		}
	}
	if summary.Daily == nil {
		summary.Daily = []domain.DailyUsage{}
	}
	used := 0
	if monthSummary != nil {
		used = monthSummary.TotalTokens
	}
	JSON(c, http.StatusOK, usageSummaryResponse{
		UsageSummary: *summary,
		Plan:         s.planView(used),
	})
}

// handleOverview serves GET /overview: space counters, plan, the four most
// recently updated documents, five most recent runs, usage for the last 14
// days including today, and provider/demo info.
func (s *Server) handleOverview(c *gin.Context) {
	info, ok := MustAuth(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	now := time.Now().In(s.loc)
	monthStart := s.monthStart(now)
	dayAfterToday := s.today(now).AddDate(0, 0, 1)

	monthUsage, err := s.store.UsageSummary(ctx, info.SpaceID, monthStart, dayAfterToday, s.tzName)
	if err != nil {
		WriteError(c, Internal(err))
		return
	}
	docCount, err := s.store.CountDocuments(ctx, info.SpaceID)
	if err != nil {
		WriteError(c, Internal(err))
		return
	}
	kbCount, err := s.store.CountKnowledgeBases(ctx, info.SpaceID)
	if err != nil {
		WriteError(c, Internal(err))
		return
	}
	recentDocs, _, err := s.store.ListDocuments(ctx, info.SpaceID, "", 4, 0)
	if err != nil {
		WriteError(c, Internal(err))
		return
	}
	recentRuns, _, err := s.store.ListRuns(ctx, info.SpaceID, repo.RunFilter{}, 5, 0)
	if err != nil {
		WriteError(c, Internal(err))
		return
	}
	dailySummary, err := s.store.UsageSummary(ctx, info.SpaceID, s.today(now).AddDate(0, 0, -13), dayAfterToday, s.tzName)
	if err != nil {
		WriteError(c, Internal(err))
		return
	}

	monthTokens := 0
	monthCost := int64(0)
	if monthUsage != nil {
		monthTokens = monthUsage.TotalTokens
		monthCost = monthUsage.CostMicros
	}
	if recentDocs == nil {
		recentDocs = []domain.DocumentSummary{}
	}
	if recentRuns == nil {
		recentRuns = []domain.RunSummary{}
	}
	daily := []domain.DailyUsage{}
	if dailySummary != nil && dailySummary.Daily != nil {
		daily = dailySummary.Daily
	}
	JSON(c, http.StatusOK, overviewResponse{
		Stats: overviewStats{
			Documents:       docCount,
			KnowledgeBases:  kbCount,
			MonthTokens:     monthTokens,
			MonthCostMicros: monthCost,
		},
		Plan:            s.planView(monthTokens),
		RecentDocuments: recentDocs,
		RecentRuns:      recentRuns,
		UsageDaily:      daily,
		Provider: overviewProvider{
			LLM:      s.cfg.LLM.Provider,
			Embed:    s.cfg.Embed.Provider,
			Search:   s.cfg.Search.Provider,
			DemoMode: s.cfg.DemoMode(),
		},
	})
}

// runKinds and runStatuses are the documented filter values. "embedding" is a
// usage kind that may also appear as a run kind; domain does not define a
// constant for it.
var runKinds = map[string]struct{}{
	domain.RunKindCompose: {},
	domain.RunKindChat:    {},
	"embedding":           {},
	domain.RunKindIngest:  {},
}

var runStatuses = map[string]struct{}{
	domain.RunRunning:   {},
	domain.RunSucceeded: {},
	domain.RunFailed:    {},
	domain.RunCancelled: {},
}

// handleListRuns serves GET /runs?kind=&status=&limit=&offset= (newest first).
// Unknown kind/status values are rejected instead of silently ignored.
func (s *Server) handleListRuns(c *gin.Context) {
	info, ok := MustAuth(c)
	if !ok {
		return
	}
	kind := strings.TrimSpace(c.Query("kind"))
	status := strings.TrimSpace(c.Query("status"))
	if kind != "" {
		if _, valid := runKinds[kind]; !valid {
			WriteError(c, validationError("无效的 kind 参数", map[string]any{"field": "kind"}))
			return
		}
	}
	if status != "" {
		if _, valid := runStatuses[status]; !valid {
			WriteError(c, validationError("无效的 status 参数", map[string]any{"field": "status"}))
			return
		}
	}
	limit, offset := Pagination(c)
	runs, total, err := s.store.ListRuns(c.Request.Context(), info.SpaceID, repo.RunFilter{Kind: kind, Status: status}, limit, offset)
	if err != nil {
		WriteError(c, Internal(err))
		return
	}
	if runs == nil {
		runs = []domain.RunSummary{}
	}
	JSON(c, http.StatusOK, List{Items: runs, Total: total, Limit: limit, Offset: offset})
}

// handleGetRun serves GET /runs/:id with the full run (snapshots, trace,
// finished_at). Runs outside the active space are 404.
func (s *Server) handleGetRun(c *gin.Context) {
	info, ok := MustAuth(c)
	if !ok {
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	if id == "" || len(id) > maxIDLen {
		WriteError(c, NotFound(""))
		return
	}
	run, err := s.store.GetRun(c.Request.Context(), info.SpaceID, id)
	if err != nil {
		WriteError(c, err)
		return
	}
	if run == nil {
		WriteError(c, NotFound(""))
		return
	}
	JSON(c, http.StatusOK, run)
}
