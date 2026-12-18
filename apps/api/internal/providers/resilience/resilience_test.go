package resilience

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"deepwrite/api/internal/providers"
)

// scriptedLLM plays back per-attempt errors and stream deltas.
type scriptedLLM struct {
	mu            sync.Mutex
	completeErrs  []error
	streamErrs    []error
	streamDeltas  [][]string
	completeCalls int
	streamCalls   int
	completeText  string
	// alwaysFail makes every Complete call fail with a retryable error (used
	// by breaker tests where the call count changes dynamically).
	alwaysFail bool
}

func (f *scriptedLLM) Name() string  { return "fake" }
func (f *scriptedLLM) Model() string { return "fake-model" }

func (f *scriptedLLM) Complete(ctx context.Context, req providers.ChatRequest) (*providers.ChatResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	idx := f.completeCalls
	f.completeCalls++
	if f.alwaysFail {
		return nil, retryableErr()
	}
	if idx < len(f.completeErrs) && f.completeErrs[idx] != nil {
		return nil, f.completeErrs[idx]
	}
	text := f.completeText
	if text == "" {
		text = "ok"
	}
	return &providers.ChatResult{Text: text, Usage: providers.Usage{PromptTokens: 3, CompletionTokens: 2, TotalTokens: 5}, Provider: "fake", Model: "fake-model"}, nil
}

func (f *scriptedLLM) Stream(ctx context.Context, req providers.ChatRequest, onDelta providers.StreamHandler) (*providers.ChatResult, error) {
	f.mu.Lock()
	idx := f.streamCalls
	f.streamCalls++
	var deltas []string
	if idx < len(f.streamDeltas) {
		deltas = f.streamDeltas[idx]
	}
	var err error
	if idx < len(f.streamErrs) {
		err = f.streamErrs[idx]
	}
	f.mu.Unlock()
	for _, d := range deltas {
		if onDelta != nil {
			if herr := onDelta(d); herr != nil {
				return nil, herr
			}
		}
	}
	if err != nil {
		return nil, err
	}
	return &providers.ChatResult{Text: "ok", Usage: providers.Usage{PromptTokens: 3, CompletionTokens: 2, TotalTokens: 5}, Provider: "fake", Model: "fake-model"}, nil
}

func retryableErr() error {
	return &providers.Error{Provider: "fake", StatusCode: 503, Message: "upstream unavailable", Retryable: true, Err: providers.ErrUnavailable}
}

type sleepRecorder struct {
	mu     sync.Mutex
	delays []time.Duration
	err    error
}

func (s *sleepRecorder) sleep(ctx context.Context, d time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.delays = append(s.delays, d)
	return s.err
}

func (s *sleepRecorder) snapshot() []time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]time.Duration(nil), s.delays...)
}

type observedCall struct {
	provider, op string
	dur          time.Duration
	err          error
}

func collectObserver() (*[]observedCall, func(provider, op string, d time.Duration, err error)) {
	var mu sync.Mutex
	var calls []observedCall
	return &calls, func(provider, op string, d time.Duration, err error) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, observedCall{provider: provider, op: op, dur: d, err: err})
	}
}

func testOptions(sr *sleepRecorder) Options {
	return Options{
		MaxRetries:  2,
		BaseBackoff: time.Millisecond,
		MaxBackoff:  4 * time.Millisecond,
		Sleep:       sr.sleep,
	}
}

func TestCompleteRetriesRetryableErrors(t *testing.T) {
	fake := &scriptedLLM{completeErrs: []error{retryableErr(), retryableErr(), nil}}
	sr := &sleepRecorder{}
	obs, observer := collectObserver()
	opts := testOptions(sr)
	opts.Observer = observer
	w := NewLLM(fake, opts)

	res, err := w.Complete(context.Background(), providers.ChatRequest{})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if res == nil || res.Text != "ok" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if fake.completeCalls != 3 {
		t.Fatalf("complete calls = %d, want 3 (1 + 2 retries)", fake.completeCalls)
	}
	delays := sr.snapshot()
	if len(delays) != 2 {
		t.Fatalf("sleep calls = %d, want 2", len(delays))
	}
	for i, d := range delays {
		if d <= 0 || d > 4*time.Millisecond {
			t.Errorf("backoff[%d] = %v out of range", i, d)
		}
	}
	if len(*obs) != 1 || (*obs)[0].err != nil || (*obs)[0].op != "complete" || (*obs)[0].provider != "fake" {
		t.Fatalf("observer = %+v", *obs)
	}
}

