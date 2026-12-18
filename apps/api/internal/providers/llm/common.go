package llm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"deepwrite/api/internal/providers"
)

const (
	maxErrorBodyBytes = 64 << 10
	maxErrorSnippet   = 240
)

// withDefaultTimeout applies a per-call timeout when the caller's context has
// no deadline. The handler may set a longer deadline (chat uses 90s); if it
// does, that deadline wins.
func withDefaultTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if d <= 0 {
		return ctx, func() {}
	}
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, d)
}

// readErrorBody reads a bounded upstream error body and returns a short
// one-line snippet safe for logs/diagnostics (never sent verbatim to clients).
func readErrorBody(r io.Reader) string {
	b, _ := io.ReadAll(io.LimitReader(r, maxErrorBodyBytes))
	s := strings.Join(strings.Fields(string(b)), " ")
	if len(s) > maxErrorSnippet {
		s = s[:maxErrorSnippet] + "…"
	}
	return s
}

// parseRetryAfter parses a Retry-After header (seconds or HTTP date).
func parseRetryAfter(h http.Header) time.Duration {
	raw := strings.TrimSpace(h.Get("Retry-After"))
	if raw == "" {
		return 0
	}
	if secs, err := strconv.Atoi(raw); err == nil {
		if secs < 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(raw); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

// upstreamError normalizes a non-2xx upstream response into providers.Error.
// 429, 408 and 5xx are retryable; other 4xx are permanent.
func upstreamError(provider string, resp *http.Response) *providers.Error {
	snippet := readErrorBody(resp.Body)
	status := resp.StatusCode
	retryable := status == http.StatusTooManyRequests || status == http.StatusRequestTimeout || status >= 500
	e := &providers.Error{
		Provider:   provider,
		StatusCode: status,
		RetryAfter: parseRetryAfter(resp.Header),
		Retryable:  retryable,
		Message:    fmt.Sprintf("upstream returned HTTP %d", status),
	}
	if retryable {
		e.Err = providers.ErrUnavailable
	}
	if snippet != "" {
		// Diagnostic detail, never shown to end users.
		e.Message = fmt.Sprintf("upstream returned HTTP %d: %s", status, snippet)
	}
	return e
}

// networkError wraps a transport failure as a retryable provider error.
func networkError(provider string, err error) *providers.Error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &providers.Error{Provider: provider, Message: err.Error(), Err: err}
	}
	return &providers.Error{
		Provider:  provider,
		Message:   "upstream request failed",
		Retryable: true,
		Err:       fmt.Errorf("%w: %v", providers.ErrUnavailable, err),
	}
}

// estimateTokens is the documented fallback: CJK ≈ 1 token/char, other
// non-space characters ≈ 4 chars/token.
func estimateTokens(s string) int {
	cjk := 0
	other := 0
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Han, r), unicode.Is(unicode.Hiragana, r), unicode.Is(unicode.Katakana, r), unicode.Is(unicode.Hangul, r):
			cjk++
		case unicode.IsSpace(r):
		default:
			other++
		}
	}
	tokens := cjk + (other+3)/4
	if tokens == 0 && strings.TrimSpace(s) != "" {
		tokens = 1
	}
	return tokens
}

// estimateRequestTokens estimates the prompt size of a chat request.
func estimateRequestTokens(messages []providers.ChatMessage) int {
	total := 0
	for _, m := range messages {
		total += estimateTokens(m.Content) + 4
	}
	return total
}

// normalizeUsage fills in estimated prompt/completion tokens when the upstream
// did not report usage, and guarantees total = prompt + completion.
func normalizeUsage(u providers.Usage, promptText string, completionText string) providers.Usage {
	if u.PromptTokens <= 0 {
		u.PromptTokens = estimateTokens(promptText)
	}
	if u.CompletionTokens <= 0 {
		u.CompletionTokens = estimateTokens(completionText)
	}
	u.TotalTokens = u.PromptTokens + u.CompletionTokens
	return u
}

// endpoint joins a base URL and path without duplicating slashes.
func endpoint(base, path string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if path != "" && !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return base + path
}

func promptTextOf(messages []providers.ChatMessage) string {
	var b strings.Builder
	for _, m := range messages {
		b.WriteString(m.Content)
		b.WriteByte('\n')
	}
	return b.String()
}
