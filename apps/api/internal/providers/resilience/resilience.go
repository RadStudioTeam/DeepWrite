// Package resilience wraps provider adapters with the reliability behavior
// required by the API contract: bounded retries with jittered backoff on
// 429/5xx/network errors (never after a streamed delta), Retry-After support,
// and a per-provider circuit breaker that opens after a run of consecutive
// failures.
package resilience

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"time"

	"deepwrite/api/internal/providers"
)

const (
	defaultThreshold = 5
	defaultOpenFor   = 30 * time.Second
	defaultBase      = 200 * time.Millisecond
	defaultMax       = 4 * time.Second
	maxRetryAfter    = 10 * time.Second
)

// Options tunes retries, the circuit breaker and test hooks. Zero values pick
// production defaults.
type Options struct {
	// MaxRetries is the number of retries after the first attempt (cfg.LLM.MaxRetries).
	MaxRetries int
	// BaseBackoff and MaxBackoff bound the exponential jittered backoff.
	BaseBackoff time.Duration
	MaxBackoff  time.Duration
	// BreakerThreshold consecutive failures open the breaker; it stays open
	// for BreakerOpenFor before allowing a single probe.
	BreakerThreshold int
	BreakerOpenFor   time.Duration
	// Sleep is injectable for tests; default waits with context cancellation.
	Sleep func(ctx context.Context, d time.Duration) error
	// Now is injectable for tests; defaults to time.Now.
	Now func() time.Time
	// Observer is called once per logical provider call with its final outcome.
	// aiapi uses it to record Prometheus metrics.
	Observer func(provider, operation string, duration time.Duration, err error)
}

func (o *Options) defaults() {
	if o.BaseBackoff <= 0 {
		o.BaseBackoff = defaultBase
	}
	if o.MaxBackoff <= 0 {
		o.MaxBackoff = defaultMax
	}
	if o.BreakerThreshold <= 0 {
		o.BreakerThreshold = defaultThreshold
	}
	if o.BreakerOpenFor <= 0 {
		o.BreakerOpenFor = defaultOpenFor
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Sleep == nil {
		o.Sleep = sleepCtx
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// breaker is a consecutive-failure circuit breaker. Closed → allow all;
// after threshold failures it opens for openFor; then one probe is allowed; a
// successful probe closes it, a failed probe re-opens it.
type breaker struct {
	mu        sync.Mutex
	name      string
	threshold int
	openFor   time.Duration
	now       func() time.Time

	failures  int
	openUntil time.Time
	probing   bool
}

func newBreaker(name string, opts Options) *breaker {
	return &breaker{name: name, threshold: opts.BreakerThreshold, openFor: opts.BreakerOpenFor, now: opts.Now}
}

// allow reports whether a call may proceed. It returns a normalized
// provider error when the circuit is open.
func (b *breaker) allow() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.openUntil.IsZero() {
		return nil
	}
	now := b.now()
	if now.Before(b.openUntil) {
		return &providers.Error{
			Provider:   b.name,
			Message:    "circuit breaker open",
			Retryable:  true,
			RetryAfter: b.openUntil.Sub(now),
			Err:        providers.ErrUnavailable,
		}
	}
	if b.probing {
		return &providers.Error{
			Provider:  b.name,
			Message:   "circuit breaker half-open probe in flight",
			Retryable: true,
			Err:       providers.ErrUnavailable,
		}
	}
	// Half-open: allow exactly one probe.
	b.probing = true
	return nil
}

func (b *breaker) success() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.failures = 0
	b.openUntil = time.Time{}
	b.probing = false
}

func (b *breaker) failure() {
	b.mu.Lock()
	defer b.mu.Unlock()
	probe := b.probing
	b.probing = false
	if probe || !b.openUntil.IsZero() {
		b.openUntil = b.now().Add(b.openFor)
		b.failures = 0
		return
	}
	b.failures++
	if b.failures >= b.threshold {
		b.failures = 0
		b.openUntil = b.now().Add(b.openFor)
	}
}

// shouldTrip reports whether err counts toward the breaker. Client
// disconnects and permanent 4xx upstream errors (bad request, auth) do not.
func shouldTrip(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	var pe *providers.Error
	if errors.As(err, &pe) {
		if pe.StatusCode >= 400 && pe.StatusCode < 500 && pe.StatusCode != 429 && pe.StatusCode != 408 {
			return false
		}
	}
	return true
}

// isRetryable reports whether an error should be retried before any output has
// been emitted.
func isRetryable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var pe *providers.Error
	if errors.As(err, &pe) {
		return pe.Retryable || pe.StatusCode == 429 || pe.StatusCode == 408 || pe.StatusCode >= 500 || errors.Is(pe.Err, providers.ErrUnavailable)
	}
	return errors.Is(err, providers.ErrUnavailable)
}

func retryAfterOf(err error) time.Duration {
	var pe *providers.Error
	if errors.As(err, &pe) && pe.RetryAfter > 0 {
		if pe.RetryAfter > maxRetryAfter {
			return maxRetryAfter
		}
		return pe.RetryAfter
	}
	return 0
}

// backoff computes the jittered delay before retry number attempt (0-based).
func backoff(attempt int, opts Options) time.Duration {
	d := opts.BaseBackoff
	for i := 0; i < attempt && d < opts.MaxBackoff; i++ {
		d *= 2
	}
	if d > opts.MaxBackoff {
		d = opts.MaxBackoff
	}
	if d <= 0 {
		return 0
	}
	// Up to +50% jitter.
	jitter := time.Duration(rand.Int64N(int64(d/2) + 1))
	return d + jitter
}

