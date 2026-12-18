package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"deepwrite/api/internal/providers"
	"deepwrite/api/internal/service/writing"
)

// --- mock adapter -------------------------------------------------------------

func TestMockComposeActionsAdaptToRequest(t *testing.T) {
	m := NewMock("")
	if m.Name() != "mock" || m.Model() != "deepwrite-mock" {
		t.Fatalf("mock identity = %s/%s", m.Name(), m.Model())
	}
	sources := []writing.Source{
		{Index: 1, Title: "注意力机制笔记", Content: "注意力机制通过查询、键和值计算权重，使模型关注输入中的相关部分。"},
		{Index: 2, Title: "Transformer 综述", Content: "多头注意力提升了模型的表达能力。"},
	}
	cases := []struct {
		action string
		in     writing.ComposeInput
		want   []string
	}{
		{writing.ActionContinue, writing.ComposeInput{Action: "continue", ContextBefore: "人工智能正在改变教育。", ContextAfter: "下面讨论具体应用。"}, []string{"承接上文", "[1]", "注意力机制笔记"}},
		{writing.ActionRewrite, writing.ComposeInput{Action: "rewrite", Text: "但是这个方法非常有效，所以很多人使用。", Instruction: "使表达更书面化"}, []string{"改写如下", "然而", "因此", "[1]"}},
		{writing.ActionPolish, writing.ComposeInput{Action: "polish", Text: "这个方案非常不错。"}, []string{"润色后的文字", "十分", "[1]"}},
		{writing.ActionOutline, writing.ComposeInput{Action: "outline", Text: "人工智能与高等教育。"}, []string{"结构化提纲", "一、", "五、", "[1]"}},
		{writing.ActionCustom, writing.ComposeInput{Action: "custom", Instruction: "写一段关于人工智能与教育的引言"}, []string{"按照你的要求", "人工智能与教育", "[1]"}},
	}
	for _, tc := range cases {
		in := tc.in
		in.MaxTokens = 800
		msgs := writing.ComposeMessages(in, sources)
		res, err := m.Complete(context.Background(), providers.ChatRequest{Messages: msgs, MaxTokens: 800})
		if err != nil {
			t.Fatalf("%s: Complete: %v", tc.action, err)
		}
		if strings.TrimSpace(res.Text) == "" {
			t.Fatalf("%s: empty output", tc.action)
		}
		for _, want := range tc.want {
			if !strings.Contains(res.Text, want) {
				t.Errorf("%s: output missing %q:\n%s", tc.action, want, res.Text)
			}
		}
		if res.Provider != "mock" || res.Model != "deepwrite-mock" || res.FinishReason != "stop" {
			t.Errorf("%s: bad result metadata: %+v", tc.action, res)
		}
		if res.Usage.PromptTokens <= 0 || res.Usage.CompletionTokens <= 0 || res.Usage.TotalTokens != res.Usage.PromptTokens+res.Usage.CompletionTokens {
			t.Errorf("%s: bad usage: %+v", tc.action, res.Usage)
		}
		// Deterministic: a second call returns identical text.
		res2, _ := m.Complete(context.Background(), providers.ChatRequest{Messages: msgs, MaxTokens: 800})
		if res2.Text != res.Text {
			t.Errorf("%s: mock output is not deterministic", tc.action)
		}
	}
}

func TestMockWithoutSourcesDoesNotFabricateCitations(t *testing.T) {
	m := NewMock("")
	msgs := writing.ComposeMessages(writing.ComposeInput{Action: "custom", Instruction: "写一段引言", MaxTokens: 800}, nil)
	res, err := m.Complete(context.Background(), providers.ChatRequest{Messages: msgs})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if strings.Contains(res.Text, "[1]") {
		t.Errorf("mock output should not cite without sources:\n%s", res.Text)
	}
}

