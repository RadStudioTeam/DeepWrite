package queue

import (
	"context"
	"errors"
	"sort"
	"sync"
	"testing"
	"time"

	"deepwrite/api/internal/domain"
)

// fakeSourceStore is a minimal in-memory SourceStore.
type fakeSourceStore struct {
	mu      sync.Mutex
	sources map[string]*domain.Source
	listErr error
}

func newFakeStore(sources ...*domain.Source) *fakeSourceStore {
	s := &fakeSourceStore{sources: map[string]*domain.Source{}}
	for _, src := range sources {
		cp := *src
		s.sources[src.ID] = &cp
	}
	return s
}

func (s *fakeSourceStore) ListSourcesByStatus(ctx context.Context, statuses []string, limit int) ([]domain.Source, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listErr != nil {
		return nil, s.listErr
	}
	want := map[string]bool{}
	for _, st := range statuses {
		want[st] = true
	}
	var out []domain.Source
	for _, src := range s.sources {
		if len(want) == 0 || want[src.Status] {
			out = append(out, *src)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *fakeSourceStore) GetSource(ctx context.Context, spaceID, id string) (*domain.Source, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	src, ok := s.sources[id]
	if !ok || src.SpaceID != spaceID {
		return nil, domain.ErrNotFound
	}
	cp := *src
	return &cp, nil
}

func (s *fakeSourceStore) UpdateSource(ctx context.Context, source *domain.Source) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	existing, ok := s.sources[source.ID]
	if !ok || existing.SpaceID != source.SpaceID {
		return domain.ErrNotFound
	}
	cp := *source
	s.sources[source.ID] = &cp
	return nil
}

func (s *fakeSourceStore) status(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if src, ok := s.sources[id]; ok {
		return src.Status
	}
	return ""
}

func (s *fakeSourceStore) errorOf(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if src, ok := s.sources[id]; ok {
		return src.Error
	}
	return ""
}

func newFakeSourceStore(sources ...*domain.Source) *fakeSourceStore {
	s := &fakeSourceStore{sources: map[string]*domain.Source{}}
	for _, src := range sources {
		cp := *src
		s.sources[src.ID] = &cp
	}
	return s
}

func testSource(id, status string, created time.Time) *domain.Source {
	return &domain.Source{ID: id, KBID: "kb-1", SpaceID: "space-1", Type: domain.SourceTypeNote, Title: id, Status: status, CreatedAt: created, UpdatedAt: created}
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("condition not met within %s", timeout)
}

func TestStartRecoversPendingAndProcessing(t *testing.T) {
	now := time.Now()
	store := newFakeSourceStore(
		testSource("pending", domain.SourcePending, now.Add(-3*time.Second)),
		testSource("stuck", domain.SourceProcessing, now.Add(-2*time.Second)),
		testSource("ready", domain.SourceReady, now.Add(-time.Second)),
	)
	var mu sync.Mutex
	var jobs []string
	observed := map[string]string{}
	// markingHandler marks processed sources ready and records the status seen
	// at handler entry.
	handler := func(ctx context.Context, job Job) error {
		src, err := store.GetSource(ctx, job.SpaceID, job.SourceID)
		if err != nil {
			return nil
		}
		mu.Lock()
		jobs = append(jobs, job.SourceID)
		observed[job.SourceID] = src.Status
		mu.Unlock()
		src.Status = domain.SourceReady
		src.ChunkCount = 1
		return store.UpdateSource(ctx, src)
	}
	q := New(Options{Workers: 2, Store: store, Handler: handler})
	if err := q.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = q.Close(context.Background()) }()

	waitUntil(t, 2*time.Second, func() bool {
		return store.status("pending") == domain.SourceReady && store.status("stuck") == domain.SourceReady
	})
	// Both sources were processed; the stuck one was reset to pending before
	// the handler ran. The already-ready source was not queued.
	mu.Lock()
	defer mu.Unlock()
	if len(jobs) != 2 {
		t.Fatalf("jobs = %v, want 2", jobs)
	}
	seen := map[string]bool{}
	for _, id := range jobs {
		seen[id] = true
		if observed[id] != domain.SourcePending {
			t.Errorf("source %s observed status %q, want pending", id, observed[id])
		}
	}
	if !seen["pending"] || !seen["stuck"] {
		t.Errorf("unexpected jobs: %v", jobs)
	}
	waitUntil(t, 2*time.Second, func() bool { return q.Len() == 0 })
}

func TestEnqueueAfterStopAndIdempotentClose(t *testing.T) {
	store := newFakeSourceStore()
	q := New(Options{Workers: 1, Store: store, Handler: func(ctx context.Context, job Job) error { return nil }, DisableRecovery: true})
	if err := q.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := q.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := q.Close(context.Background()); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if err := q.Enqueue(context.Background(), Job{Type: JobIngestSource, SpaceID: "s", SourceID: "x"}); !errors.Is(err, ErrClosed) {
		t.Fatalf("Enqueue after Stop = %v, want ErrClosed", err)
	}
}

