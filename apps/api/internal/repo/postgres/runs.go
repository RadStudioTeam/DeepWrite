package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo"
	"deepwrite/api/internal/repo/internal/rutil"
)

// execer is satisfied by both *pgxpool.Pool and pgx.Tx.
type execer interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
}

// runJSONParams normalises a run's optional jsonb fields for insert/update.
// Snapshots and trace are SQL NULL when absent. Trace is marshalled from the
// caller's spans.
func runJSONParams(run *domain.Run) (input, output, trace any, err error) {
	input, err = jsonParam(run.InputSnapshot)
	if err != nil {
		return nil, nil, nil, err
	}
	output, err = jsonParam(run.OutputSnapshot)
	if err != nil {
		return nil, nil, nil, err
	}
	if len(run.Trace) > 0 {
		b, merr := json.Marshal(run.Trace)
		if merr != nil {
			return nil, nil, nil, fmt.Errorf("postgres: encode trace: %w", merr)
		}
		trace = string(b)
	}
	return input, output, trace, nil
}

func (s *Store) CreateRun(ctx context.Context, run *domain.Run) error {
	if run == nil {
		return fmt.Errorf("postgres: CreateRun: nil run")
	}
	if run.Status == "" {
		run.Status = domain.RunRunning
	}
	rutil.FillNow(&run.CreatedAt)
	var finishedAt any
	if run.FinishedAt != nil {
		t := run.FinishedAt.UTC()
		run.FinishedAt = &t
		finishedAt = t
	}
	input, output, trace, err := runJSONParams(run)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO runs (id, space_id, user_id, kind, status, provider, model, prompt_tokens, completion_tokens,
		                  total_tokens, cost_micros, latency_ms, trace_id, input_snapshot, output_snapshot, trace,
		                  error, document_id, conversation_id, created_at, finished_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21)`,
		run.ID, run.SpaceID, nullableText(run.UserID), run.Kind, run.Status, run.Provider, run.Model,
		run.PromptTokens, run.CompletionTokens, run.TotalTokens, run.CostMicros, run.LatencyMS, run.TraceID,
		input, output, trace, run.Error, nullableText(run.DocumentID), nullableText(run.ConversationID),
		run.CreatedAt, finishedAt)
	return mapErr(err)
}

// finishRunExec applies the terminal update in one statement. Empty status
// keeps the stored status; nil snapshots and an absent trace preserve what was
// stored (COALESCE); everything else (tokens, cost, latency, error,
// finished_at) is replaced. Scoped by id + space.
func finishRunExec(ctx context.Context, q execer, run *domain.Run, input, output, trace any) error {
	tag, err := q.Exec(ctx, `
		UPDATE runs
		SET status = COALESCE(NULLIF($2, ''), status),
		    prompt_tokens = $3,
		    completion_tokens = $4,
		    total_tokens = $5,
		    cost_micros = $6,
		    latency_ms = $7,
		    input_snapshot = COALESCE($8, input_snapshot),
		    output_snapshot = COALESCE($9, output_snapshot),
		    trace = COALESCE($10, trace),
		    error = $11,
		    finished_at = $12
		WHERE id = $1 AND space_id = $13`,
		run.ID, run.Status, run.PromptTokens, run.CompletionTokens, run.TotalTokens, run.CostMicros,
		run.LatencyMS, input, output, trace, run.Error, run.FinishedAt, run.SpaceID)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// FinishRun records the run terminal state; a nil FinishedAt is filled with
// now. Snapshots/trace omitted on the finish call keep their stored values.
func (s *Store) FinishRun(ctx context.Context, run *domain.Run) error {
	if run == nil {
		return fmt.Errorf("postgres: FinishRun: nil run")
	}
	rutil.FillNowPtr(&run.FinishedAt)
	input, output, trace, err := runJSONParams(run)
	if err != nil {
		return err
	}
	return finishRunExec(ctx, s.pool, run, input, output, trace)
}

// FinishRunWithUsage atomically finishes the run and inserts its usage record.
// If usage is non-nil, empty SpaceID/RunID/UserID default from the run and a
// zero CreatedAt becomes now. A duplicate usage id rolls the run update back.
func (s *Store) FinishRunWithUsage(ctx context.Context, run *domain.Run, usage *domain.UsageRecord) error {
	if run == nil {
		return fmt.Errorf("postgres: FinishRunWithUsage: nil run")
	}
	rutil.FillNowPtr(&run.FinishedAt)
	input, output, trace, err := runJSONParams(run)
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
	return s.withTx(ctx, func(tx pgx.Tx) error {
		if err := finishRunExec(ctx, tx, run, input, output, trace); err != nil {
			return err
		}
		if usage != nil {
			if _, err := tx.Exec(ctx, `
				INSERT INTO billing_usage (id, space_id, user_id, run_id, kind, provider, model,
				                           prompt_tokens, completion_tokens, total_tokens, cost_micros, created_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
				usage.ID, usage.SpaceID, nullableText(usage.UserID), usage.RunID, usage.Kind, usage.Provider,
				usage.Model, usage.PromptTokens, usage.CompletionTokens, usage.TotalTokens, usage.CostMicros,
				usage.CreatedAt); err != nil {
				return mapErr(err)
			}
		}
		return nil
	})
}