func TestCompleteNoRetryOnPermanentError(t *testing.T) {
	permanent := &providers.Error{Provider: "fake", StatusCode: 400, Message: "bad request"}
	fake := &scriptedLLM{completeErrs: []error{permanent}}
	sr := &sleepRecorder{}
	w := NewLLM(fake, testOptions(sr))
	_, err := w.Complete(context.Background(), providers.ChatRequest{})
	if !errors.Is(err, permanent) {
		t.Fatalf("err = %v, want permanent error", err)
	}
	if fake.completeCalls != 1 {
		t.Fatalf("permanent error was retried: calls=%d", fake.completeCalls)
	}
	if len(sr.snapshot()) != 0 {
		t.Fatalf("permanent error slept")
	}
}

func TestCompleteExhaustsRetriesAndCountsFailure(t *testing.T) {
	fake := &scriptedLLM{completeErrs: []error{retryableErr(), retryableErr(), retryableErr()}}
	sr := &sleepRecorder{}
	obs, observer := collectObserver()
	opts := testOptions(sr)
	opts.Observer = observer
	w := NewLLM(fake, opts)
	_, err := w.Complete(context.Background(), providers.ChatRequest{})
	if err == nil || !errors.Is(err, providers.ErrUnavailable) {
		t.Fatalf("err = %v, want unavailable", err)
	}
	if fake.completeCalls != 3 {
		t.Fatalf("complete calls = %d, want 3", fake.completeCalls)
	}
	if len(*obs) != 1 || (*obs)[0].err == nil {
		t.Fatalf("observer should see the final error: %+v", *obs)
	}
}

func TestRetryAfterHonored(t *testing.T) {
	ra := &providers.Error{Provider: "fake", StatusCode: 429, Retryable: true, RetryAfter: 1500 * time.Millisecond, Err: providers.ErrUnavailable}
	fake := &scriptedLLM{completeErrs: []error{ra, nil}}
	sr := &sleepRecorder{}
	opts := testOptions(sr)
	opts.MaxRetries = 1
	w := NewLLM(fake, opts)
	if _, err := w.Complete(context.Background(), providers.ChatRequest{}); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	delays := sr.snapshot()
	if len(delays) != 1 || delays[0] != 1500*time.Millisecond {
		t.Fatalf("sleep delays = %v, want Retry-After 1.5s", delays)
	}
}

func TestRetryAfterIsCapped(t *testing.T) {
	ra := &providers.Error{Provider: "fake", StatusCode: 429, Retryable: true, RetryAfter: time.Hour, Err: providers.ErrUnavailable}
	fake := &scriptedLLM{completeErrs: []error{ra, nil}}
	sr := &sleepRecorder{}
	opts := testOptions(sr)
	opts.MaxRetries = 1
	w := NewLLM(fake, opts)
	if _, err := w.Complete(context.Background(), providers.ChatRequest{}); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	delays := sr.snapshot()
	if len(delays) != 1 || delays[0] != maxRetryAfter {
		t.Fatalf("sleep delays = %v, want capped %v", delays, maxRetryAfter)
	}
}