func TestStartRequiresHandler(t *testing.T) {
	q := New(Options{})
	if err := q.Start(context.Background()); err == nil {
		t.Fatalf("Start without handler should fail")
	}
}

func TestStartRaisesStoreErrors(t *testing.T) {
	store := newFakeSourceStore()
	store.listErr = errors.New("store down")
	q := New(Options{Workers: 1, Store: store, Handler: func(ctx context.Context, job Job) error { return nil }})
	if err := q.Start(context.Background()); err == nil || !stringsContains(err.Error(), "recover sources") {
		t.Fatalf("Start error = %v, want wrapped recovery error", err)
	}
	if err := q.Close(context.Background()); err != nil {
		t.Fatalf("Close after failed Start: %v", err)
	}
}

func stringsContains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestGracefulStopDrainsInFlightAndDropsQueued(t *testing.T) {
	started := make(chan string, 8)
	release := make(chan struct{})
	var mu sync.Mutex
	processed := []string{}
	q := New(Options{
		Workers:         1,
		Capacity:        8,
		DisableRecovery: true,
		Handler: func(ctx context.Context, job Job) error {
			started <- job.SourceID
			<-release
			mu.Lock()
			processed = append(processed, job.SourceID)
			mu.Unlock()
			return nil
		},
	})
	if err := q.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	for _, id := range []string{"j1", "j2", "j3"} {
		if err := q.Enqueue(context.Background(), Job{Type: JobIngestSource, SpaceID: "s", SourceID: id}); err != nil {
			t.Fatalf("enqueue %s: %v", id, err)
		}
	}
	select {
	case id := <-started:
		if id != "j1" {
			t.Fatalf("first job = %q, want j1", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("handler did not start")
	}
	stopDone := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		stopDone <- q.Close(ctx)
	}()
	// Give Stop a moment to close the stop channel, then let the in-flight job
	// finish.
	time.Sleep(20 * time.Millisecond)
	close(release)
	select {
	case err := <-stopDone:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("Close did not return")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(processed) != 1 || processed[0] != "j1" {
		t.Fatalf("processed jobs = %v, want only the in-flight j1 (queued jobs are dropped for recovery)", processed)
	}
	select {
	case id := <-started:
		t.Fatalf("queued job %q started after Stop", id)
	default:
	}
}

func TestStopTimeoutCancelsInFlightAndLeavesSourcePending(t *testing.T) {
	now := time.Now()
	store := newFakeSourceStore(testSource("src-1", domain.SourcePending, now))
	started := make(chan struct{})
	cancelled := make(chan struct{})
	q := New(Options{
		Workers:         1,
		Store:           store,
		DisableRecovery: true,
		Handler: func(ctx context.Context, job Job) error {
			close(started)
			<-ctx.Done()
			close(cancelled)
			return ctx.Err()
		},
	})
	if err := q.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := q.Enqueue(context.Background(), Job{Type: JobIngestSource, SpaceID: "space-1", SourceID: "src-1"}); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatalf("handler did not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	err := q.Close(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Close error = %v, want context.DeadlineExceeded", err)
	}
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatalf("handler context was not cancelled on forced stop")
	}
	// Shutdown cancellation must not mark the source failed; it stays pending
	// (or processing) for recovery on the next Start.
	if st := store.status("src-1"); st != domain.SourcePending {
		t.Fatalf("source status = %q after forced stop, want pending (recoverable)", st)
	}
}

func TestHandlerErrorMarksSourceFailed(t *testing.T) {
	now := time.Now()
	store := newFakeSourceStore(testSource("bad", domain.SourcePending, now))
	boom := errors.New("boom")
	q := New(Options{
		Workers:         1,
		Store:           store,
		DisableRecovery: true,
		Handler: func(ctx context.Context, job Job) error {
			// Simulate work in progress: the handler marks processing first.
			src, _ := store.GetSource(ctx, job.SpaceID, job.SourceID)
			src.Status = domain.SourceProcessing
			_ = store.UpdateSource(ctx, src)
			return boom
		},
	})
	if err := q.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = q.Close(context.Background()) }()
	if err := q.Enqueue(context.Background(), Job{Type: JobIngestSource, SpaceID: "space-1", SourceID: "bad"}); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool { return store.status("bad") == domain.SourceFailed })
	if got := store.errorOf("bad"); got != "处理失败，请稍后重试" {
		t.Fatalf("failed source error = %q, want generic safe message", got)
	}
}

func TestPanicInHandlerMarksSourceFailed(t *testing.T) {
	now := time.Now()
	store := newFakeSourceStore(testSource("panic", domain.SourcePending, now))
	q := New(Options{
		Workers:         1,
		Store:           store,
		DisableRecovery: true,
		Handler: func(ctx context.Context, job Job) error {
			panic("unexpected")
		},
	})
	if err := q.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = q.Close(context.Background()) }()
	if err := q.Enqueue(context.Background(), Job{Type: JobIngestSource, SpaceID: "space-1", SourceID: "panic"}); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool { return store.status("panic") == domain.SourceFailed })
	if store.errorOf("panic") == "" {
		t.Fatalf("panicking source should have an error message")
	}
}