func (s *Store) GetRun(ctx context.Context, spaceID, id string) (*domain.Run, error) {
	var r domain.Run
	var created time.Time
	var finished pgtype.Timestamptz
	var input, output, traceRaw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id, space_id, COALESCE(user_id, ''), kind, status, provider, model, prompt_tokens,
		       completion_tokens, total_tokens, cost_micros, latency_ms, trace_id,
		       input_snapshot, output_snapshot, trace, error, COALESCE(document_id, ''),
		       COALESCE(conversation_id, ''), created_at, finished_at
		FROM runs WHERE id = $1 AND space_id = $2`, id, spaceID).
		Scan(&r.ID, &r.SpaceID, &r.UserID, &r.Kind, &r.Status, &r.Provider, &r.Model, &r.PromptTokens,
			&r.CompletionTokens, &r.TotalTokens, &r.CostMicros, &r.LatencyMS, &r.TraceID,
			&input, &output, &traceRaw, &r.Error, &r.DocumentID, &r.ConversationID, &created, &finished)
	if err != nil {
		return nil, mapErr(err)
	}
	r.InputSnapshot = rawBytes(input)
	r.OutputSnapshot = rawBytes(output)
	if len(traceRaw) > 0 {
		var spans []domain.TraceSpan
		if err := json.Unmarshal(traceRaw, &spans); err != nil {
			return nil, fmt.Errorf("postgres: GetRun: decode trace: %w", err)
		}
		r.Trace = spans
	}
	r.CreatedAt = utc(created)
	if finished.Valid {
		t := finished.Time.UTC()
		r.FinishedAt = &t
	}
	return &r, nil
}

// ListRuns returns run summaries newest first (created_at desc, id asc),
// optionally filtered by kind and status, with total.
func (s *Store) ListRuns(ctx context.Context, spaceID string, filter repo.RunFilter, limit, offset int) ([]domain.RunSummary, int, error) {
	where := `space_id = $1`
	args := []any{spaceID}
	if filter.Kind != "" {
		args = append(args, filter.Kind)
		where += fmt.Sprintf(` AND kind = $%d`, len(args))
	}
	if filter.Status != "" {
		args = append(args, filter.Status)
		where += fmt.Sprintf(` AND status = $%d`, len(args))
	}

	var total int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM runs WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, mapErr(err)
	}

	args = append(args, clampLimit(limit), clampOffset(offset))
	listSQL := `SELECT id, kind, status, provider, model, prompt_tokens, completion_tokens, total_tokens,
	                   cost_micros, latency_ms, error, created_at
	            FROM runs WHERE ` + where + `
	            ORDER BY created_at DESC, id ASC
	            LIMIT NULLIF($` + fmt.Sprint(len(args)-1) + `::int, 0) OFFSET $` + fmt.Sprint(len(args)) + `::int`
	rows, err := s.pool.Query(ctx, listSQL, args...)
	if err != nil {
		return nil, 0, mapErr(err)
	}
	defer rows.Close()
	out := make([]domain.RunSummary, 0)
	for rows.Next() {
		var r domain.RunSummary
		var created time.Time
		if err := rows.Scan(&r.ID, &r.Kind, &r.Status, &r.Provider, &r.Model, &r.PromptTokens,
			&r.CompletionTokens, &r.TotalTokens, &r.CostMicros, &r.LatencyMS, &r.Error, &created); err != nil {
			return nil, 0, mapErr(err)
		}
		r.CreatedAt = utc(created)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, mapErr(err)
	}
	return out, int(total), nil
}

func (s *Store) InsertUsage(ctx context.Context, usage *domain.UsageRecord) error {
	if usage == nil {
		return fmt.Errorf("postgres: InsertUsage: nil usage record")
	}
	rutil.FillNow(&usage.CreatedAt)
	_, err := s.pool.Exec(ctx, `
		INSERT INTO billing_usage (id, space_id, user_id, run_id, kind, provider, model,
		                           prompt_tokens, completion_tokens, total_tokens, cost_micros, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
		usage.ID, usage.SpaceID, nullableText(usage.UserID), usage.RunID, usage.Kind, usage.Provider,
		usage.Model, usage.PromptTokens, usage.CompletionTokens, usage.TotalTokens, usage.CostMicros,
		usage.CreatedAt)
	return mapErr(err)
}

