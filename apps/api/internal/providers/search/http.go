package search

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"deepwrite/api/internal/providers"
)

// searchHTTPOptions configure the HTTP search API adapters.
type searchHTTPOptions struct {
	baseURL string
	apiKey  string
	timeout time.Duration
	client  *http.Client // optional, tests
}

// doJSON performs a bounded JSON request and returns the raw body. Upstream
// errors are normalized to providers.Error with retryable 429/5xx/network.
func doJSON(ctx context.Context, client *http.Client, method, endpoint string, headers map[string]string, body io.Reader, timeout time.Duration, provider string) ([]byte, error) {
	if timeout <= 0 {
		timeout = DefaultFetchTimeout
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, &providers.Error{Provider: provider, Message: "cannot build request", Err: err}
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, networkErr(provider, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := ""
		if b, rerr := io.ReadAll(io.LimitReader(resp.Body, 32<<10)); rerr == nil {
			snippet = strings.Join(strings.Fields(string(b)), " ")
			if len(snippet) > 200 {
				snippet = snippet[:200] + "…"
			}
		}
		retryable := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode >= 500
		e := &providers.Error{
			Provider:   provider,
			StatusCode: resp.StatusCode,
			Retryable:  retryable,
			Message:    fmt.Sprintf("upstream returned HTTP %d", resp.StatusCode),
		}
		if retryable {
			e.Err = providers.ErrUnavailable
		}
		if snippet != "" {
			e.Message = fmt.Sprintf("upstream returned HTTP %d: %s", resp.StatusCode, snippet)
		}
		if raw := strings.TrimSpace(resp.Header.Get("Retry-After")); raw != "" {
			if secs, serr := strconv.Atoi(raw); serr == nil && secs >= 0 {
				e.RetryAfter = time.Duration(secs) * time.Second
			}
		}
		return nil, e
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, networkErr(provider, err)
	}
	return data, nil
}

func networkErr(provider string, err error) error {
	if err == nil {
		return nil
	}
	if isContextErr(err) {
		return &providers.Error{Provider: provider, Message: err.Error(), Err: err}
	}
	return &providers.Error{Provider: provider, Message: "upstream request failed", Retryable: true, Err: fmt.Errorf("%w: %v", providers.ErrUnavailable, unwrapURLError(err))}
}

func isContextErr(err error) bool {
	type contextErr interface{ Timeout() bool }
	if ce, ok := err.(contextErr); ok && ce.Timeout() {
		return true
	}
	return strings.Contains(err.Error(), "context canceled") || strings.Contains(err.Error(), "context deadline exceeded")
}