func TestHandlerAlreadyFailedSourceIsNotOverwritten(t *testing.T) {
	now := time.Now()
	store := newFakeSourceStore(testSource("specific", domain.SourcePending, now))
	q := New(Options{
		Workers:         1,
		Store:           store,
		DisableRecovery: true,
		Handler: func(ctx context.Context, job Job) error {
			// Handler marks the source failed with a specific message, then
			// returns an error as well.
			src, _ := store.GetSource(ctx, job.SpaceID, job.SourceID)
			src.Status = domain.SourceFailed
			src.Error = "PDF 中没有可提取的文本"
			_ = store.UpdateSource(ctx, src)
			return errors.New("underlying failure")
		},
	})
	if err := q.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = q.Close(context.Background()) }()
	_ = q.Enqueue(context.Background(), Job{Type: JobIngestSource, SpaceID: "space-1", SourceID: "specific"})
	waitUntil(t, 2*time.Second, func() bool { return store.status("specific") == domain.SourceFailed })
	time.Sleep(20 * time.Millisecond)
	if got := store.errorOf("specific"); got != "PDF 中没有可提取的文本" {
		t.Fatalf("queue overwrote the handler's specific error: %q", got)
	}
}

func TestEnqueueBlocksOnFullBufferAndUnblocksOnStop(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	q := New(Options{
		Workers:         1,
		Capacity:        1,
		DisableRecovery: true,
		Handler: func(ctx context.Context, job Job) error {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			return nil
		},
	})
	if err := q.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := q.Enqueue(context.Background(), Job{Type: JobIngestSource, SpaceID: "s", SourceID: "a"}); err != nil {
		t.Fatalf("enqueue a: %v", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatalf("worker did not pick up job a")
	}
	// Fill the single buffer slot; the worker is busy.
	if err := q.Enqueue(context.Background(), Job{Type: JobIngestSource, SpaceID: "s", SourceID: "b"}); err != nil {
		t.Fatalf("enqueue b: %v", err)
	}
	// A further enqueue blocks until a slot frees up.
	got := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		got <- q.Enqueue(ctx, Job{Type: JobIngestSource, SpaceID: "s", SourceID: "c"})
	}()
	select {
	case err := <-got:
		t.Fatalf("enqueue c should block while the buffer is full, got %v", err)
	case <-time.After(40 * time.Millisecond):
	}
	// Stopping unblocks the waiting enqueue with ErrClosed.
	stopDone := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		stopDone <- q.Close(ctx)
	}()
	select {
	case err := <-got:
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("blocked Enqueue error = %v, want ErrClosed", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("blocked Enqueue did not unblock on Stop")
	}
	close(release)
	select {
	case err := <-stopDone:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("Close did not finish")
	}
}

func TestEnqueueHonorsContextWhileBlocked(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	q := New(Options{
		Workers:         1,
		Capacity:        1,
		DisableRecovery: true,
		Handler: func(ctx context.Context, job Job) error {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			return nil
		},
	})
	if err := q.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() {
		close(release)
		_ = q.Close(context.Background())
	}()
	_ = q.Enqueue(context.Background(), Job{SourceID: "a"})
	<-started
	_ = q.Enqueue(context.Background(), Job{SourceID: "b"})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	err := q.Enqueue(ctx, Job{SourceID: "c"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("blocked Enqueue error = %v, want context.DeadlineExceeded", err)
	}
}

func TestWorkerConcurrencyIsBounded(t *testing.T) {
	var mu sync.Mutex
	running := 0
	maxRunning := 0
	release := make(chan struct{})
	started := make(chan string, 8)
	q := New(Options{
		Workers:         2,
		Capacity:        8,
		DisableRecovery: true,
		Handler: func(ctx context.Context, job Job) error {
			mu.Lock()
			running++
			if running > maxRunning {
				maxRunning = running
			}
			mu.Unlock()
			started <- job.SourceID
			<-release
			mu.Lock()
			running--
			mu.Unlock()
			return nil
		},
	})
	if err := q.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	for _, id := range []string{"1", "2", "3", "4"} {
		if err := q.Enqueue(context.Background(), Job{SourceID: id}); err != nil {
			t.Fatalf("enqueue: %v", err)
		}
	}
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatalf("expected two concurrent workers")
		}
	}
	// Give a third potential worker a chance to (incorrectly) start.
	select {
	case id := <-started:
		t.Fatalf("a third job %q started with only 2 workers", id)
	case <-time.After(40 * time.Millisecond):
	}
	mu.Lock()
	if maxRunning > 2 || maxRunning < 1 {
		t.Errorf("max concurrent handlers = %d, want <= 2", maxRunning)
	}
	mu.Unlock()
	close(release)
	waitUntil(t, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return running == 0
	})
	_ = q.Close(context.Background())
}