func TestMockChatUsesSourcesAndHistory(t *testing.T) {
	m := NewMock("")
	sources := []writing.Source{
		{Index: 1, Title: "注意力机制笔记", Content: "注意力机制通过查询、键和值计算权重。"},
		{Index: 2, Title: "Transformer 综述", Content: "多头注意力提升了表达能力。"},
	}
	withSources := writing.ChatMessages(nil, "什么是注意力机制？", sources)
	res, err := m.Complete(context.Background(), providers.ChatRequest{Messages: withSources})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	for _, want := range []string{"（演示模式）", "什么是注意力机制", "[1]", "[2]", "注意力机制笔记", "Transformer 综述"} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("chat answer missing %q:\n%s", want, res.Text)
		}
	}
	// Without sources: says so and does not cite.
	noSources := writing.ChatMessages(nil, "一个没有资料的问题", nil)
	res2, _ := m.Complete(context.Background(), providers.ChatRequest{Messages: noSources})
	if strings.Contains(res2.Text, "[1]") || !strings.Contains(res2.Text, "没有检索到") {
		t.Errorf("chat without sources should explain and not cite:\n%s", res2.Text)
	}
	// Prior history is acknowledged.
	history := []providers.ChatMessage{
		{Role: "user", Content: "上一轮问题"},
		{Role: "assistant", Content: "上一轮回答"},
	}
	withHistory := writing.ChatMessages(history, "继续追问", sources)
	res3, _ := m.Complete(context.Background(), providers.ChatRequest{Messages: withHistory})
	if !strings.Contains(res3.Text, "此前对话") {
		t.Errorf("chat with history should acknowledge it:\n%s", res3.Text)
	}
	// Deterministic.
	res4, _ := m.Complete(context.Background(), providers.ChatRequest{Messages: withSources})
	if res4.Text != res.Text {
		t.Errorf("chat mock output is not deterministic")
	}
}

func TestMockStreamEmitsDeltasAndHonorsCancel(t *testing.T) {
	m := NewMockWithOptions(MockOptions{Model: "deepwrite-mock", ChunkRunes: 8, Delay: time.Millisecond})
	msgs := writing.ComposeMessages(writing.ComposeInput{Action: "custom", Instruction: "写一段话", MaxTokens: 400}, nil)
	full, _ := m.Complete(context.Background(), providers.ChatRequest{Messages: msgs})
	var deltas []string
	var reused strings.Builder
	res, err := m.Stream(context.Background(), providers.ChatRequest{Messages: msgs}, func(d string) error {
		deltas = append(deltas, d)
		reused.WriteString(d)
		return nil
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if len(deltas) < 3 {
		t.Fatalf("expected multiple streamed deltas, got %d", len(deltas))
	}
	for i, d := range deltas {
		if n := len([]rune(d)); n > 8 {
			t.Errorf("delta %d has %d runes, want <= 8", i, n)
		}
	}
	if reused.String() != full.Text {
		t.Errorf("streamed text differs from Complete output")
	}
	if res.Text != full.Text {
		t.Errorf("result text differs from assembled deltas")
	}

	// Cancellation between deltas aborts the stream.
	ctx, cancel := context.WithCancel(context.Background())
	seen := 0
	_, err = m.Stream(ctx, providers.ChatRequest{Messages: msgs}, func(d string) error {
		seen++
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled stream error = %v, want context.Canceled", err)
	}
	if seen != 1 {
		t.Errorf("stream continued after cancel: saw %d deltas", seen)
	}

	// A handler error aborts the stream.
	boom := errors.New("stop")
	_, err = m.Stream(context.Background(), providers.ChatRequest{Messages: msgs}, func(d string) error { return boom })
	if !errors.Is(err, boom) {
		t.Errorf("handler error = %v", err)
	}
}

// --- OpenAI-compatible adapter -------------------------------------------------

type capturedRequest struct {
	path   string
	header http.Header
	body   map[string]any
	raw    string
}

func newOpenAITestServer(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, body map[string]any, raw string)) (*httptest.Server, *[]capturedRequest) {
	t.Helper()
	var mu sync.Mutex
	var captured []capturedRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBytes, _ := readAll(r)
		var body map[string]any
		_ = json.Unmarshal(rawBytes, &body)
		mu.Lock()
		captured = append(captured, capturedRequest{path: r.URL.Path, header: r.Header.Clone(), body: body, raw: string(rawBytes)})
		mu.Unlock()
		handler(w, r, body, string(rawBytes))
	}))
	t.Cleanup(srv.Close)
	return srv, &captured
}

