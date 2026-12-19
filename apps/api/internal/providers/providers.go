// Package providers defines the pluggable capability ports. Upstream vendors
// implement these interfaces and are selected by configuration at startup.
package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// ChatMessage is one turn sent to an LLM provider.
type ChatMessage struct {
	Role    string `json:"role"` // system | user | assistant
	Content string `json:"content"`
}

// Tool and JSONSchema are reserved for Phase 2 agents. Providers accept them
// in the request shape; MVP callers leave them nil.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

type ChatRequest struct {
	Messages     []ChatMessage
	MaxTokens    int
	Temperature  float64
	Tools        []Tool
	ResponseJSON json.RawMessage // optional JSON schema for structured output
}

type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type ChatResult struct {
	Text         string
	Usage        Usage
	FinishReason string
	Provider     string
	Model        string
}

// StreamHandler receives text deltas. Returning an error aborts the stream
// (for example when the client disconnects).
type StreamHandler func(delta string) error

// LLM is a direct upstream chat model adapter. Stream must be safe to cancel
// via ctx; onDelta may be called zero or more times before the final result is
// returned. Complete is the non-streaming equivalent.
type LLM interface {
	Name() string
	Model() string
	Stream(ctx context.Context, req ChatRequest, onDelta StreamHandler) (*ChatResult, error)
	Complete(ctx context.Context, req ChatRequest) (*ChatResult, error)
}

type EmbedResult struct {
	Vectors  [][]float32
	Usage    Usage // PromptTokens carries embedding input tokens
	Provider string
	Model    string
}

// Embedder is deliberately separate from LLM: many deployments use a
// different vendor, key or model for embeddings.
type Embedder interface {
	Name() string
	Model() string
	Dimensions() int
	Embed(ctx context.Context, texts []string) (*EmbedResult, error)
}

type SearchResult struct {
	Title       string `json:"title"`
	URL         string `json:"url"`
	Snippet     string `json:"snippet"`
	Source      string `json:"source,omitempty"`
	PublishedAt string `json:"published_at,omitempty"`
}

type FetchedPage struct {
	URL         string            `json:"url"`
	Title       string            `json:"title"`
	Text        string            `json:"text"`
	ContentType string            `json:"content_type,omitempty"`
	Metadata    map[string]string `json:"metadata,omitempty"`
}

// Search combines a search API with a safe URL fetcher. Fetch is used for
// user-supplied URLs (knowledge sources), not for crawling the open web.
type Search interface {
	Name() string
	Search(ctx context.Context, query string, limit int) ([]SearchResult, error)
	Fetch(ctx context.Context, url string) (*FetchedPage, error)
}

// LiteratureAuthor is a bibliographic name returned by scholarly metadata
// services. The JSON shape matches domain.ReferenceAuthor.
type LiteratureAuthor struct {
	Family  string `json:"family"`
	Given   string `json:"given,omitempty"`
	Literal string `json:"literal,omitempty"`
}

// LiteraturePaper is normalized bibliographic metadata returned by a scholarly
// metadata provider (Crossref, Semantic Scholar). Field names match the
// reference API so search results can be posted back for import.
type LiteraturePaper struct {
	Key            string             `json:"key"`
	Type           string             `json:"type"`
	Title          string             `json:"title"`
	Authors        []LiteratureAuthor `json:"authors"`
	Editors        []LiteratureAuthor `json:"editors"`
	Year           string             `json:"year"`
	ContainerTitle string             `json:"container_title"`
	Publisher      string             `json:"publisher"`
	PublisherPlace string             `json:"publisher_place"`
	Institution    string             `json:"institution"`
	Volume         string             `json:"volume"`
	Issue          string             `json:"issue"`
	Pages          string             `json:"pages"`
	Edition        string             `json:"edition"`
	DOI            string             `json:"doi"`
	URL            string             `json:"url"`
	ISBN           string             `json:"isbn"`
	Note           string             `json:"note"`
	Abstract       string             `json:"abstract,omitempty"`
	Source         string             `json:"source"`
	ExternalID     string             `json:"external_id,omitempty"`
	InLibrary      bool               `json:"in_library,omitempty"`
}

// LiteratureSearchResult is the normalized outcome of an external literature
// search (possibly aggregated from several providers).
type LiteratureSearchResult struct {
	Items    []LiteraturePaper `json:"items"`
	Total    int               `json:"total"`
	Provider string            `json:"provider"`
	Warnings []string          `json:"warnings,omitempty"`
}

// Literature is the scholarly metadata port used by the reference library's
// online fetch/search features. Implementations fetch from fixed vendor hosts
// (never user-supplied URLs) and honor ctx cancellation.
type Literature interface {
	// Search queries external scholarly metadata. provider is one of "all",
	// "crossref" or "semanticscholar".
	Search(ctx context.Context, query, provider string, limit, offset int) (*LiteratureSearchResult, error)
	// LookupDOI resolves a normalized DOI; providers.ErrNotFound is returned
	// when no metadata exists.
	LookupDOI(ctx context.Context, doi string) (*LiteraturePaper, error)
}

// Error is a normalized upstream failure. ErrUnavailable is the sentinel for
// wrapping and errors.Is checks.
type Error struct {
	Provider   string
	StatusCode int
	Message    string
	RetryAfter time.Duration
	Retryable  bool
	Err        error
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	msg := e.Message
	if msg == "" && e.Err != nil {
		msg = e.Err.Error()
	}
	if e.Provider != "" {
		return fmt.Sprintf("%s provider: %s", e.Provider, msg)
	}
	return msg
}

func (e *Error) Unwrap() error { return e.Err }

// ErrUnavailable marks errors a caller can surface as a temporary upstream
// problem. Use errors.Is(err, providers.ErrUnavailable).
var ErrUnavailable = errors.New("provider unavailable")

// ErrNotFound marks an upstream lookup that found no record (for example an
// unknown DOI). Use errors.Is(err, providers.ErrNotFound).
var ErrNotFound = errors.New("provider: not found")
