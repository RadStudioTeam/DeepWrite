// Package embed implements the embedding provider port: a deterministic local
// n-gram hashing embedder (no network, no cost) and an OpenAI-compatible
// /embeddings adapter. Adapters normalize failures into providers.Error.
package embed

import (
	"context"
	"hash/fnv"
	"math"
	"strings"
	"unicode"

	"deepwrite/api/internal/providers"
)

// DefaultHashDims is the vector size of the local hash embedder.
const DefaultHashDims = 384

// Hash is a zero-cost deterministic embedder. It hashes CJK unigrams/bigrams
// and Latin word + character n-grams into a fixed-size signed vector and
// L2-normalizes it. Lexically similar texts (shared characters/words) get a
// high cosine similarity, which makes local demo retrieval useful without any
// network dependency.
type Hash struct {
	model string
	dims  int
}

// NewHash builds the local embedder. dims <= 0 defaults to 384.
func NewHash(model string, dims int) *Hash {
	if model == "" {
		model = "hash-ngram-384"
	}
	if dims <= 0 {
		dims = DefaultHashDims
	}
	return &Hash{model: model, dims: dims}
}

func (h *Hash) Name() string    { return "hash" }
func (h *Hash) Model() string   { return h.model }
func (h *Hash) Dimensions() int { return h.dims }

// Embed returns one L2-normalized vector per input and an estimated token
// count. Empty inputs yield zero vectors.
func (h *Hash) Embed(ctx context.Context, texts []string) (*providers.EmbedResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	vecs := make([][]float32, len(texts))
	tokens := 0
	for i, text := range texts {
		vecs[i] = h.vector(text)
		tokens += estimateTokens(text)
	}
	return &providers.EmbedResult{
		Vectors:  vecs,
		Usage:    providers.Usage{PromptTokens: tokens, CompletionTokens: 0, TotalTokens: tokens},
		Provider: h.Name(),
		Model:    h.model,
	}, nil
}

// vector hashes a text into a normalized dense vector.
func (h *Hash) vector(text string) []float32 {
	vec := make([]float32, h.dims)
	add := func(feature string, weight float32) {
		if feature == "" {
			return
		}
		hash := fnv.New64a()
		hash.Write([]byte(feature))
		sum := hash.Sum64()
		idx := int(sum % uint64(h.dims))
		// Independent sign bit from the high bits.
		sign := float32(1)
		if sum&(1<<63) != 0 {
			sign = -1
		}
		vec[idx] += sign * weight
	}

	// Walk runes and split into CJK runs and alphanumeric (Latin/digit) words.
	runes := []rune(strings.ToLower(text))
	var cjk []rune
	var word []rune
	flushCJK := func() {
		if len(cjk) == 0 {
			return
		}
		for i, r := range cjk {
			add("c1:"+string(r), 0.35)
			if i+1 < len(cjk) {
				add("c2:"+string(cjk[i:i+2]), 1.0)
			}
		}
		// A trigram helps distinguish longer Chinese phrases.
		for i := 0; i+3 <= len(cjk); i++ {
			add("c3:"+string(cjk[i:i+3]), 0.4)
		}
		cjk = cjk[:0]
	}
	flushWord := func() {
		if len(word) == 0 {
			return
		}
		w := string(word)
		add("w:"+w, 1.4)
		if len(word) >= 3 {
			for i := 0; i+3 <= len(word); i++ {
				add("g:"+string(word[i:i+3]), 0.35)
			}
		}
		word = word[:0]
	}
	for _, r := range runes {
		switch {
		case unicode.Is(unicode.Han, r):
			flushWord()
			cjk = append(cjk, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			flushCJK()
			word = append(word, r)
		default:
			flushCJK()
			flushWord()
		}
	}
	flushCJK()
	flushWord()

	// L2 normalize.
	var norm float64
	for _, v := range vec {
		norm += float64(v) * float64(v)
	}
	if norm > 0 {
		inv := float32(1 / math.Sqrt(norm))
		for i := range vec {
			vec[i] *= inv
		}
	}
	return vec
}

// estimateTokens approximates embedding input tokens (CJK ≈ 1/char, other
// non-space ≈ 4 chars/token).
func estimateTokens(s string) int {
	cjk := 0
	other := 0
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Han, r), unicode.Is(unicode.Hiragana, r), unicode.Is(unicode.Katakana, r), unicode.Is(unicode.Hangul, r):
			cjk++
		case unicode.IsSpace(r):
		default:
			other++
		}
	}
	tokens := cjk + (other+3)/4
	if tokens == 0 && strings.TrimSpace(s) != "" {
		tokens = 1
	}
	return tokens
}

var _ providers.Embedder = (*Hash)(nil)
