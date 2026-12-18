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

const anthropicVersion = "2023-06-01"

// Anthropic implements the Anthropic Messages API (/v1/messages), streaming
// and non-streaming.
type Anthropic struct {
	baseURL string
	apiKey  string
	model   string
	timeout time.Duration
	client  *http.Client
}

// AnthropicOptions configures the Anthropic adapter.
type AnthropicOptions struct {
	BaseURL string
	APIKey  string
	Model   string
	Timeout time.Duration
	Client  *http.Client
}

// NewAnthropic builds the adapter. BaseURL should be the API root
// (https://api.anthropic.com) or include /v1.
func NewAnthropic(opts AnthropicOptions) *Anthropic {
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		base = "https://api.anthropic.com"
	}
	model := opts.Model
	if model == "" {
		model = "claude-sonnet-4-5"
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	client := opts.Client
	if client == nil {
		client = &http.Client{}
	}
	return &Anthropic{baseURL: base, apiKey: opts.APIKey, model: model, timeout: timeout, client: client}
}

func (a *Anthropic) Name() string  { return "anthropic" }
func (a *Anthropic) Model() string { return a.model }

func (a *Anthropic) messagesURL() string {
	switch {
	case strings.HasSuffix(a.baseURL, "/messages"):
		return a.baseURL
	case strings.HasSuffix(a.baseURL, "/v1"):
		return a.baseURL + "/messages"
	default:
		return a.baseURL + "/v1/messages"
	}
}

type anthropicMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// buildBody separates system messages from the conversation and merges
// consecutive same-role turns (the Messages API requires alternation).
func (a *Anthropic) buildBody(req providers.ChatRequest, stream bool) map[string]any {
	var systemParts []string
	msgs := make([]anthropicMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		if m.Role == "system" {
			if strings.TrimSpace(m.Content) != "" {
				systemParts = append(systemParts, m.Content)
			}
			continue
		}
		role := m.Role
		if role != "assistant" {
			role = "user"
		}
		if n := len(msgs); n > 0 && msgs[n-1].Role == role {
			msgs[n-1].Content += "\n\n" + m.Content
			continue
		}
		msgs = append(msgs, anthropicMessage{Role: role, Content: m.Content})
	}
	if len(msgs) == 0 {
		msgs = append(msgs, anthropicMessage{Role: "user", Content: "你好"})
	}
	if msgs[0].Role != "user" {
		msgs = append([]anthropicMessage{{Role: "user", Content: "请继续。"}}, msgs...)
	}
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 800
	}
	body := map[string]any{
		"model":      a.model,
		"max_tokens": maxTokens,
		"messages":   msgs,
		"stream":     stream,
	}
	if len(systemParts) > 0 {
		body["system"] = strings.Join(systemParts, "\n\n")
	}
	if req.Temperature > 0 {
		body["temperature"] = req.Temperature
	}
	return body
}

func (a *Anthropic) newRequest(ctx context.Context, body map[string]any) (*http.Request, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, &providers.Error{Provider: "anthropic", Message: "cannot encode request", Err: err}
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.messagesURL(), bytes.NewReader(raw))
	if err != nil {
		return nil, &providers.Error{Provider: "anthropic", Message: "cannot build request", Err: err}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream, application/json")
	httpReq.Header.Set("anthropic-version", anthropicVersion)
	if a.apiKey != "" {
		httpReq.Header.Set("x-api-key", a.apiKey)
	}
	return httpReq, nil
}