func readAll(r *http.Request) ([]byte, error) {
	defer r.Body.Close()
	var buf []byte
	tmp := make([]byte, 4096)
	for {
		n, err := r.Body.Read(tmp)
		buf = append(buf, tmp[:n]...)
		if err != nil {
			if err.Error() == "EOF" {
				return buf, nil
			}
			return buf, nil
		}
	}
}

func sseChunk(w http.ResponseWriter, payload any) {
	w.Header().Set("Content-Type", "text/event-stream")
	b, _ := json.Marshal(payload)
	fmt.Fprintf(w, "data: %s\n\n", b)
}

func TestOpenAIStream(t *testing.T) {
	srv, captured := newOpenAITestServer(t, func(w http.ResponseWriter, r *http.Request, body map[string]any, raw string) {
		w.Header().Set("Content-Type", "text/event-stream")
		sseChunk(w, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "你"}, "finish_reason": nil}}})
		sseChunk(w, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "好"}, "finish_reason": nil}}})
		sseChunk(w, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": "stop"}}})
		sseChunk(w, map[string]any{"choices": []any{}, "usage": map[string]any{"prompt_tokens": 11, "completion_tokens": 2, "total_tokens": 13}})
		fmt.Fprint(w, "data: [DONE]\n\n")
	})
	p := NewOpenAI(OpenAIOptions{BaseURL: srv.URL + "/v1", APIKey: "test-key", Model: "test-model", Timeout: 5 * time.Second})
	var deltas []string
	res, err := p.Stream(context.Background(), providers.ChatRequest{
		Messages:  []providers.ChatMessage{{Role: "system", Content: "s"}, {Role: "user", Content: "u"}},
		MaxTokens: 123,
	}, func(d string) error { deltas = append(deltas, d); return nil })
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if res.Text != "你好" || res.Usage.PromptTokens != 11 || res.Usage.CompletionTokens != 2 || res.Usage.TotalTokens != 13 || res.FinishReason != "stop" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.Provider != "openai" || res.Model != "test-model" {
		t.Fatalf("identity = %s/%s", res.Provider, res.Model)
	}
	if len(deltas) != 2 || deltas[0] != "你" || deltas[1] != "好" {
		t.Fatalf("deltas = %v", deltas)
	}
	reqs := *captured
	if len(reqs) != 1 {
		t.Fatalf("requests = %d, want 1", len(reqs))
	}
	req := reqs[0]
	if req.path != "/v1/chat/completions" {
		t.Errorf("path = %q", req.path)
	}
	if req.header.Get("Authorization") != "Bearer test-key" {
		t.Errorf("authorization header = %q", req.header.Get("Authorization"))
	}
	if req.body["model"] != "test-model" || req.body["stream"] != true || req.body["max_tokens"] != float64(123) {
		t.Errorf("request body = %+v", req.body)
	}
	so, _ := req.body["stream_options"].(map[string]any)
	if so == nil || so["include_usage"] != true {
		t.Errorf("stream_options.include_usage missing: %+v", req.body["stream_options"])
	}
}

func TestOpenAIStreamEstimatesUsageWhenAbsent(t *testing.T) {
	srv, _ := newOpenAITestServer(t, func(w http.ResponseWriter, r *http.Request, body map[string]any, raw string) {
		w.Header().Set("Content-Type", "text/event-stream")
		sseChunk(w, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "你好，世界"}, "finish_reason": "stop"}}})
		fmt.Fprint(w, "data: [DONE]\n\n")
	})
	p := NewOpenAI(OpenAIOptions{BaseURL: srv.URL, APIKey: "k", Model: "m", Timeout: 5 * time.Second})
	res, err := p.Stream(context.Background(), providers.ChatRequest{Messages: []providers.ChatMessage{{Role: "user", Content: "请回答"}}}, nil)
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if res.Usage.PromptTokens <= 0 || res.Usage.CompletionTokens <= 0 || res.Usage.TotalTokens != res.Usage.PromptTokens+res.Usage.CompletionTokens {
		t.Fatalf("usage not estimated: %+v", res.Usage)
	}
}

