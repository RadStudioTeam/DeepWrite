package search

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"deepwrite/api/internal/providers"
)

// Searxng queries a self-hosted SearxNG instance's JSON API.
type Searxng struct {
	baseURL string
	fetcher *Fetcher
	client  *http.Client
	timeout time.Duration
}

// SearxngOptions configures the SearxNG adapter.
type SearxngOptions struct {
	BaseURL string
	Timeout time.Duration
	Fetcher *Fetcher
	Client  *http.Client // optional, tests
}

// NewSearxng builds the SearxNG adapter.
func NewSearxng(opts SearxngOptions) *Searxng {
	fetcher := opts.Fetcher
	if fetcher == nil {
		fetcher = NewFetcher(FetcherOptions{})
	}
	client := opts.Client
	if client == nil {
		client = &http.Client{}
	}
	return &Searxng{
		baseURL: strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/"),
		fetcher: fetcher,
		client:  client,
		timeout: opts.Timeout,
	}
}

func (s *Searxng) Name() string { return "searxng" }

type searxngResponse struct {
	Results []struct {
		Title         string `json:"title"`
		URL           string `json:"url"`
		Content       string `json:"content"`
		Snippet       string `json:"snippet"`
		Engine        string `json:"engine"`
		PublishedDate string `json:"publishedDate"`
		PubDate       string `json:"pubdate"`
	} `json:"results"`
}

// Search calls GET {url}/search?q=...&format=json and maps the result list.
func (s *Searxng) Search(ctx context.Context, query string, limit int) ([]providers.SearchResult, error) {
	if strings.TrimSpace(query) == "" {
		return nil, &providers.Error{Provider: s.Name(), Message: "empty query"}
	}
	if s.baseURL == "" {
		return nil, &providers.Error{Provider: s.Name(), Message: "searxng url is not configured"}
	}
	if limit <= 0 {
		limit = 5
	}
	if limit > 10 {
		limit = 10
	}
	params := url.Values{}
	params.Set("q", query)
	params.Set("format", "json")
	params.Set("language", "zh-CN")
	params.Set("safesearch", "1")
	endpoint := s.baseURL + "/search?" + params.Encode()
	data, err := doJSON(ctx, s.client, http.MethodGet, endpoint, map[string]string{
		"Accept":     "application/json",
		"User-Agent": "DeepWrite/0.1 (+https://deepwrite.local)",
	}, nil, s.timeout, s.Name())
	if err != nil {
		return nil, err
	}
	var decoded searxngResponse
	if err := json.Unmarshal(data, &decoded); err != nil {
		return nil, &providers.Error{Provider: s.Name(), Message: "invalid JSON from searxng", Err: err}
	}
	out := make([]providers.SearchResult, 0, limit)
	for _, r := range decoded.Results {
		if len(out) >= limit {
			break
		}
		u := strings.TrimSpace(r.URL)
		if u == "" || !(strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://")) {
			continue
		}
		snippet := strings.TrimSpace(r.Content)
		if snippet == "" {
			snippet = strings.TrimSpace(r.Snippet)
		}
		published := strings.TrimSpace(r.PublishedDate)
		if published == "" {
			published = strings.TrimSpace(r.PubDate)
		}
		out = append(out, providers.SearchResult{
			Title:       strings.TrimSpace(r.Title),
			URL:         u,
			Snippet:     snippet,
			Source:      "searxng",
			PublishedAt: published,
		})
	}
	return out, nil
}

// Fetch uses the shared SSRF-safe fetcher.
func (s *Searxng) Fetch(ctx context.Context, rawURL string) (*providers.FetchedPage, error) {
	page, err := s.fetcher.Fetch(ctx, rawURL)
	if err != nil {
		return nil, WrapFetchError(s.Name(), err)
	}
	return page, nil
}

var _ providers.Search = (*Searxng)(nil)
