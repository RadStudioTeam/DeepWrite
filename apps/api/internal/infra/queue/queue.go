// Package queue implements the in-process, bounded ingestion queue used in the
// MVP. It is deliberately small and swappable: jobs are plain payloads, the
// handler is injected by the AI module, and source status in the store is the
// durable record that makes recovery after a restart possible.
package queue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"deepwrite/api/internal/domain"
)

// ErrClosed is returned when a job is enqueued after Stop.
var ErrClosed = errors.New("queue: closed")

// Job is one unit of asynchronous work. For source ingestion, SpaceID/KBID/
// SourceID identify the source; the worker re-reads the source from the store
// so retried or duplicated jobs are idempotent.
type Job struct {
	Type     string `json:"type"`
	SpaceID  string `json:"space_id"`
	KBID     string `json:"kb_id"`
	SourceID string `json:"source_id"`
}

// JobIngestSource is the only job type in the MVP.
const JobIngestSource = "ingest_source"

// SourceStore is the subset of repo.Store the queue needs. Keeping it narrow
// makes the queue testable without a full store implementation.
type SourceStore interface {
	ListSourcesByStatus(ctx context.Context, statuses []string, limit int) ([]domain.Source, error)
	GetSource(ctx context.Context, spaceID, id string) (*domain.Source, error)
	UpdateSource(ctx context.Context, source *domain.Source) error
}

// Handler processes a job. Returning an error makes the queue mark the source
// failed (unless the error was caused by shutdown, in which case the source is
// left for recovery). The AI module's handler performs its own, more specific
// failure marking and run finalization before returning.
type Handler func(ctx context.Context, job Job) error

// Options configures a Queue. Zero values pick safe defaults: 2 workers,
// capacity 128, recovery enabled.
type Options struct {
	Workers  int
	Capacity int
	Store    SourceStore
	Handler  Handler
	Logger   *slog.Logger
	// DisableRecovery skips the pending/processing scan on Start (tests).
	DisableRecovery bool
}