// UsageSummary aggregates billing_usage for the space in [from, to), grouping
// daily rows by calendar day in the IANA timezone inside SQL, then zero-filling
// a continuous ascending day range From..To in Go (shared helper, same labels
// as the memory store). Runs counts distinct non-empty run ids.
func (s *Store) UsageSummary(ctx context.Context, spaceID string, from, to time.Time, timezone string) (*domain.UsageSummary, error) {
	loc, err := rutil.LoadLocation(timezone)
	if err != nil {
		return nil, fmt.Errorf("postgres: UsageSummary: invalid timezone %q: %w", timezone, err)
	}
	tz := strings.TrimSpace(timezone)
	if tz == "" {
		tz = "UTC"
	}
	fromLabel, toLabel := rutil.UsageRange(from, to, loc)
	summary := &domain.UsageSummary{
		From:  fromLabel,
		To:    toLabel,
		Daily: []domain.DailyUsage{},
	}

	var prompt, completion, total, cost, runs int64
	if err := s.pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(prompt_tokens), 0)::bigint,
		       COALESCE(SUM(completion_tokens), 0)::bigint,
		       COALESCE(SUM(total_tokens), 0)::bigint,
		       COALESCE(SUM(cost_micros), 0)::bigint,
		       COUNT(DISTINCT NULLIF(run_id, ''))
		FROM billing_usage
		WHERE space_id = $1 AND created_at >= $2 AND created_at < $3`,
		spaceID, from, to).Scan(&prompt, &completion, &total, &cost, &runs); err != nil {
		return nil, mapErr(err)
	}
	summary.PromptTokens = int(prompt)
	summary.CompletionTokens = int(completion)
	summary.TotalTokens = int(total)
	summary.CostMicros = cost
	summary.Runs = int(runs)

	rows, err := s.pool.Query(ctx, `
		SELECT to_char(created_at AT TIME ZONE $2, 'YYYY-MM-DD') AS day,
		       SUM(prompt_tokens)::bigint,
		       SUM(completion_tokens)::bigint,
		       SUM(total_tokens)::bigint,
		       SUM(cost_micros)::bigint,
		       COUNT(DISTINCT NULLIF(run_id, ''))
		FROM billing_usage
		WHERE space_id = $1 AND created_at >= $3 AND created_at < $4
		GROUP BY 1`, spaceID, tz, from, to)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	byDay := make(map[string]domain.DailyUsage)
	for rows.Next() {
		var day string
		var p, c, t, costSum, runCount int64
		if err := rows.Scan(&day, &p, &c, &t, &costSum, &runCount); err != nil {
			return nil, mapErr(err)
		}
		byDay[day] = domain.DailyUsage{
			Date:             day,
			PromptTokens:     int(p),
			CompletionTokens: int(c),
			TotalTokens:      int(t),
			CostMicros:       costSum,
			Runs:             int(runCount),
		}
	}
	if err := rows.Err(); err != nil {
		return nil, mapErr(err)
	}
	summary.Daily = rutil.FillDaily(fromLabel, toLabel, loc, byDay)
	return summary, nil
}