func TestStreamRetriesBeforeFirstDelta(t *testing.T) {
	fake := &scriptedLLM{
		streamErrs:   []error{retryableErr(), nil},
		streamDeltas: [][]string{nil, {"你", "好"}},
	}
	sr := &sleepRecorder{}
	w := NewLLM(fake, testOptions(sr))
	var got []string
	res, err := w.Stream(context.Background(), providers.ChatRequest{}, func(d string) error {
		got = append(got, d)
		return nil
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if res == nil || res.Text != "ok" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if fake.streamCalls != 2 {
		t.Fatalf("stream calls = %d, want 2", fake.streamCalls)
	}
	if len(got) != 2 || got[0] != "你" || got[1] != "好" {
		t.Fatalf("deltas = %v", got)
	}
}

func TestStreamDoesNotRetryAfterDelta(t *testing.T) {
	fake := &scriptedLLM{
		streamErrs:   []error{retryableErr(), nil},
		streamDeltas: [][]string{{"部分内容"}, {"不应出现"}},
	}
	sr := &sleepRecorder{}
	w := NewLLM(fake, testOptions(sr))
	var got []string
	_, err := w.Stream(context.Background(), providers.ChatRequest{}, func(d string) error {
		got = append(got, d)
		return nil
	})
	if err == nil || !errors.Is(err, providers.ErrUnavailable) {
		t.Fatalf("err = %v, want unavailable", err)
	}
	if fake.streamCalls != 1 {
		t.Fatalf("stream was retried after a delta: calls=%d", fake.streamCalls)
	}
	if len(got) != 1 || got[0] != "部分内容" {
		t.Fatalf("deltas = %v", got)
	}
	if len(sr.snapshot()) != 0 {
		t.Fatalf("no sleep should happen after a delta")
	}
}

func TestStreamHandlerErrorStopsAndIsNotRetried(t *testing.T) {
	fake := &scriptedLLM{streamDeltas: [][]string{{"a", "b"}}}
	sr := &sleepRecorder{}
	w := NewLLM(fake, testOptions(sr))
	boom := errors.New("client write failed")
	_, err := w.Stream(context.Background(), providers.ChatRequest{}, func(d string) error { return boom })
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want handler error", err)
	}
	if fake.streamCalls != 1 {
		t.Fatalf("stream calls = %d, want 1", fake.streamCalls)
	}
	if len(sr.snapshot()) != 0 {
		t.Fatalf("handler error must not trigger a retry sleep")
	}
}

func TestStreamRetryAfterBeforeDelta(t *testing.T) {
	ra := &providers.Error{Provider: "fake", StatusCode: 429, Retryable: true, RetryAfter: 2 * time.Second, Err: providers.ErrUnavailable}
	fake := &scriptedLLM{streamErrs: []error{ra, nil}, streamDeltas: [][]string{nil, {"ok"}}}
	sr := &sleepRecorder{}
	opts := testOptions(sr)
	opts.MaxRetries = 1
	w := NewLLM(fake, opts)
	var got []string
	if _, err := w.Stream(context.Background(), providers.ChatRequest{}, func(d string) error {
		got = append(got, d)
		return nil
	}); err != nil {
		t.Fatalf("Stream: %v", err)
	}
	delays := sr.snapshot()
	if len(delays) != 1 || delays[0] != 2*time.Second {
		t.Fatalf("sleep delays = %v, want 2s Retry-After", delays)
	}
	if len(got) != 1 || got[0] != "ok" {
		t.Fatalf("deltas = %v", got)
	}
}

// TestCircuitBreakerOpensAfterConsecutiveFailures covers the 5-failure/30s
// default semantics with test-tuned thresholds and an injected clock.
func TestCircuitBreakerOpensAfterConsecutiveFailures(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	clock := func() time.Time { return now }
	fake := &scriptedLLM{alwaysFail: true}
	sr := &sleepRecorder{}
	w := NewLLM(fake, Options{
		MaxRetries:       0,
		BreakerThreshold: 2,
		BreakerOpenFor:   100 * time.Millisecond,
		Now:              clock,
		Sleep:            sr.sleep,
	})
	ctx := context.Background()
	// Two consecutive failures open the breaker.
	if _, err := w.Complete(ctx, providers.ChatRequest{}); err == nil {
		t.Fatalf("call 1 should fail")
	}
	if _, err := w.Complete(ctx, providers.ChatRequest{}); err == nil {
		t.Fatalf("call 2 should fail")
	}
	// Third call fails fast without touching the provider.
	_, err := w.Complete(ctx, providers.ChatRequest{})
	if err == nil || !errors.Is(err, providers.ErrUnavailable) {
		t.Fatalf("open breaker err = %v, want unavailable", err)
	}
	if fake.completeCalls != 2 {
		t.Fatalf("provider called while breaker open: calls=%d", fake.completeCalls)
	}
	// Still inside the open window: fail fast.
	now = now.Add(50 * time.Millisecond)
	if _, err := w.Complete(ctx, providers.ChatRequest{}); err == nil {
		t.Fatalf("call inside open window should fail")
	}
	if fake.completeCalls != 2 {
		t.Fatalf("provider called inside open window: calls=%d", fake.completeCalls)
	}
	// After the open window a single probe is allowed; make it succeed.
	now = now.Add(60 * time.Millisecond)
	fake.alwaysFail = false
	if _, err := w.Complete(ctx, providers.ChatRequest{}); err != nil {
		t.Fatalf("half-open probe should succeed: %v", err)
	}
	if fake.completeCalls != 3 {
		t.Fatalf("probe calls = %d, want 3", fake.completeCalls)
	}
	// Success closed the breaker: the next failure is counted but does not open.
	fake.alwaysFail = true
	if _, err := w.Complete(ctx, providers.ChatRequest{}); err == nil {
		t.Fatalf("expected failure")
	}
	if fake.completeCalls != 4 {
		t.Fatalf("calls = %d, want 4", fake.completeCalls)
	}
	// Second consecutive failure re-opens it.
	if _, err := w.Complete(ctx, providers.ChatRequest{}); err == nil {
		t.Fatalf("expected failure")
	}
	if fake.completeCalls != 5 {
		t.Fatalf("calls = %d, want 5", fake.completeCalls)
	}
	if _, err := w.Complete(ctx, providers.ChatRequest{}); err == nil {
		t.Fatalf("breaker should be open again")
	}
	if fake.completeCalls != 5 {
		t.Fatalf("provider called while re-opened: calls=%d", fake.completeCalls)
	}
}

func TestCircuitBreakerProbeFailureReopens(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	clock := func() time.Time { return now }
	fake := &scriptedLLM{alwaysFail: true}
	sr := &sleepRecorder{}
	w := NewLLM(fake, Options{MaxRetries: 0, BreakerThreshold: 1, BreakerOpenFor: 10 * time.Millisecond, Now: clock, Sleep: sr.sleep})
	ctx := context.Background()
	_, _ = w.Complete(ctx, providers.ChatRequest{}) // opens (threshold 1)
	if fake.completeCalls != 1 {
		t.Fatalf("calls = %d", fake.completeCalls)
	}
	now = now.Add(11 * time.Millisecond)
	_, _ = w.Complete(ctx, providers.ChatRequest{}) // probe fails -> reopen
	if fake.completeCalls != 2 {
		t.Fatalf("probe not attempted: calls=%d", fake.completeCalls)
	}
	// Immediately after a failed probe the breaker is open again.
	if _, err := w.Complete(ctx, providers.ChatRequest{}); err == nil {
		t.Fatalf("expected fail-fast after failed probe")
	}
	if fake.completeCalls != 2 {
		t.Fatalf("provider called while re-opened: calls=%d", fake.completeCalls)
	}
	// A later probe can recover.
	now = now.Add(11 * time.Millisecond)
	fake.alwaysFail = false
	if _, err := w.Complete(ctx, providers.ChatRequest{}); err != nil {
		t.Fatalf("recovery probe: %v", err)
	}
	if fake.completeCalls != 3 {
		t.Fatalf("calls = %d, want 3", fake.completeCalls)
	}
}

func TestCircuitBreakerIgnoresPermanentClientErrors(t *testing.T) {
	fake := &scriptedLLM{}
	permanent := &providers.Error{Provider: "fake", StatusCode: 400, Message: "bad request"}
	fake.completeErrs = []error{permanent, permanent, permanent, permanent, permanent, permanent, permanent, permanent}
	w := NewLLM(fake, Options{MaxRetries: 0, BreakerThreshold: 2, BreakerOpenFor: time.Hour, Sleep: (&sleepRecorder{}).sleep})
	for i := 0; i < 5; i++ {
		if _, err := w.Complete(context.Background(), providers.ChatRequest{}); !errors.Is(err, permanent) {
			t.Fatalf("call %d err = %v", i, err)
		}
	}
	if fake.completeCalls != 5 {
		t.Fatalf("permanent errors opened the breaker: calls=%d", fake.completeCalls)
	}
}

// countingEmbedder is a scripted embedder.
type countingEmbedder struct {
	mu    sync.Mutex
	errs  []error
	calls int
}

func (c *countingEmbedder) Name() string    { return "fake" }
func (c *countingEmbedder) Model() string   { return "fake-embed" }
func (c *countingEmbedder) Dimensions() int { return 4 }
func (c *countingEmbedder) Embed(ctx context.Context, texts []string) (*providers.EmbedResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	idx := c.calls
	c.calls++
	if idx < len(c.errs) && c.errs[idx] != nil {
		return nil, c.errs[idx]
	}
	vecs := make([][]float32, len(texts))
	for i := range texts {
		vecs[i] = []float32{1, 0, 0, 0}
	}
	return &providers.EmbedResult{Vectors: vecs, Usage: providers.Usage{PromptTokens: 10, TotalTokens: 10}, Provider: "fake", Model: "fake-embed"}, nil
}

func TestEmbedderRetryAndBreaker(t *testing.T) {
	emb := &countingEmbedder{errs: []error{retryableErr(), retryableErr(), nil}}
	sr := &sleepRecorder{}
	obs, observer := collectObserver()
	opts := testOptions(sr)
	opts.Observer = observer
	w := NewEmbedder(emb, opts)
	res, err := w.Embed(context.Background(), []string{"a", "b"})
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if len(res.Vectors) != 2 || emb.calls != 3 {
		t.Fatalf("embed calls = %d, vectors=%d", emb.calls, len(res.Vectors))
	}
	if len(*obs) != 1 || (*obs)[0].op != "embed" || (*obs)[0].err != nil {
		t.Fatalf("observer = %+v", *obs)
	}

	// A permanently failing embedder opens the breaker after the threshold.
	emb2 := &countingEmbedder{errs: []error{retryableErr(), retryableErr(), retryableErr(), retryableErr()}}
	sr2 := &sleepRecorder{}
	w2 := NewEmbedder(emb2, Options{MaxRetries: 0, BreakerThreshold: 2, BreakerOpenFor: time.Hour, Sleep: sr2.sleep})
	if _, err := w2.Embed(context.Background(), []string{"a"}); err == nil {
		t.Fatalf("expected failure 1")
	}
	if _, err := w2.Embed(context.Background(), []string{"a"}); err == nil {
		t.Fatalf("expected failure 2")
	}
	_, err = w2.Embed(context.Background(), []string{"a"})
	if err == nil || !errors.Is(err, providers.ErrUnavailable) {
		t.Fatalf("open breaker err = %v", err)
	}
	if emb2.calls != 2 {
		t.Fatalf("embedder called while breaker open: calls=%d", emb2.calls)
	}
}

func TestEmbedderNoRetryOnPermanent(t *testing.T) {
	permanent := &providers.Error{Provider: "fake", StatusCode: 401, Message: "bad key"}
	emb := &countingEmbedder{errs: []error{permanent}}
	w := NewEmbedder(emb, testOptions(&sleepRecorder{}))
	if _, err := w.Embed(context.Background(), []string{"a"}); !errors.Is(err, permanent) {
		t.Fatalf("err = %v", err)
	}
	if emb.calls != 1 {
		t.Fatalf("permanent error retried: calls=%d", emb.calls)
	}
}

func TestCanceledContextIsNotRetried(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	fake := &scriptedLLM{completeErrs: []error{context.Canceled}}
	sr := &sleepRecorder{}
	w := NewLLM(fake, testOptions(sr))
	if _, err := w.Complete(ctx, providers.ChatRequest{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want canceled", err)
	}
	if fake.completeCalls != 1 {
		t.Fatalf("canceled call retried: calls=%d", fake.completeCalls)
	}
}