// Queue is a bounded worker pool with graceful Start/Stop.
type Queue struct {
	opts Options

	tasks  chan Job
	stopCh chan struct{}

	mu      sync.Mutex
	started bool
	stopped bool
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

// New builds a queue; call Start to run workers.
func New(opts Options) *Queue {
	if opts.Workers <= 0 {
		opts.Workers = 2
	}
	if opts.Capacity <= 0 {
		opts.Capacity = 128
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	return &Queue{
		opts:   opts,
		tasks:  make(chan Job, opts.Capacity),
		stopCh: make(chan struct{}),
	}
}

// Start launches the worker pool and recovers pending/processing sources.
// Pending sources are enqueued; sources stuck in "processing" are reset to
// "pending" first and then enqueued. Start is idempotent.
func (q *Queue) Start(ctx context.Context) error {
	if q.opts.Handler == nil {
		return errors.New("queue: handler is required")
	}
	q.mu.Lock()
	if q.stopped {
		q.mu.Unlock()
		return ErrClosed
	}
	if q.started {
		q.mu.Unlock()
		return nil
	}
	q.started = true
	q.ctx, q.cancel = context.WithCancel(ctx)
	q.mu.Unlock()

	// Read the recovery set before spawning workers: if the store is broken,
	// Start fails cleanly instead of leaving a half-started pool.
	var pending []domain.Source
	if !q.opts.DisableRecovery && q.opts.Store != nil {
		sources, err := q.opts.Store.ListSourcesByStatus(ctx, []string{domain.SourcePending, domain.SourceProcessing}, 0)
		if err != nil {
			q.mu.Lock()
			q.started = false
			q.stopped = true
			close(q.stopCh)
			q.mu.Unlock()
			q.cancel()
			return fmt.Errorf("queue: recover sources: %w", err)
		}
		pending = sources
	}

	for i := 0; i < q.opts.Workers; i++ {
		q.wg.Add(1)
		go q.worker()
	}

	for i := range pending {
		src := pending[i]
		if src.Status == domain.SourceProcessing {
			// A source stuck in processing from a previous run: reset so the
			// worker treats it as fresh work.
			updated := src
			updated.Status = domain.SourcePending
			updated.Error = ""
			updated.UpdatedAt = time.Now().UTC()
			if err := q.opts.Store.UpdateSource(ctx, &updated); err != nil {
				q.opts.Logger.Warn("queue: cannot reset stuck source", "source_id", src.ID, "error", err)
				continue
			}
		}
		job := Job{Type: JobIngestSource, SpaceID: src.SpaceID, KBID: src.KBID, SourceID: src.ID}
		if err := q.Enqueue(ctx, job); err != nil {
			q.opts.Logger.Warn("queue: cannot enqueue recovered source", "source_id", src.ID, "error", err)
			if errors.Is(err, ErrClosed) || ctx.Err() != nil {
				break
			}
		}
	}
	return nil
}

// Enqueue submits a job. It blocks while the bounded buffer is full, honoring
// ctx and Stop. It never blocks after Stop (returns ErrClosed).
func (q *Queue) Enqueue(ctx context.Context, job Job) error {
	q.mu.Lock()
	if q.stopped {
		q.mu.Unlock()
		return ErrClosed
	}
	stopCh := q.stopCh
	running := q.started
	q.mu.Unlock()
	if !running {
		return errors.New("queue: not started")
	}
	select {
	case q.tasks <- job:
		return nil
	case <-stopCh:
		return ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Stop gracefully stops the pool: no new jobs are accepted, queued jobs that
// have not started are dropped (their sources remain pending and are recovered
// on the next Start), and in-flight jobs are allowed to finish until ctx
// expires. On expiry the worker context is cancelled so providers/embedding
// calls abort; the source is then recovered on the next Start.
func (q *Queue) Stop(ctx context.Context) error {
	q.mu.Lock()
	if q.stopped {
		q.mu.Unlock()
		return nil
	}
	q.stopped = true
	close(q.stopCh)
	started := q.started
	cancel := q.cancel
	q.mu.Unlock()

	if !started {
		return nil
	}
	done := make(chan struct{})
	go func() {
		q.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		if cancel != nil {
			cancel()
		}
		return nil
	case <-ctx.Done():
		if cancel != nil {
			cancel()
		}
		<-done
		return ctx.Err()
	}
}

// Close is an alias for Stop for symmetry with the module lifecycle.
func (q *Queue) Close(ctx context.Context) error { return q.Stop(ctx) }

// Len reports the number of queued (not yet started) jobs.
func (q *Queue) Len() int { return len(q.tasks) }

func (q *Queue) worker() {
	defer q.wg.Done()
	for {
		// Prefer stopping over taking new work.
		select {
		case <-q.stopCh:
			return
		default:
		}
		select {
		case <-q.stopCh:
			return
		case <-q.ctx.Done():
			return
		case job := <-q.tasks:
			select {
			case <-q.stopCh:
				// Dropped before starting; the source stays pending for recovery.
				return
			case <-q.ctx.Done():
				return
			default:
			}
			q.process(job)
		}
	}
}

func (q *Queue) process(job Job) {
	defer func() {
		if r := recover(); r != nil {
			q.opts.Logger.Error("queue: job panicked", "job", job.Type, "source_id", job.SourceID, "panic", fmt.Sprint(r), "stack", string(debug.Stack()))
			q.markFailed(job, errors.New("worker panic"))
		}
	}()
	if err := q.opts.Handler(q.ctx, job); err != nil {
		// A shutdown-induced failure must not mark the source failed: leave it
		// for recovery on the next Start.
		if q.ctx.Err() != nil {
			q.opts.Logger.Warn("queue: job interrupted by shutdown", "job", job.Type, "source_id", job.SourceID)
			return
		}
		q.opts.Logger.Warn("queue: job failed", "job", job.Type, "source_id", job.SourceID, "error", err)
		q.markFailed(job, err)
	}
}

// markFailed is the safety net: if the handler returned without marking the
// source terminal, mark it failed with a safe, user-readable error. It uses a
// detached context so a shutting-down worker context does not prevent the
// update.
func (q *Queue) markFailed(job Job, cause error) {
	if job.Type != JobIngestSource || q.opts.Store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	src, err := q.opts.Store.GetSource(ctx, job.SpaceID, job.SourceID)
	if err != nil {
		return
	}
	if src.Status != domain.SourcePending && src.Status != domain.SourceProcessing {
		return
	}
	src.Status = domain.SourceFailed
	// Do not surface internal/upstream details; the handler is responsible
	// for specific messages, this is the generic fallback.
	src.Error = "处理失败，请稍后重试"
	src.UpdatedAt = time.Now().UTC()
	if err := q.opts.Store.UpdateSource(ctx, src); err != nil {
		q.opts.Logger.Warn("queue: cannot mark source failed", "source_id", job.SourceID, "error", err)
	}
}
