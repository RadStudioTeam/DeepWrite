package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"deepwrite/api/internal/providers"
)

// OpenAI implements the OpenAI-compatible /chat/completions protocol, which
// also covers DeepSeek, Qwen (DashScope compatible mode), Zhipu and Volcengine
// Ark gateways by changing the base URL, key and model.
type OpenAI struct {
	name    string
	baseURL string
	apiKey  string
	model   string
	timeout time.Duration
	client  *http.Client
}

// OpenAIOptions configures an OpenAI-compatible adapter.
type OpenAIOptions struct {
	BaseURL string
	APIKey  string
	Model   string
	Timeout time.Duration
	Client  *http.Client // optional, mainly for tests
}

// NewOpenAI builds the adapter. The base URL should include the API version
// prefix (e.g. https://api.openai.com/v1).
func NewOpenAI(opts OpenAIOptions) *OpenAI {
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	model := opts.Model
	if model == "" {
		model = "gpt-4o-mini"
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	client := opts.Client
	if client == nil {
		client = &http.Client{}
	}
	return &OpenAI{name: "openai", baseURL: base, apiKey: opts.APIKey, model: model, timeout: timeout, client: client}
}

func (o *OpenAI) Name() string  { return o.name }
func (o *OpenAI) Model() string { return o.model }

func (o *OpenAI) chatURL() string {
	if strings.HasSuffix(o.baseURL, "/chat/completions") {
		return o.baseURL
	}
	return endpoint(o.baseURL, "/chat/completions")
}

type openAIMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type openAIRequest struct {
	Model         string          `json:"model"`
	Messages      []openAIMessage `json:"messages"`
	MaxTokens     int             `json:"max_tokens,omitempty"`
	Temperature   *float64        `json:"temperature,omitempty"`
	Stream        bool            `json:"stream,omitempty"`
	StreamOptions *streamOptions  `json:"stream_options,omitempty"`
}

type streamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

func (o *OpenAI) buildBody(req providers.ChatRequest, stream bool) map[string]any {
	msgs := make([]openAIMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		msgs = append(msgs, openAIMessage{Role: m.Role, Content: m.Content})
	}
	body := map[string]any{
		"model":    o.model,
		"messages": msgs,
		"stream":   stream,
	}
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 800
	}
	body["max_tokens"] = maxTokens
	if req.Temperature > 0 {
		body["temperature"] = req.Temperature
	}
	if stream {
		body["stream_options"] = map[string]any{"include_usage": true}
	}
	return body
}

func (o *OpenAI) newRequest(ctx context.Context, body map[string]any) (*http.Request, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, &providers.Error{Provider: o.name, Message: "cannot encode request", Err: err}
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, o.chatURL(), bytes.NewReader(raw))
	if err != nil {
		return nil, &providers.Error{Provider: o.name, Message: "cannot build request", Err: err}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream, application/json")
	if o.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+o.apiKey)
	}
	return httpReq, nil
}

// Complete performs a non-streaming chat completion.
func (o *OpenAI) Complete(ctx context.Context, req providers.ChatRequest) (*providers.ChatResult, error) {
	ctx, cancel := withDefaultTimeout(ctx, o.timeout)
	defer cancel()
	httpReq, err := o.newRequest(ctx, o.buildBody(req, false))
	if err != nil {
		return nil, err
	}
	resp, err := o.client.Do(httpReq)
	if err != nil {
		return nil, networkError(o.name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, upstreamError(o.name, resp)
	}
	var decoded struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage *struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, networkError(o.name, err)
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		return nil, &providers.Error{Provider: o.name, Message: "invalid JSON from upstream", Err: err}
	}
	if len(decoded.Choices) == 0 {
		return nil, &providers.Error{Provider: o.name, Message: "upstream returned no choices"}
	}
	text := decoded.Choices[0].Message.Content
	usage := providers.Usage{}
	if decoded.Usage != nil {
		usage = providers.Usage{PromptTokens: decoded.Usage.PromptTokens, CompletionTokens: decoded.Usage.CompletionTokens, TotalTokens: decoded.Usage.TotalTokens}
	}
	usage = normalizeUsage(usage, promptTextOf(req.Messages), text)
	return &providers.ChatResult{
		Text:         text,
		Usage:        usage,
		FinishReason: decoded.Choices[0].FinishReason,
		Provider:     o.name,
		Model:        o.model,
	}, nil
}

type openAIStreamChunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

// Stream performs a streaming chat completion, invoking onDelta for each text
// delta. The usage chunk requested via stream_options.include_usage is parsed;
// if usage is missing it is estimated.
func (o *OpenAI) Stream(ctx context.Context, req providers.ChatRequest, onDelta providers.StreamHandler) (*providers.ChatResult, error) {
	ctx, cancel := withDefaultTimeout(ctx, o.timeout)
	defer cancel()

	// Some OpenAI-compatible gateways reject stream_options. Try once with it,
	// then retry once without it if the upstream complains about the field.
	body := o.buildBody(req, true)
	var resp *http.Response
	var lastErr *providers.Error
	for attempt := 0; attempt < 2; attempt++ {
		httpReq, err := o.newRequest(ctx, body)
		if err != nil {
			return nil, err
		}
		resp, err = o.client.Do(httpReq)
		if err != nil {
			return nil, networkError(o.name, err)
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			break
		}
		perr := upstreamError(o.name, resp)
		resp.Body.Close()
		resp = nil
		lastErr = perr
		lowered := strings.ToLower(perr.Message)
		retryWithout := attempt == 0 && (perr.StatusCode == http.StatusBadRequest || perr.StatusCode == http.StatusUnprocessableEntity) &&
			(strings.Contains(lowered, "stream_options") || strings.Contains(lowered, "include_usage"))
		if !retryWithout {
			return nil, perr
		}
		delete(body, "stream_options")
	}
	if resp == nil {
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, &providers.Error{Provider: o.name, Message: "upstream returned no response", Retryable: true, Err: providers.ErrUnavailable}
	}
	defer resp.Body.Close()

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4<<20)
	var (
		text         strings.Builder
		usage        providers.Usage
		finishReason string
		sawData      bool
	)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" {
			continue
		}
		if payload == "[DONE]" {
			break
		}
		sawData = true
		var chunk openAIStreamChunk
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			return nil, &providers.Error{Provider: o.name, Message: "invalid stream chunk from upstream", Err: err}
		}
		if chunk.Error != nil {
			return nil, &providers.Error{Provider: o.name, Message: "upstream stream error: " + chunk.Error.Message, Retryable: true, Err: providers.ErrUnavailable}
		}
		if chunk.Usage != nil {
			usage = providers.Usage{PromptTokens: chunk.Usage.PromptTokens, CompletionTokens: chunk.Usage.CompletionTokens, TotalTokens: chunk.Usage.TotalTokens}
		}
		for _, c := range chunk.Choices {
			if c.Delta.Content != "" {
				text.WriteString(c.Delta.Content)
				if onDelta != nil {
					if err := onDelta(c.Delta.Content); err != nil {
						return nil, err
					}
				}
			}
			if c.FinishReason != nil && *c.FinishReason != "" {
				finishReason = *c.FinishReason
			}
		}
	}
	if err := scanner.Err(); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, &providers.Error{Provider: o.name, Message: "upstream stream interrupted", Retryable: true, Err: fmt.Errorf("%w: %v", providers.ErrUnavailable, err)}
	}
	if !sawData {
		return nil, &providers.Error{Provider: o.name, Message: "upstream returned an empty stream", Retryable: true, Err: providers.ErrUnavailable}
	}
	full := text.String()
	usage = normalizeUsage(usage, promptTextOf(req.Messages), full)
	return &providers.ChatResult{
		Text:         full,
		Usage:        usage,
		FinishReason: finishReason,
		Provider:     o.name,
		Model:        o.model,
	}, nil
}

var _ providers.LLM = (*OpenAI)(nil)