func TestOpenAIStreamRetriesWithoutStreamOptions(t *testing.T) {
	srv, captured := newOpenAITestServer(t, func(w http.ResponseWriter, r *http.Request, body map[string]any, raw string) {
		if _, has := body["stream_options"]; has {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Unrecognized request argument supplied: stream_options","type":"invalid_request_error"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		sseChunk(w, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "ok"}, "finish_reason": "stop"}}})
		fmt.Fprint(w, "data: [DONE]\n\n")
	})
	p := NewOpenAI(OpenAIOptions{BaseURL: srv.URL, APIKey: "k", Model: "m", Timeout: 5 * time.Second})
	var deltas []string
	res, err := p.Stream(context.Background(), providers.ChatRequest{Messages: []providers.ChatMessage{{Role: "user", Content: "u"}}}, func(d string) error {
		deltas = append(deltas, d)
		return nil
	})
	if err != nil {
		t.Fatalf("Stream with stream_options fallback: %v", err)
	}
	if res.Text != "ok" || len(deltas) != 1 {
		t.Fatalf("unexpected result: %+v deltas=%v", res, deltas)
	}
	reqs := *captured
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2 (with then without stream_options)", len(reqs))
	}
	if _, has := reqs[0].body["stream_options"]; !has {
		t.Errorf("first request should include stream_options")
	}
	if _, has := reqs[1].body["stream_options"]; has {
		t.Errorf("second request should omit stream_options")
	}
	if reqs[1].body["stream"] != true {
		t.Errorf("fallback request should still stream")
	}
}

func TestOpenAIErrors(t *testing.T) {
	t.Run("429 retryable with Retry-After", func(t *testing.T) {
		srv, _ := newOpenAITestServer(t, func(w http.ResponseWriter, r *http.Request, body map[string]any, raw string) {
			w.Header().Set("Retry-After", "3")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"rate limited"}}`))
		})
		p := NewOpenAI(OpenAIOptions{BaseURL: srv.URL, APIKey: "k", Model: "m", Timeout: 5 * time.Second})
		_, err := p.Complete(context.Background(), providers.ChatRequest{Messages: []providers.ChatMessage{{Role: "user", Content: "u"}}})
		var pe *providers.Error
		if !errors.As(err, &pe) {
			t.Fatalf("err = %v, want *providers.Error", err)
		}
		if pe.StatusCode != 429 || !pe.Retryable || pe.RetryAfter != 3*time.Second || !errors.Is(err, providers.ErrUnavailable) {
			t.Fatalf("unexpected error: %+v", pe)
		}
	})
	t.Run("400 is permanent and not retried for stream_options", func(t *testing.T) {
		srv, captured := newOpenAITestServer(t, func(w http.ResponseWriter, r *http.Request, body map[string]any, raw string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid model"}}`))
		})
		p := NewOpenAI(OpenAIOptions{BaseURL: srv.URL, APIKey: "k", Model: "m", Timeout: 5 * time.Second})
		_, err := p.Stream(context.Background(), providers.ChatRequest{Messages: []providers.ChatMessage{{Role: "user", Content: "u"}}}, nil)
		var pe *providers.Error
		if !errors.As(err, &pe) || pe.StatusCode != 400 || pe.Retryable {
			t.Fatalf("err = %v", err)
		}
		if len(*captured) != 1 {
			t.Fatalf("400 unrelated to stream_options should not retry; requests=%d", len(*captured))
		}
	})
	t.Run("network error is retryable", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		url := srv.URL
		srv.Close() // closed port -> connection refused
		p := NewOpenAI(OpenAIOptions{BaseURL: url, APIKey: "k", Model: "m", Timeout: 2 * time.Second})
		_, err := p.Complete(context.Background(), providers.ChatRequest{Messages: []providers.ChatMessage{{Role: "user", Content: "u"}}})
		var pe *providers.Error
		if !errors.As(err, &pe) || !pe.Retryable || !errors.Is(err, providers.ErrUnavailable) {
			t.Fatalf("network err = %v", err)
		}
	})
}

