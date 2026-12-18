package search

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"deepwrite/api/internal/providers"
)

// Mock is the deterministic demo search provider. Results are clearly
// labelled "演示" and point at example.com; no network is used for Search.
// Fetch still goes through the real SSRF-safe fetcher because it handles
// user-supplied URLs.
type Mock struct {
	fetcher *Fetcher
}

// NewMock builds the demo search adapter.
func NewMock(fetcher *Fetcher) *Mock {
	if fetcher == nil {
		fetcher = NewFetcher(FetcherOptions{})
	}
	return &Mock{fetcher: fetcher}
}

func (m *Mock) Name() string { return "mock" }

// Search returns deterministic, clearly-labelled demo results.
func (m *Mock) Search(ctx context.Context, query string, limit int) ([]providers.SearchResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	q := strings.Join(strings.Fields(query), " ")
	if limit <= 0 {
		limit = 5
	}
	if limit > 10 {
		limit = 10
	}
	topics := []string{
		"核心概念与研究现状",
		"主要争论与代表性观点",
		"方法路径与证据来源",
		"典型案例与适用范围",
		"进一步研究的方向",
	}
	out := make([]providers.SearchResult, 0, limit)
	for i := 0; i < limit; i++ {
		topic := topics[i%len(topics)]
		title := fmt.Sprintf("演示结果 %d：关于「%s」的%s", i+1, truncate(q, 24), topic)
		snippet := fmt.Sprintf("（演示资料 %d，非真实网页）本条目围绕「%s」梳理%s，用于展示检索与引用流程。接入 SearxNG 或 Serper 后，这里会显示真实检索结果。", i+1, truncate(q, 40), topic)
		out = append(out, providers.SearchResult{
			Title:   title,
			URL:     "https://example.com/deepwrite-demo/search?q=" + url.QueryEscape(q) + "&n=" + fmt.Sprintf("%d", i+1),
			Snippet: snippet,
			Source:  "deepwrite-demo",
		})
	}
	return out, nil
}

// Fetch uses the shared SSRF-safe fetcher.
func (m *Mock) Fetch(ctx context.Context, rawURL string) (*providers.FetchedPage, error) {
	page, err := m.fetcher.Fetch(ctx, rawURL)
	if err != nil {
		return nil, WrapFetchError(m.Name(), err)
	}
	return page, nil
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

var _ providers.Search = (*Mock)(nil)
