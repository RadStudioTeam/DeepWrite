package embed

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"deepwrite/api/internal/providers"
)

func cosine(a, b []float32) float64 {
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

func TestHashEmbedderDeterminismAndShape(t *testing.T) {
	h := NewHash("", 0)
	if h.Name() != "hash" || h.Model() != "hash-ngram-384" || h.Dimensions() != 384 {
		t.Fatalf("identity = %s/%s/%d", h.Name(), h.Model(), h.Dimensions())
	}
	texts := []string{"注意力机制是 Transformer 的核心组件", "Machine learning for education", "注意力机制", ""}
	res, err := h.Embed(context.Background(), texts)
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if len(res.Vectors) != len(texts) || res.Provider != "hash" || res.Model != "hash-ngram-384" {
		t.Fatalf("unexpected result envelope: %+v", res)
	}
	for i, v := range res.Vectors {
		if len(v) != 384 {
			t.Fatalf("vector %d has %d dims", i, len(v))
		}
	}
	// Non-empty vectors are L2-normalized; the empty text yields a zero vector.
	for i := 0; i < 3; i++ {
		var norm float64
		for _, x := range res.Vectors[i] {
			norm += float64(x) * float64(x)
		}
		if math.Abs(math.Sqrt(norm)-1) > 1e-4 {
			t.Errorf("vector %d norm = %f, want 1", i, math.Sqrt(norm))
		}
	}
	for _, x := range res.Vectors[3] {
		if x != 0 {
			t.Fatalf("empty text should map to the zero vector")
		}
	}
	// Deterministic across calls and instances.
	res2, _ := h.Embed(context.Background(), texts)
	for i := range texts {
		for j := range res.Vectors[i] {
			if res.Vectors[i][j] != res2.Vectors[i][j] {
				t.Fatalf("embedding %d differs between calls at dim %d", i, j)
			}
		}
	}
	other := NewHash("", 0)
	res3, _ := other.Embed(context.Background(), texts)
	for i := range texts {
		for j := range res.Vectors[i] {
			if res.Vectors[i][j] != res3.Vectors[i][j] {
				t.Fatalf("embedding %d differs between instances at dim %d", i, j)
			}
		}
	}
	// Usage is estimated for non-empty inputs only.
	if res.Usage.PromptTokens <= 0 || res.Usage.TotalTokens != res.Usage.PromptTokens {
		t.Errorf("unexpected usage: %+v", res.Usage)
	}
}

func TestHashEmbedderLexicalSimilarity(t *testing.T) {
	h := NewHash("", 384)
	res, err := h.Embed(context.Background(), []string{
		"机器学习是人工智能的重要分支，研究如何从数据中学习规律",
		"机器学习是人工智能的重要分支",
		"今天天气很好，适合去公园散步",
		"Machine learning is a branch of artificial intelligence",
		"machine learning models learn from data",
		"the weather is nice today",
	})
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	v := res.Vectors
	relatedCN := cosine(v[0], v[1])
	unrelatedCN := cosine(v[0], v[2])
	if relatedCN <= unrelatedCN || relatedCN < 0.45 {
		t.Errorf("Chinese similarity: related=%f unrelated=%f (expected related clearly higher)", relatedCN, unrelatedCN)
	}
	relatedEN := cosine(v[3], v[4])
	unrelatedEN := cosine(v[3], v[5])
	if relatedEN <= unrelatedEN || relatedEN < 0.3 {
		t.Errorf("English similarity: related=%f unrelated=%f", relatedEN, unrelatedEN)
	}
	if relatedCN < 0.3 {
		t.Errorf("related Chinese docs should have substantial similarity, got %f", relatedCN)
	}
}

func TestHashEmbedderCustomDimensionsAndCancel(t *testing.T) {
	h := NewHash("custom-model", 128)
	if h.Dimensions() != 128 || h.Model() != "custom-model" {
		t.Fatalf("custom hash identity = %s/%d", h.Model(), h.Dimensions())
	}
	res, err := h.Embed(context.Background(), []string{"测试文本"})
	if err != nil || len(res.Vectors[0]) != 128 {
		t.Fatalf("custom dims: %v %d", err, len(res.Vectors[0]))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.Embed(ctx, []string{"x"}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled Embed error = %v", err)
	}
}

func TestOpenAIEmbedBatchingAndOrdering(t *testing.T) {
	var requests atomic.Int32
	var mu = make(chan struct{}, 1)
	var batchSizes []int
	var sawDimensions, sawModel atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" {
			t.Errorf("path = %q, want /v1/embeddings", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer embed-key" {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
		}
		var body struct {
			Model      string   `json:"model"`
			Input      []string `json:"input"`
			Dimensions int      `json:"dimensions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		mu <- struct{}{}
		batchSizes = append(batchSizes, len(body.Input))
		<-mu
		if body.Model == "embed-model" {
			sawModel.Store(true)
		}
		if body.Dimensions == 8 {
			sawDimensions.Store(true)
		}
		// Return the data in reverse index order and with a per-input vector
		// derived from the text so ordering can be verified.
		data := make([]map[string]any, 0, len(body.Input))
		for i := len(body.Input) - 1; i >= 0; i-- {
			vec := make([]float32, 8)
			vec[0] = float32(len(body.Input[i]))
			data = append(data, map[string]any{"index": i, "embedding": vec})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data":  data,
			"usage": map[string]any{"prompt_tokens": 5, "total_tokens": 5},
		})
		requests.Add(1)
	}))
	defer srv.Close()

	o := NewOpenAI(OpenAIOptions{BaseURL: srv.URL + "/v1", APIKey: "embed-key", Model: "embed-model", Dimensions: 8, Timeout: 5 * time.Second})
	if o.Dimensions() != 8 || o.Name() != "openai" || o.Model() != "embed-model" {
		t.Fatalf("identity = %s/%s dims=%d", o.Name(), o.Model(), o.Dimensions())
	}
	texts := make([]string, 70)
	for i := range texts {
		texts[i] = strings.Repeat("词", i%7+1)
	}
	texts[3] = "   " // blank input is not sent upstream and gets a zero vector
	res, err := o.Embed(context.Background(), texts)
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if len(res.Vectors) != 70 {
		t.Fatalf("vectors = %d, want 70", len(res.Vectors))
	}
	if requests.Load() != 2 {
		t.Fatalf("requests = %d, want 2 batches (64 + 6 non-empty)", requests.Load())
	}
	for _, sz := range batchSizes {
		if sz > 64 {
			t.Errorf("batch size %d exceeds 64", sz)
		}
	}
	if !sawModel.Load() || !sawDimensions.Load() {
		t.Errorf("model/dimensions not sent (model=%v dims=%v)", sawModel.Load(), sawDimensions.Load())
	}
	// Blank input -> zero vector.
	for _, x := range res.Vectors[3] {
		if x != 0 {
			t.Fatalf("blank input should get a zero vector")
		}
	}
	// Ordering: each non-blank vector's first component must equal len(text).
	for i, text := range texts {
		if i == 3 {
			continue
		}
		if len(res.Vectors[i]) != 8 {
			t.Fatalf("vector %d has %d dims", i, len(res.Vectors[i]))
		}
		if got := res.Vectors[i][0]; got != float32(len([]rune(text))) {
			// len(text) in bytes vs runes: the server uses len(body.Input[i]) in bytes.
			want := float32(len(text))
			if got != want {
				t.Fatalf("vector %d first component = %v, want %v (ordering/round-trip broken)", i, got, want)
			}
		}
	}
	if res.Usage.PromptTokens != 10 || res.Usage.TotalTokens != 10 {
		t.Fatalf("usage should sum both batches: %+v", res.Usage)
	}
	if res.Provider != "openai" || res.Model != "embed-model" {
		t.Fatalf("result identity = %s/%s", res.Provider, res.Model)
	}
}

func TestOpenAIEmbedErrorsAndEmptyInput(t *testing.T) {
	// All-blank input never calls upstream.
	o := NewOpenAI(OpenAIOptions{BaseURL: "http://127.0.0.1:1", APIKey: "k", Model: "m", Timeout: time.Second})
	res, err := o.Embed(context.Background(), []string{"", "  "})
	if err != nil {
		t.Fatalf("empty input should not call upstream: %v", err)
	}
	if len(res.Vectors) != 2 || len(res.Vectors[0]) != 1536 {
		t.Fatalf("unexpected empty-input result: %d vectors, dims=%d", len(res.Vectors), len(res.Vectors[0]))
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "2")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"rate limit"}}`))
	}))
	defer srv.Close()
	o2 := NewOpenAI(OpenAIOptions{BaseURL: srv.URL, APIKey: "k", Model: "m", Timeout: 3 * time.Second})
	_, err = o2.Embed(context.Background(), []string{"text"})
	var pe *providers.Error
	if !errors.As(err, &pe) {
		t.Fatalf("err = %v, want *providers.Error", err)
	}
	if pe.StatusCode != 429 || !pe.Retryable || pe.RetryAfter != 2*time.Second || !errors.Is(err, providers.ErrUnavailable) {
		t.Fatalf("unexpected error: %+v", pe)
	}

	// A mismatch between returned data count and inputs is an error.
	srvBad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[],"usage":{"prompt_tokens":1}}`))
	}))
	defer srvBad.Close()
	o3 := NewOpenAI(OpenAIOptions{BaseURL: srvBad.URL, APIKey: "k", Model: "m", Timeout: 3 * time.Second})
	if _, err := o3.Embed(context.Background(), []string{"text"}); err == nil {
		t.Fatalf("count mismatch should fail")
	}
}