// Complete performs a non-streaming Messages API call.
func (a *Anthropic) Complete(ctx context.Context, req providers.ChatRequest) (*providers.ChatResult, error) {
	ctx, cancel := withDefaultTimeout(ctx, a.timeout)
	defer cancel()
	httpReq, err := a.newRequest(ctx, a.buildBody(req, false))
	if err != nil {
		return nil, err
	}
	resp, err := a.client.Do(httpReq)
	if err != nil {
		return nil, networkError("anthropic", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, upstreamError("anthropic", resp)
	}
	var decoded struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StopReason string `json:"stop_reason"`
		Usage      struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, networkError("anthropic", err)
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		return nil, &providers.Error{Provider: "anthropic", Message: "invalid JSON from upstream", Err: err}
	}
	var text strings.Builder
	for _, block := range decoded.Content {
		if block.Type == "text" {
			text.WriteString(block.Text)
		}
	}
	usage := normalizeUsage(providers.Usage{PromptTokens: decoded.Usage.InputTokens, CompletionTokens: decoded.Usage.OutputTokens}, promptTextOf(req.Messages), text.String())
	return &providers.ChatResult{
		Text:         text.String(),
		Usage:        usage,
		FinishReason: decoded.StopReason,
		Provider:     "anthropic",
		Model:        a.model,
	}, nil
}

type anthropicEvent struct {
	Type    string `json:"type"`
	Message *struct {
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	} `json:"message"`
	Delta *struct {
		Type       string `json:"type"`
		Text       string `json:"text"`
		StopReason string `json:"stop_reason"`
	} `json:"delta"`
	Usage *struct {
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

// Stream performs a streaming Messages API call, parsing message_start,
// content_block_delta and message_delta events.
func (a *Anthropic) Stream(ctx context.Context, req providers.ChatRequest, onDelta providers.StreamHandler) (*providers.ChatResult, error) {
	ctx, cancel := withDefaultTimeout(ctx, a.timeout)
	defer cancel()
	httpReq, err := a.newRequest(ctx, a.buildBody(req, true))
	if err != nil {
		return nil, err
	}
	resp, err := a.client.Do(httpReq)
	if err != nil {
		return nil, networkError("anthropic", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, upstreamError("anthropic", resp)
	}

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
		var ev anthropicEvent
		if err := json.Unmarshal([]byte(payload), &ev); err != nil {
			return nil, &providers.Error{Provider: "anthropic", Message: "invalid stream event from upstream", Err: err}
		}
		sawData = true
		switch ev.Type {
		case "message_start":
			if ev.Message != nil {
				usage.PromptTokens = ev.Message.Usage.InputTokens
				if ev.Message.Usage.OutputTokens > 0 {
					usage.CompletionTokens = ev.Message.Usage.OutputTokens
				}
			}
		case "content_block_delta":
			if ev.Delta != nil && ev.Delta.Text != "" {
				text.WriteString(ev.Delta.Text)
				if onDelta != nil {
					if err := onDelta(ev.Delta.Text); err != nil {
						return nil, err
					}
				}
			}
		case "message_delta":
			if ev.Delta != nil && ev.Delta.StopReason != "" {
				finishReason = ev.Delta.StopReason
			}
			if ev.Usage != nil && ev.Usage.OutputTokens > 0 {
				usage.CompletionTokens = ev.Usage.OutputTokens
			}
		case "error":
			msg := "upstream stream error"
			typ := ""
			if ev.Error != nil {
				typ = ev.Error.Type
				if ev.Error.Message != "" {
					msg = "upstream stream error: " + ev.Error.Message
				}
			}
			retryable := typ == "overloaded_error" || typ == "api_error" || typ == "rate_limit_error"
			perr := &providers.Error{Provider: "anthropic", Message: msg, Retryable: retryable}
			if retryable {
				perr.Err = providers.ErrUnavailable
			}
			return nil, perr
		case "message_stop":
			// End of stream.
		}
	}
	if err := scanner.Err(); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, &providers.Error{Provider: "anthropic", Message: "upstream stream interrupted", Retryable: true, Err: fmt.Errorf("%w: %v", providers.ErrUnavailable, err)}
	}
	if !sawData {
		return nil, &providers.Error{Provider: "anthropic", Message: "upstream returned an empty stream", Retryable: true, Err: providers.ErrUnavailable}
	}
	full := text.String()
	usage = normalizeUsage(usage, promptTextOf(req.Messages), full)
	return &providers.ChatResult{
		Text:         full,
		Usage:        usage,
		FinishReason: finishReason,
		Provider:     "anthropic",
		Model:        a.model,
	}, nil
}

var _ providers.LLM = (*Anthropic)(nil)