// observe is a nil-safe Observer call.
func observe(opts Options, provider, op string, start time.Time, err error) {
	if opts.Observer != nil {
		opts.Observer(provider, op, time.Since(start), err)
	}
}

// --- LLM wrapper -------------------------------------------------------------

// LLM wraps a providers.LLM with retries and a circuit breaker.
type LLM struct {
	inner   providers.LLM
	opts    Options
	breaker *breaker
}

// NewLLM wraps inner. A single breaker is scoped to the wrapped provider.
func NewLLM(inner providers.LLM, opts Options) *LLM {
	opts.defaults()
	return &LLM{inner: inner, opts: opts, breaker: newBreaker(inner.Name(), opts)}
}

func (l *LLM) Name() string  { return l.inner.Name() }
func (l *LLM) Model() string { return l.inner.Model() }

// Complete runs a non-streaming completion with retries.
func (l *LLM) Complete(ctx context.Context, req providers.ChatRequest) (*providers.ChatResult, error) {
	start := l.opts.Now()
	if err := l.breaker.allow(); err != nil {
		observe(l.opts, l.inner.Name(), "complete", start, err)
		return nil, err
	}
	var lastErr error
	for attempt := 0; attempt <= l.opts.MaxRetries; attempt++ {
		res, err := l.inner.Complete(ctx, req)
		if err == nil {
			l.breaker.success()
			observe(l.opts, l.inner.Name(), "complete", start, nil)
			return res, nil
		}
		lastErr = err
		if attempt == l.opts.MaxRetries || !isRetryable(err) || ctx.Err() != nil {
			break
		}
		delay := retryAfterOf(err)
		if delay == 0 {
			delay = backoff(attempt, l.opts)
		}
		if serr := l.opts.Sleep(ctx, delay); serr != nil {
			lastErr = serr
			break
		}
	}
	if shouldTrip(lastErr) {
		l.breaker.failure()
	}
	observe(l.opts, l.inner.Name(), "complete", start, lastErr)
	return nil, lastErr
}

// Stream runs a streaming completion. Retries happen only while no delta has
// been emitted; once the caller has received a delta the error is final.
func (l *LLM) Stream(ctx context.Context, req providers.ChatRequest, onDelta providers.StreamHandler) (*providers.ChatResult, error) {
	start := l.opts.Now()
	if err := l.breaker.allow(); err != nil {
		observe(l.opts, l.inner.Name(), "stream", start, err)
		return nil, err
	}
	var (
		lastErr error
		emitted bool
	)
	for attempt := 0; attempt <= l.opts.MaxRetries; attempt++ {
		res, err := l.inner.Stream(ctx, req, func(delta string) error {
			// Any delivered delta (even if the handler errors) means the client
			// has partial output: never retry after this point.
			emitted = true
			if onDelta != nil {
				return onDelta(delta)
			}
			return nil
		})
		if err == nil {
			l.breaker.success()
			observe(l.opts, l.inner.Name(), "stream", start, nil)
			return res, nil
		}
		lastErr = err
		if emitted || attempt == l.opts.MaxRetries || ctx.Err() != nil || !isRetryable(err) {
			break
		}
		delay := retryAfterOf(err)
		if delay == 0 {
			delay = backoff(attempt, l.opts)
		}
		if serr := l.opts.Sleep(ctx, delay); serr != nil {
			lastErr = serr
			break
		}
	}
	if shouldTrip(lastErr) {
		l.breaker.failure()
	}
	observe(l.opts, l.inner.Name(), "stream", start, lastErr)
	return nil, lastErr
}

// --- Embedder wrapper --------------------------------------------------------

// Embedder wraps a providers.Embedder with retries and a circuit breaker.
type Embedder struct {
	inner   providers.Embedder
	opts    Options
	breaker *breaker
}

// NewEmbedder wraps inner. A single breaker is scoped to the wrapped provider.
func NewEmbedder(inner providers.Embedder, opts Options) *Embedder {
	opts.defaults()
	return &Embedder{inner: inner, opts: opts, breaker: newBreaker(inner.Name(), opts)}
}

func (e *Embedder) Name() string    { return e.inner.Name() }
func (e *Embedder) Model() string   { return e.inner.Model() }
func (e *Embedder) Dimensions() int { return e.inner.Dimensions() }

// Embed runs an embedding call with retries. The whole batch is retried on
// retryable errors; embeddings are deterministic/idempotent so this is safe.
func (e *Embedder) Embed(ctx context.Context, texts []string) (*providers.EmbedResult, error) {
	start := e.opts.Now()
	if err := e.breaker.allow(); err != nil {
		observe(e.opts, e.inner.Name(), "embed", start, err)
		return nil, err
	}
	var lastErr error
	for attempt := 0; attempt <= e.opts.MaxRetries; attempt++ {
		res, err := e.inner.Embed(ctx, texts)
		if err == nil {
			e.breaker.success()
			observe(e.opts, e.inner.Name(), "embed", start, nil)
			return res, nil
		}
		lastErr = err
		if attempt == e.opts.MaxRetries || !isRetryable(err) || ctx.Err() != nil {
			break
		}
		delay := retryAfterOf(err)
		if delay == 0 {
			delay = backoff(attempt, e.opts)
		}
		if serr := e.opts.Sleep(ctx, delay); serr != nil {
			lastErr = serr
			break
		}
	}
	if shouldTrip(lastErr) {
		e.breaker.failure()
	}
	observe(e.opts, e.inner.Name(), "embed", start, lastErr)
	return nil, lastErr
}

var (
	_ providers.LLM      = (*LLM)(nil)
	_ providers.Embedder = (*Embedder)(nil)
)
