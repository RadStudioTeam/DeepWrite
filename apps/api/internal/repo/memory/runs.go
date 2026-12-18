package memory

import (
	"context"
	"fmt"
	"sort"
	"time"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo"
	"deepwrite/api/internal/repo/internal/rutil"
)

func (s *Store) CreateRun(ctx context.Context, run *domain.Run) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if run == nil {
		return fmt.Errorf("memory: CreateRun: nil run")
	}
	rutil.FillNow(&run.CreatedAt)
	if run.Status == "" {
		run.Status = domain.RunRunning
	}
	if !validRunKind(run.Kind) || !validRunStatus(run.Status) {
		return domain.ErrConflict
	}
	if run.FinishedAt != nil {
		t := run.FinishedAt.UTC()
		run.FinishedAt = &t
	}
	input, err := normRaw(run.InputSnapshot)
	if err != nil {
		return err
	}
	output, err := normRaw(run.OutputSnapshot)
	if err != nil {
		return err
	}
	trace, err := normTrace(run.Trace)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.runs[run.ID]; ok {
		return domain.ErrConflict
	}
	if _, ok := s.spaces[run.SpaceID]; !ok {
		return domain.ErrNotFound
	}
	if run.UserID != "" {
		if _, ok := s.users[run.UserID]; !ok {
			return domain.ErrNotFound
		}
	}
	if run.DocumentID != "" {
		if _, ok := s.documents[run.DocumentID]; !ok {
			return domain.ErrNotFound
		}
	}
	if run.ConversationID != "" {
		if _, ok := s.conversations[run.ConversationID]; !ok {
			return domain.ErrNotFound
		}
	}
	stored := cloneRun(run)
	stored.InputSnapshot = input
	stored.OutputSnapshot = output
	stored.Trace = trace
	s.runs[run.ID] = stored
	return nil
}

// applyFinishLocked updates a stored run's terminal state. Nil input/output
// snapshots and an empty trace do not erase previously stored values
// (COALESCE semantics in Postgres). Callers must hold s.mu for writing.
func (s *Store) applyFinishLocked(run *domain.Run) error {
	existing, ok := s.runs[run.ID]
	if !ok || existing.SpaceID != run.SpaceID {
		return domain.ErrNotFound
	}
	if run.Status == "" {
		run.Status = existing.Status
	}
	if !validRunStatus(run.Status) {
		return domain.ErrConflict
	}
	existing.Status = run.Status
	existing.PromptTokens = run.PromptTokens
	existing.CompletionTokens = run.CompletionTokens
	existing.TotalTokens = run.TotalTokens
	existing.CostMicros = run.CostMicros
	existing.LatencyMS = run.LatencyMS
	existing.Error = run.Error
	existing.FinishedAt = run.FinishedAt
	if run.InputSnapshot != nil {
		existing.InputSnapshot = cloneRaw(run.InputSnapshot)
	}
	if run.OutputSnapshot != nil {
		existing.OutputSnapshot = cloneRaw(run.OutputSnapshot)
	}
	if len(run.Trace) > 0 {
		existing.Trace = cloneTrace(run.Trace)
	}
	return nil
}

// FinishRun records the run terminal state. If FinishedAt is nil it is set to
// now. Callers should pass the full terminal state; snapshots/trace omitted on
// the finish call keep their previously stored values.
func (s *Store) FinishRun(ctx context.Context, run *domain.Run) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if run == nil {
		return fmt.Errorf("memory: FinishRun: nil run")
	}
	rutil.FillNowPtr(&run.FinishedAt)
	input, err := normRaw(run.InputSnapshot)
	if err != nil {
		return err
	}
	output, err := normRaw(run.OutputSnapshot)
	if err != nil {
		return err
	}
	trace, err := normTrace(run.Trace)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	run.InputSnapshot, run.OutputSnapshot, run.Trace = input, output, trace
	return s.applyFinishLocked(run)
}

// FinishRunWithUsage atomically finishes the run and inserts its usage record.
// If usage is non-nil, empty SpaceID/RunID/UserID default from the run and a
// zero CreatedAt becomes now.
func (s *Store) FinishRunWithUsage(ctx context.Context, run *domain.Run, usage *domain.UsageRecord) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if run == nil {
		return fmt.Errorf("memory: FinishRunWithUsage: nil run")
	}
	rutil.FillNowPtr(&run.FinishedAt)
	input, err := normRaw(run.InputSnapshot)
	if err != nil {
		return err
	}
	output, err := normRaw(run.OutputSnapshot)
	if err != nil {
		return err
	}
	trace, err := normTrace(run.Trace)
	if err != nil {
		return err
	}
	if usage != nil {
		if usage.SpaceID == "" {
			usage.SpaceID = run.SpaceID
		}
		if usage.RunID == "" {
			usage.RunID = run.ID
		}
		if usage.UserID == "" {
			usage.UserID = run.UserID
		}
		rutil.FillNow(&usage.CreatedAt)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	run.InputSnapshot, run.OutputSnapshot, run.Trace = input, output, trace
	if _, ok := s.runs[run.ID]; !ok {
		return domain.ErrNotFound
	}
	if usage != nil {
		if err := s.validateUsageLocked(usage); err != nil {
			return err
		}
	}
	if err := s.applyFinishLocked(run); err != nil {
		return err
	}
	if usage != nil {
		s.usage = append(s.usage, cloneUsage(usage))
	}
	return nil
}

