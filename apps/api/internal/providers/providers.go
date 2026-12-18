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
