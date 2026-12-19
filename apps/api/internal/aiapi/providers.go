package aiapi

import (
	"fmt"
	"log/slog"
	"time"

	"deepwrite/api/internal/config"
	"deepwrite/api/internal/providers"
	"deepwrite/api/internal/providers/embed"
	"deepwrite/api/internal/providers/literature"
	"deepwrite/api/internal/providers/llm"
	"deepwrite/api/internal/providers/resilience"
	"deepwrite/api/internal/providers/search"
)

// providerSet bundles the capability adapters selected by configuration.
type providerSet struct {
	llm        providers.LLM
	embed      providers.Embedder
	search     providers.Search
	literature providers.Literature
	// demoMode is true when the active LLM is the built-in deterministic mock.
	demoMode bool
}

// buildProviders constructs the configured providers. Factories live in aiapi
// so the child provider packages never import each other (no cycles).
func buildProviders(cfg *config.Config, logger *slog.Logger, observer func(provider, operation string, duration time.Duration, err error)) (providerSet, error) {
	if cfg == nil {
		return providerSet{}, fmt.Errorf("aiapi: config is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	resOpts := resilience.Options{
		MaxRetries:       cfg.LLM.MaxRetries,
		BreakerThreshold: 5,
		BreakerOpenFor:   30 * time.Second,
		Observer:         observer,
	}

	// --- LLM ---
	var rawLLM providers.LLM
	switch cfg.LLM.Provider {
	case "mock":
		rawLLM = llm.NewMock(cfg.LLM.Model)
	case "openai":
		rawLLM = llm.NewOpenAI(llm.OpenAIOptions{
			BaseURL: cfg.LLM.BaseURL,
			APIKey:  cfg.LLM.APIKey,
			Model:   cfg.LLM.Model,
			Timeout: cfg.LLM.Timeout,
		})
	case "anthropic":
		rawLLM = llm.NewAnthropic(llm.AnthropicOptions{
			BaseURL: cfg.LLM.BaseURL,
			APIKey:  cfg.LLM.APIKey,
			Model:   cfg.LLM.Model,
			Timeout: cfg.LLM.Timeout,
		})
	default:
		return providerSet{}, fmt.Errorf("aiapi: unsupported LLM provider %q", cfg.LLM.Provider)
	}
	llmProv := resilience.NewLLM(rawLLM, resOpts)

	// --- Embeddings ---
	var rawEmbed providers.Embedder
	switch cfg.Embed.Provider {
	case "hash":
		rawEmbed = embed.NewHash(cfg.Embed.Model, cfg.Embed.Dimensions)
	case "openai":
		rawEmbed = embed.NewOpenAI(embed.OpenAIOptions{
			BaseURL:    cfg.Embed.BaseURL,
			APIKey:     cfg.Embed.APIKey,
			Model:      cfg.Embed.Model,
			Dimensions: cfg.Embed.Dimensions,
			Timeout:    cfg.Embed.Timeout,
		})
	default:
		return providerSet{}, fmt.Errorf("aiapi: unsupported embedding provider %q", cfg.Embed.Provider)
	}
	embedProv := resilience.NewEmbedder(rawEmbed, resOpts)

	// --- Search (+ shared SSRF-safe fetcher) ---
	fetcher := search.NewFetcher(search.FetcherOptions{
		Timeout:      cfg.Search.Timeout,
		MaxRedirects: search.DefaultMaxRedirects,
		MaxBytes:     search.DefaultMaxFetchBytes,
	})
	var searchProv providers.Search
	switch cfg.Search.Provider {
	case "mock":
		searchProv = search.NewMock(fetcher)
	case "searxng":
		searchProv = search.NewSearxng(search.SearxngOptions{BaseURL: cfg.Search.SearxngURL, Timeout: cfg.Search.Timeout, Fetcher: fetcher})
	case "serper":
		searchProv = search.NewSerper(search.SerperOptions{APIKey: cfg.Search.SerperAPIKey, Timeout: cfg.Search.Timeout, Fetcher: fetcher})
	default:
		return providerSet{}, fmt.Errorf("aiapi: unsupported search provider %q", cfg.Search.Provider)
	}

	// --- Literature metadata (Crossref + Semantic Scholar) ---
	literatureProv := literature.New(literature.Options{
		Timeout:               cfg.Literature.Timeout,
		Mailto:                cfg.Literature.Mailto,
		SemanticScholarAPIKey: cfg.Literature.SemanticScholarAPIKey,
	})

	return providerSet{
		llm:        llmProv,
		embed:      embedProv,
		search:     searchProv,
		literature: literatureProv,
		demoMode:   cfg.LLM.Provider == "mock",
	}, nil
}