func (s *Store) validateUsageLocked(usage *domain.UsageRecord) error {
	for _, u := range s.usage {
		if u.ID == usage.ID {
			return domain.ErrConflict
		}
	}
	if _, ok := s.spaces[usage.SpaceID]; !ok {
		return domain.ErrNotFound
	}
	if usage.UserID != "" {
		if _, ok := s.users[usage.UserID]; !ok {
			return domain.ErrNotFound
		}
	}
	return nil
}

func (s *Store) GetRun(ctx context.Context, spaceID, id string) (*domain.Run, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.runs[id]
	if !ok || r.SpaceID != spaceID {
		return nil, domain.ErrNotFound
	}
	return cloneRun(r), nil
}

// ListRuns returns run summaries newest first (created_at desc, id asc),
// optionally filtered by kind and status, with total.
func (s *Store) ListRuns(ctx context.Context, spaceID string, filter repo.RunFilter, limit, offset int) ([]domain.RunSummary, int, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, 0, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	matched := make([]*domain.Run, 0)
	for _, r := range s.runs {
		if r.SpaceID != spaceID {
			continue
		}
		if filter.Kind != "" && r.Kind != filter.Kind {
			continue
		}
		if filter.Status != "" && r.Status != filter.Status {
			continue
		}
		matched = append(matched, r)
	}
	sort.SliceStable(matched, func(i, j int) bool {
		if !matched[i].CreatedAt.Equal(matched[j].CreatedAt) {
			return matched[i].CreatedAt.After(matched[j].CreatedAt)
		}
		return matched[i].ID < matched[j].ID
	})
	total := len(matched)
	start, end := page(total, limit, offset)
	out := make([]domain.RunSummary, 0, end-start)
	for _, r := range matched[start:end] {
		out = append(out, domain.RunSummary{
			ID:               r.ID,
			Kind:             r.Kind,
			Status:           r.Status,
			Provider:         r.Provider,
			Model:            r.Model,
			PromptTokens:     r.PromptTokens,
			CompletionTokens: r.CompletionTokens,
			TotalTokens:      r.TotalTokens,
			CostMicros:       r.CostMicros,
			LatencyMS:        r.LatencyMS,
			Error:            r.Error,
			CreatedAt:        r.CreatedAt,
		})
	}
	return out, total, nil
}

func (s *Store) InsertUsage(ctx context.Context, usage *domain.UsageRecord) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if usage == nil {
		return fmt.Errorf("memory: InsertUsage: nil usage record")
	}
	rutil.FillNow(&usage.CreatedAt)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.validateUsageLocked(usage); err != nil {
		return err
	}
	s.usage = append(s.usage, cloneUsage(usage))
	return nil
}

// UsageSummary aggregates billing_usage for the space in [from, to). Daily
// buckets are grouped by calendar day in the IANA timezone and zero-filled to
// a continuous ascending range From..To, where From is from in the timezone
// and To is (to-1ns) in the timezone. Runs counts distinct non-empty run ids.
func (s *Store) UsageSummary(ctx context.Context, spaceID string, from, to time.Time, timezone string) (*domain.UsageSummary, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	loc, err := rutil.LoadLocation(timezone)
	if err != nil {
		return nil, fmt.Errorf("memory: UsageSummary: invalid timezone %q: %w", timezone, err)
	}
	fromLabel, toLabel := rutil.UsageRange(from, to, loc)
	summary := &domain.UsageSummary{
		From:  fromLabel,
		To:    toLabel,
		Daily: []domain.DailyUsage{},
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	byDay := make(map[string]domain.DailyUsage)
	dayRunSets := make(map[string]map[string]struct{})
	allRuns := make(map[string]struct{})
	for _, u := range s.usage {
		if u.SpaceID != spaceID {
			continue
		}
		if u.CreatedAt.Before(from) || !u.CreatedAt.Before(to) {
			continue
		}
		summary.PromptTokens += u.PromptTokens
		summary.CompletionTokens += u.CompletionTokens
		summary.TotalTokens += u.TotalTokens
		summary.CostMicros += u.CostMicros
		if u.RunID != "" {
			allRuns[u.RunID] = struct{}{}
		}
		label := rutil.DayLabel(u.CreatedAt, loc)
		d := byDay[label]
		d.PromptTokens += u.PromptTokens
		d.CompletionTokens += u.CompletionTokens
		d.TotalTokens += u.TotalTokens
		d.CostMicros += u.CostMicros
		byDay[label] = d
		if u.RunID != "" {
			if dayRunSets[label] == nil {
				dayRunSets[label] = make(map[string]struct{})
			}
			dayRunSets[label][u.RunID] = struct{}{}
		}
	}
	summary.Runs = len(allRuns)
	for label, set := range dayRunSets {
		d := byDay[label]
		d.Runs = len(set)
		byDay[label] = d
	}
	summary.Daily = rutil.FillDaily(fromLabel, toLabel, loc, byDay)
	return summary, nil
}
