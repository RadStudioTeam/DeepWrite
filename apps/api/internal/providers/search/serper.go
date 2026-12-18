package search

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"deepwrite/api/internal/providers"
)

// DefaultSerperEndpoint is the Serper Google search API endpoint.
const DefaultSerperEndpoint = "https://google.serper.dev/search"

// Serper queries the Serper (google.serper.dev) search API.
type Serper struct {
	apiKey   string
	endpoint string
	fetcher  *Fetcher
	client   *http.Client
	timeout  time.Duration
}

// SerperOptions configures the Serper adapter.
type SerperOptions struct {
	APIKey   string
	Endpoint string // defaults to DefaultSerperEndpoint
	Timeout  time.Duration
	Fetcher  *Fetcher
	Client   *http.Client // optional, tests
}

// NewSerper builds the Serper adapter.
func NewSerper(opts SerperOptions) *Serper {
	fetcher := opts.Fetcher
	if fetcher == nil {
		fetcher = NewFetcher(FetcherOptions{})
	}
	client := opts.Client
	if client == nil {
		client = &http.Client{}
	}
	endpoint := strings.TrimSpace(opts.Endpoint)
	if endpoint == "" {
		endpoint = DefaultSerperEndpoint
	}
	return &Serper{apiKey: opts.APIKey, endpoint: endpoint, fetcher: fetcher, client: client, timeout: opts.Timeout}
}

func (s *Serper) Name() string { return "serper" }

type serperResponse struct {
	Organic []struct {
		Title   string `json:"title"`
		Link    string `json:"link"`
		Snippet string `json:"snippet"`
		Date    string `json:"date"`
	} `json:"organic"`
}

// Search calls POST google.serper.dev/search and maps the organic results.
func (s *Serper) Search(ctx context.Context, query string, limit int) ([]providers.SearchResult, error) {
	if strings.TrimSpace(query) == "" {
		return nil, &providers.Error{Provider: s.Name(), Message: "empty query"}
	}
	if s.apiKey == "" {
		return nil, &providers.Error{Provider: s.Name(), Message: "serper api key is not configured"}
	}
	if limit <= 0 {
		limit = 5
	}
	if limit > 10 {
		limit = 10
	}
	payload, err := json.Marshal(map[string]any{
		"q":   query,
		"num": limit,
		"hl":  "zh-cn",
	})
	if err != nil {
		return nil, &providers.Error{Provider: s.Name(), Message: "cannot encode request", Err: err}
	}
	data, err := doJSON(ctx, s.client, http.MethodPost, s.endpoint, map[string]string{
		"Content-Type": "application/json",
		"Accept":       "application/json",
		"X-API-KEY":    s.apiKey,
	}, bytes.NewReader(payload), s.timeout, s.Name())
	if err != nil {
		return nil, err
	}
	var decoded serperResponse
	if err := json.Unmarshal(data, &decoded); err != nil {
		return nil, &providers.Error{Provider: s.Name(), Message: "invalid JSON from serper", Err: err}
	}
	out := make([]providers.SearchResult, 0, limit)
	for _, r := range decoded.Organic {
		if len(out) >= limit {
			break
		}
		u := strings.TrimSpace(r.Link)
		if u == "" || !(strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://")) {
			continue
		}
		out = append(out, providers.SearchResult{
			Title:       strings.TrimSpace(r.Title),
			URL:         u,
			Snippet:     strings.TrimSpace(r.Snippet),
			Source:      "serper",
			PublishedAt: strings.TrimSpace(r.Date),
		})
	}
	return out, nil
}

// Fetch uses the shared SSRF-safe fetcher.
func (s *Serper) Fetch(ctx context.Context, rawURL string) (*providers.FetchedPage, error) {
	page, err := s.fetcher.Fetch(ctx, rawURL)
	if err != nil {
		return nil, WrapFetchError(s.Name(), err)
	}
	return page, nil
}

var _ providers.Search = (*Serper)(nil)