func TestOpenAIComplete(t *testing.T) {
	srv, _ := newOpenAITestServer(t, func(w http.ResponseWriter, r *http.Request, body map[string]any, raw string) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": "完整回答"}, "finish_reason": "stop"}},
			"usage":   map[string]any{"prompt_tokens": 7, "completion_tokens": 3, "total_tokens": 10},
		})
	})
	p := NewOpenAI(OpenAIOptions{BaseURL: srv.URL + "/v1", APIKey: "k", Model: "m", Timeout: 5 * time.Second})
	res, err := p.Complete(context.Background(), providers.ChatRequest{Messages: []providers.ChatMessage{{Role: "user", Content: "u"}}})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if res.Text != "完整回答" || res.Usage.PromptTokens != 7 || res.Usage.CompletionTokens != 3 || res.Usage.TotalTokens != 10 || res.FinishReason != "stop" {
		t.Fatalf("unexpected result: %+v", res)
	}
	// Missing usage is estimated.
	srv2, _ := newOpenAITestServer(t, func(w http.ResponseWriter, r *http.Request, body map[string]any, raw string) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"只有内容"},"finish_reason":"stop"}]}`))
	})
	p2 := NewOpenAI(OpenAIOptions{BaseURL: srv2.URL, APIKey: "k", Model: "m", Timeout: 5 * time.Second})
	res2, err := p2.Complete(context.Background(), providers.ChatRequest{Messages: []providers.ChatMessage{{Role: "user", Content: "请回答这个问题"}}})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if res2.Usage.PromptTokens <= 0 || res2.Usage.CompletionTokens <= 0 || res2.Usage.TotalTokens != res2.Usage.PromptTokens+res2.Usage.CompletionTokens {
		t.Fatalf("usage not estimated: %+v", res2.Usage)
	}
}

// --- Anthropic adapter --------------------------------------------------------

func TestAnthropicStream(t *testing.T) {
	var captured map[string]any
	var header http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := readAll(r)
		_ = json.Unmarshal(raw, &captured)
		header = r.Header.Clone()
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path = %q, want /v1/messages", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		writeEvent := func(event string, payload any) {
			b, _ := json.Marshal(payload)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
		}
		writeEvent("message_start", map[string]any{"type": "message_start", "message": map[string]any{"usage": map[string]any{"input_tokens": 9, "output_tokens": 1}}})
		writeEvent("content_block_start", map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text", "text": ""}})
		writeEvent("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": "你"}})
		writeEvent("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": "好"}})
		writeEvent("message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": "end_turn"}, "usage": map[string]any{"output_tokens": 2}})
		writeEvent("message_stop", map[string]any{"type": "message_stop"})
	}))
	defer srv.Close()

	// BaseURL with a /v1 suffix must not produce /v1/v1/messages.
	p := NewAnthropic(AnthropicOptions{BaseURL: srv.URL + "/v1", APIKey: "anthropic-key", Model: "claude-test", Timeout: 5 * time.Second})
	var deltas []string
	res, err := p.Stream(context.Background(), providers.ChatRequest{
		Messages: []providers.ChatMessage{
			{Role: "system", Content: "系统提示"},
			{Role: "user", Content: "第一轮"},
			{Role: "assistant", Content: "第一轮回答"},
			{Role: "user", Content: "第二轮"},
		},
		MaxTokens: 300,
	}, func(d string) error { deltas = append(deltas, d); return nil })
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if res.Text != "你好" || res.Usage.PromptTokens != 9 || res.Usage.CompletionTokens != 2 || res.FinishReason != "end_turn" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.Provider != "anthropic" || res.Model != "claude-test" {
		t.Fatalf("identity = %s/%s", res.Provider, res.Model)
	}
	if len(deltas) != 2 || deltas[0] != "你" || deltas[1] != "好" {
		t.Fatalf("deltas = %v", deltas)
	}
	if header.Get("x-api-key") != "anthropic-key" || header.Get("anthropic-version") != "2023-06-01" || header.Get("Content-Type") != "application/json" {
		t.Errorf("headers = %v", header)
	}
	if captured["model"] != "claude-test" || captured["stream"] != true || captured["max_tokens"] != float64(300) || captured["system"] != "系统提示" {
		t.Errorf("request body = %+v", captured)
	}
	msgs, _ := captured["messages"].([]any)
	if len(msgs) != 3 {
		t.Errorf("messages should exclude system and keep 3 turns: %+v", msgs)
	}
	for _, m := range msgs {
		if m.(map[string]any)["role"] == "system" {
			t.Errorf("system message leaked into messages: %+v", msgs)
		}
	}
}

func TestAnthropicCompleteAndErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path = %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"content":     []any{map[string]any{"type": "text", "text": "完整回答"}, map[string]any{"type": "tool_use", "id": "x"}},
			"stop_reason": "end_turn",
			"usage":       map[string]any{"input_tokens": 12, "output_tokens": 4},
		})
	}))
	defer srv.Close()
	p := NewAnthropic(AnthropicOptions{BaseURL: srv.URL, APIKey: "k", Model: "m", Timeout: 5 * time.Second})
	res, err := p.Complete(context.Background(), providers.ChatRequest{Messages: []providers.ChatMessage{{Role: "user", Content: "u"}}})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if res.Text != "完整回答" || res.Usage.PromptTokens != 12 || res.Usage.CompletionTokens != 4 || res.FinishReason != "end_turn" {
		t.Fatalf("unexpected result: %+v", res)
	}

	// Overloaded 529 is retryable; 401 is not.
	overloaded := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(529)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`))
	}))
	defer overloaded.Close()
	p2 := NewAnthropic(AnthropicOptions{BaseURL: overloaded.URL, APIKey: "k", Model: "m", Timeout: 5 * time.Second})
	_, err = p2.Complete(context.Background(), providers.ChatRequest{Messages: []providers.ChatMessage{{Role: "user", Content: "u"}}})
	var pe *providers.Error
	if !errors.As(err, &pe) || pe.StatusCode != 529 || !pe.Retryable {
		t.Fatalf("529 error = %v", err)
	}
	unauthorized := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`))
	}))
	defer unauthorized.Close()
	p3 := NewAnthropic(AnthropicOptions{BaseURL: unauthorized.URL, APIKey: "bad", Model: "m", Timeout: 5 * time.Second})
	_, err = p3.Complete(context.Background(), providers.ChatRequest{Messages: []providers.ChatMessage{{Role: "user", Content: "u"}}})
	if !errors.As(err, &pe) || pe.StatusCode != 401 || pe.Retryable {
		t.Fatalf("401 error = %v", err)
	}
}

func TestAnthropicStreamErrorMessageRedactsNothingLeaky(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"Overloaded\"}}\n\n")
	}))
	defer srv.Close()
	p := NewAnthropic(AnthropicOptions{BaseURL: srv.URL, APIKey: "secret-key-should-not-appear", Model: "m", Timeout: 5 * time.Second})
	_, err := p.Stream(context.Background(), providers.ChatRequest{Messages: []providers.ChatMessage{{Role: "user", Content: "u"}}}, nil)
	var pe *providers.Error
	if !errors.As(err, &pe) || !pe.Retryable {
		t.Fatalf("stream error event = %v", err)
	}
	if strings.Contains(err.Error(), "secret-key-should-not-appear") {
		t.Fatalf("provider error leaked the API key")
	}
}
