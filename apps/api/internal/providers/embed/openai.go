package embed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"deepwrite/api/internal/providers"
)

const (
	openAIBatchSize       = 64
	openAIMaxErrorBody    = 64 << 10
	openAIMaxErrorSnippet = 240
	defaultOpenAIDims     = 1536
)

// OpenAI implements the OpenAI-compatible /embeddings endpoint in batches.
type OpenAI struct {
	baseURL string
	apiKey  string
	model   string
	timeout time.Duration
	client  *http.Client
	dims    int // configured dimensions; 0 = model default
	actual  atomic.Int64
}

// OpenAIOptions configures the embeddings adapter.
type OpenAIOptions struct {
	BaseURL    string
	APIKey     string
	Model      string
	Dimensions int
	Timeout    time.Duration
	Client     *http.Client
}

// NewOpenAI builds the adapter. BaseURL should include the API version prefix
// (e.g. https://api.openai.com/v1).
func NewOpenAI(opts OpenAIOptions) *OpenAI {
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	model := opts.Model
	if model == "" {
		model = "text-embedding-3-small"
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	client := opts.Client
	if client == nil {
		client = &http.Client{}
	}
	o := &OpenAI{baseURL: base, apiKey: opts.APIKey, model: model, timeout: timeout, client: client, dims: opts.Dimensions}
	if opts.Dimensions > 0 {
		o.actual.Store(int64(opts.Dimensions))
	}
	return o
}

func (o *OpenAI) Name() string  { return "openai" }
func (o *OpenAI) Model() string { return o.model }

// Dimensions returns the configured size, else the last observed size, else
// 1536 (the OpenAI default). It is safe for concurrent use.
func (o *OpenAI) Dimensions() int {
	if o.dims > 0 {
		return o.dims
	}
	if v := o.actual.Load(); v > 0 {
		return int(v)
	}
	return defaultOpenAIDims
}

func (o *OpenAI) embeddingsURL() string {
	if strings.HasSuffix(o.baseURL, "/embeddings") {
		return o.baseURL
	}
	return strings.TrimRight(o.baseURL, "/") + "/embeddings"
}

type openAIEmbeddingResponse struct {
	Data []struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
	Usage *struct {
		PromptTokens int `json:"prompt_tokens"`
		TotalTokens  int `json:"total_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

// Embed embeds texts in batches of up to 64. Empty inputs get zero vectors and
// are not sent upstream. Usage is summed across batches and estimated when the
// upstream omits it.
func (o *OpenAI) Embed(ctx context.Context, texts []string) (*providers.EmbedResult, error) {
	out := make([][]float32, len(texts))
	type batch struct {
		positions []int
		inputs    []string
	}
	var batches []batch
	for start := 0; start < len(texts); start += openAIBatchSize {
		end := start + openAIBatchSize
		if end > len(texts) {
			end = len(texts)
		}
		var b batch
		for i := start; i < end; i++ {
			if strings.TrimSpace(texts[i]) == "" {
				continue
			}
			b.positions = append(b.positions, i)
			b.inputs = append(b.inputs, texts[i])
		}
		if len(b.inputs) > 0 {
			batches = append(batches, b)
		}
	}
	if len(batches) == 0 {
		for i := range out {
			out[i] = make([]float32, o.Dimensions())
		}
		return &providers.EmbedResult{Vectors: out, Usage: providers.Usage{}, Provider: o.Name(), Model: o.model}, nil
	}

	usage := providers.Usage{}
	estimated := 0
	for _, b := range batches {
		resp, err := o.embedBatch(ctx, b.inputs)
		if err != nil {
			return nil, err
		}
		if len(resp.Data) != len(b.inputs) {
			return nil, &providers.Error{Provider: "openai", Message: fmt.Sprintf("embeddings count mismatch: got %d, want %d", len(resp.Data), len(b.inputs))}
		}
		dim := o.Dimensions()
		for _, d := range resp.Data {
			if d.Index < 0 || d.Index >= len(b.inputs) {
				return nil, &providers.Error{Provider: "openai", Message: "invalid embedding index from upstream"}
			}
			if len(d.Embedding) == 0 {
				return nil, &providers.Error{Provider: "openai", Message: "empty embedding from upstream"}
			}
			if len(d.Embedding) != dim {
				// The provider may return a different dimension than configured;
				// keep vectors consistent with what upstream actually sent.
				if o.dims == 0 {
					dim = len(d.Embedding)
					o.actual.Store(int64(dim))
				} else {
					return nil, &providers.Error{Provider: "openai", Message: fmt.Sprintf("embedding dimension mismatch: got %d, want %d", len(d.Embedding), dim)}
				}
			}
			pos := b.positions[d.Index]
			if out[pos] != nil {
				return nil, &providers.Error{Provider: "openai", Message: "duplicate embedding index from upstream"}
			}
			out[pos] = d.Embedding
		}
		if resp.Usage != nil && resp.Usage.PromptTokens > 0 {
			usage.PromptTokens += resp.Usage.PromptTokens
		} else {
			for _, in := range b.inputs {
				estimated += estimateTokens(in)
			}
		}
	}
	// Empty inputs still need a vector of the right dimension.
	dim := o.Dimensions()
	for i := range out {
		if out[i] == nil {
			out[i] = make([]float32, dim)
		}
	}
	if usage.PromptTokens == 0 {
		usage.PromptTokens = estimated
	}
	usage.TotalTokens = usage.PromptTokens
	usage.CompletionTokens = 0
	return &providers.EmbedResult{Vectors: out, Usage: usage, Provider: o.Name(), Model: o.model}, nil
}

func (o *OpenAI) embedBatch(ctx context.Context, inputs []string) (*openAIEmbeddingResponse, error) {
	ctx, cancel := withDefaultTimeout(ctx, o.timeout)
	defer cancel()
	body := map[string]any{
		"model": o.model,
		"input": inputs,
	}
	if o.dims > 0 {
		body["dimensions"] = o.dims
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, &providers.Error{Provider: "openai", Message: "cannot encode request", Err: err}
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, o.embeddingsURL(), bytes.NewReader(raw))
	if err != nil {
		return nil, &providers.Error{Provider: "openai", Message: "cannot build request", Err: err}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if o.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+o.apiKey)
	}
	resp, err := o.client.Do(httpReq)
	if err != nil {
		return nil, networkError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, upstreamError(resp)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, networkError(err)
	}
	var decoded openAIEmbeddingResponse
	if err := json.Unmarshal(data, &decoded); err != nil {
		return nil, &providers.Error{Provider: "openai", Message: "invalid JSON from upstream", Err: err}
	}
	if decoded.Error != nil {
		return nil, &providers.Error{Provider: "openai", Message: "upstream error: " + decoded.Error.Message}
	}
	return &decoded, nil
}

func withDefaultTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if d <= 0 {
		return ctx, func() {}
	}
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, d)
}

func networkError(err error) *providers.Error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &providers.Error{Provider: "openai", Message: err.Error(), Err: err}
	}
	return &providers.Error{Provider: "openai", Message: "upstream request failed", Retryable: true, Err: fmt.Errorf("%w: %v", providers.ErrUnavailable, err)}
}

func upstreamError(resp *http.Response) *providers.Error {
	snippet := ""
	if b, err := io.ReadAll(io.LimitReader(resp.Body, openAIMaxErrorBody)); err == nil {
		snippet = strings.Join(strings.Fields(string(b)), " ")
		if len(snippet) > openAIMaxErrorSnippet {
			snippet = snippet[:openAIMaxErrorSnippet] + "…"
		}
	}
	status := resp.StatusCode
	retryable := status == http.StatusTooManyRequests || status == http.StatusRequestTimeout || status >= 500
	e := &providers.Error{Provider: "openai", StatusCode: status, Retryable: retryable, Message: fmt.Sprintf("upstream returned HTTP %d", status)}
	if retryable {
		e.Err = providers.ErrUnavailable
	}
	if snippet != "" {
		e.Message = fmt.Sprintf("upstream returned HTTP %d: %s", status, snippet)
	}
	if raw := strings.TrimSpace(resp.Header.Get("Retry-After")); raw != "" {
		if secs, err := strconv.Atoi(raw); err == nil && secs >= 0 {
			e.RetryAfter = time.Duration(secs) * time.Second
		} else if t, err := http.ParseTime(raw); err == nil {
			if d := time.Until(t); d > 0 {
				e.RetryAfter = d
			}
		}
	}
	return e
}

var _ providers.Embedder = (*OpenAI)(nil)
