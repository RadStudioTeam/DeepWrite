package rag

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/infra/cache"
	"deepwrite/api/internal/providers"
	"deepwrite/api/internal/providers/embed"
	"deepwrite/api/internal/repo"
	"deepwrite/api/internal/repo/memory"
)

// countingEmbedder wraps the hash embedder to observe how often query
// embeddings hit the upstream (i.e. miss the 10-minute cache).
type countingEmbedder struct {
	inner providers.Embedder
	mu    sync.Mutex
	calls int
}

func (c *countingEmbedder) Name() string    { return c.inner.Name() }
func (c *countingEmbedder) Model() string   { return c.inner.Model() }
func (c *countingEmbedder) Dimensions() int { return c.inner.Dimensions() }
func (c *countingEmbedder) Embed(ctx context.Context, texts []string) (*providers.EmbedResult, error) {
	c.mu.Lock()
	c.calls++
	c.mu.Unlock()
	return c.inner.Embed(ctx, texts)
}
func (c *countingEmbedder) Calls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

type ragFixture struct {
	t        *testing.T
	store    *memory.Store
	cache    cache.Cache
	embedder *countingEmbedder
	svc      *Service
	spaceID  string
	userID   string
	kb1, kb2 string
}

func newRAGFixture(t *testing.T) *ragFixture {
	t.Helper()
	ctx := context.Background()
	store := memory.New()
	c := cache.NewMemory()
	now := time.Now().UTC()
	user := &domain.User{ID: uuid.NewString(), Email: "rag@example.com", Name: "RAG", CreatedAt: now}
	space := &domain.Space{ID: uuid.NewString(), Name: "空间", Kind: domain.SpaceKindPersonal, Plan: domain.PlanFree, CreatedBy: user.ID, CreatedAt: now}
	if err := store.CreateUserWithSpace(ctx, user, space, &domain.Membership{SpaceID: space.ID, UserID: user.ID, Role: domain.RoleOwner, CreatedAt: now}); err != nil {
		t.Fatalf("create user/space: %v", err)
	}
	f := &ragFixture{t: t, store: store, cache: c, embedder: &countingEmbedder{inner: embed.NewHash("hash-ngram-384", 384)}, spaceID: space.ID, userID: user.ID}
	f.svc = New(Options{Store: store, Cache: c, Embedder: f.embedder})
	f.kb1 = f.makeKB("注意力研究", "note", "注意力机制", 8, "注意力机制是 Transformer 的核心组件，通过查询、键和值计算权重")
	f.kb2 = f.makeKB("机器学习研究", "url", "机器学习", 8, "机器学习是人工智能的重要分支，研究如何从数据中学习规律")
	return f
}

// makeKB creates a KB with one ready source holding count chunks. For a URL
// source the chunks carry the URL; note sources have no URL.
func (f *ragFixture) makeKB(name, sourceType, topic string, count int, base string) string {
	f.t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	kb := &domain.KnowledgeBase{ID: uuid.NewString(), SpaceID: f.spaceID, Name: name, CreatedBy: f.userID, CreatedAt: now, UpdatedAt: now}
	if err := f.store.CreateKnowledgeBase(ctx, kb); err != nil {
		f.t.Fatalf("create KB: %v", err)
	}
	srcID := uuid.NewString()
	uri := ""
	if sourceType == domain.SourceTypeURL {
		uri = "https://example.com/" + name
	}
	src := &domain.Source{ID: srcID, KBID: kb.ID, SpaceID: f.spaceID, Type: sourceType, Title: name + " 来源", URI: uri, Status: domain.SourceReady, ChunkCount: count, CreatedAt: now, UpdatedAt: now}
	if err := f.store.CreateSource(ctx, src); err != nil {
		f.t.Fatalf("create source: %v", err)
	}
	texts := make([]string, count)
	for i := range texts {
		texts[i] = fmt.Sprintf("%s 第%d段：%s。", topic, i+1, base)
	}
	embRes, err := f.embedder.inner.Embed(ctx, texts)
	if err != nil {
		f.t.Fatalf("embed chunks: %v", err)
	}
	chunks := make([]domain.Chunk, count)
	for i := range chunks {
		chunks[i] = domain.Chunk{ID: uuid.NewString(), KBID: kb.ID, SourceID: srcID, SpaceID: f.spaceID, Ordinal: i, Content: texts[i], TokenCount: 20, Embedding: embRes.Vectors[i]}
	}
	if err := f.store.ReplaceSourceChunks(ctx, f.spaceID, kb.ID, srcID, chunks); err != nil {
		f.t.Fatalf("replace chunks: %v", err)
	}
	return kb.ID
}

func TestRetrieveCacheAndQueryEmbeddingCache(t *testing.T) {
	f := newRAGFixture(t)
	ctx := context.Background()
	q := "注意力机制"
	chunks, hit, err := f.svc.Retrieve(ctx, f.spaceID, []string{f.kb1}, q, 3, 3)
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	if hit {
		t.Fatalf("first retrieval must be a cache miss")
	}
	if len(chunks) != 3 {
		t.Fatalf("chunks = %d, want 3 (topK)", len(chunks))
	}
	for i, c := range chunks {
		if c.ChunkID == "" || c.SourceID == "" || c.SourceTitle != "注意力研究 来源" || c.Content == "" || c.Score <= 0 || c.Ordinal < 0 || c.Ordinal > 7 {
			t.Errorf("chunk %d has unexpected fields: %+v", i, c)
		}
		if c.URL != "" {
			t.Errorf("note source chunk must not carry a URL: %+v", c)
		}
		if i > 0 && chunks[i-1].Score < c.Score {
			t.Errorf("chunks not sorted by descending score: %f < %f", chunks[i-1].Score, c.Score)
		}
	}
	if f.embedder.Calls() != 1 {
		t.Fatalf("embed calls = %d, want 1 (query embedding)", f.embedder.Calls())
	}
	// Query embedding cache key exists and is scoped by provider/model/dims/hash.
	norm := NormalizeQuery(q)
	if _, ok, _ := f.cache.Get(ctx, QueryEmbeddingKey(f.embedder, norm)); !ok {
		t.Fatalf("query embedding cache entry missing")
	}
	if key := QueryEmbeddingKey(f.embedder, norm); key != QueryEmbeddingKey(f.embedder, NormalizeQuery("  注意力机制  ")) {
		t.Errorf("query embedding key should use the normalized query")
	}

	// Same retrieval hits the RAG cache and skips the embedder entirely.
	chunks2, hit2, err := f.svc.Retrieve(ctx, f.spaceID, []string{f.kb1}, q, 3, 3)
	if err != nil || !hit2 {
		t.Fatalf("second retrieval: hit=%v err=%v", hit2, err)
	}
	if len(chunks2) != len(chunks) || chunks2[0].ChunkID != chunks[0].ChunkID || chunks2[0].Score != chunks[0].Score {
		t.Fatalf("cached chunks differ from original")
	}
	if f.embedder.Calls() != 1 {
		t.Fatalf("embed calls = %d after RAG hit, want 1", f.embedder.Calls())
	}

	// Different top_k -> RAG miss, but the query embedding is still cached.
	chunks3, hit3, err := f.svc.Retrieve(ctx, f.spaceID, []string{f.kb1}, q, 2, 2)
	if err != nil || hit3 {
		t.Fatalf("different topK should miss RAG cache: hit=%v err=%v", hit3, err)
	}
	if len(chunks3) != 2 {
		t.Fatalf("topK=2 returned %d chunks", len(chunks3))
	}
	if f.embedder.Calls() != 1 {
		t.Fatalf("embed calls = %d after changing topK, want 1 (query embedding cached)", f.embedder.Calls())
	}

	// Whitespace/case-equivalent normalized queries share the RAG cache key.
	if _, hit, _ := f.svc.Retrieve(ctx, f.spaceID, []string{f.kb1}, "  注意力机制  ", 3, 3); !hit {
		t.Errorf("normalized query should hit the RAG cache")
	}

	// Invalidate drops RAG entries but keeps query embeddings.
	f.svc.Invalidate(ctx, f.spaceID)
	if _, ok, _ := f.cache.Get(ctx, RAGCacheKey(f.spaceID, []string{f.kb1}, 3, 3, norm)); ok {
		t.Errorf("RAG cache entry survived Invalidate")
	}
	if _, ok, _ := f.cache.Get(ctx, QueryEmbeddingKey(f.embedder, norm)); !ok {
		t.Errorf("query embedding cache should not be removed by RAG invalidation")
	}
	_, hit4, err := f.svc.Retrieve(ctx, f.spaceID, []string{f.kb1}, q, 3, 3)
	if err != nil || hit4 {
		t.Fatalf("retrieval after Invalidate should miss: hit=%v err=%v", hit4, err)
	}
	if f.embedder.Calls() != 1 {
		t.Errorf("embed calls = %d after invalidation, want 1", f.embedder.Calls())
	}
}

func TestRetrieveMultiKBDedupeCapAndURLCitations(t *testing.T) {
	f := newRAGFixture(t)
	ctx := context.Background()
	// Two KBs, 6 chunks per KB, maxTotal 20 -> 12 unique chunks.
	chunks, hit, err := f.svc.Retrieve(ctx, f.spaceID, []string{f.kb1, f.kb2}, "注意力机制 机器学习", 6, 20)
	if err != nil || hit {
		t.Fatalf("Retrieve: hit=%v err=%v", hit, err)
	}
	if len(chunks) != 12 {
		t.Fatalf("merged chunks = %d, want 12 (6 per KB)", len(chunks))
	}
	seen := map[string]bool{}
	for i, c := range chunks {
		if seen[c.ChunkID] {
			t.Fatalf("duplicate chunk %s", c.ChunkID)
		}
		seen[c.ChunkID] = true
		if i > 0 && chunks[i-1].Score < c.Score {
			t.Fatalf("merged chunks not sorted desc")
		}
	}
	// The URL-sourced KB's chunks carry a URL; note chunks never do.
	urlCount := 0
	for _, c := range chunks {
		if c.URL != "" {
			urlCount++
			if c.URL != "https://example.com/机器学习研究" {
				t.Errorf("unexpected citation URL %q", c.URL)
			}
		}
	}
	if urlCount == 0 || urlCount > 6 {
		t.Fatalf("url chunk count = %d, want 1..6", urlCount)
	}
	// maxTotal caps the merged set at 10.
	capped, _, err := f.svc.Retrieve(ctx, f.spaceID, []string{f.kb1, f.kb2}, "注意力机制 机器学习", 6, 10)
	if err != nil || len(capped) != 10 {
		t.Fatalf("capped retrieve: len=%d err=%v", len(capped), err)
	}
	// The KB set is order-independent for the cache key.
	_, hitOrder, err := f.svc.Retrieve(ctx, f.spaceID, []string{f.kb2, f.kb1}, "注意力机制 机器学习", 6, 20)
	if err != nil || !hitOrder {
		t.Fatalf("reversed KB order should hit the cache: hit=%v err=%v", hitOrder, err)
	}
	// A single KB with topK 20 returns all 8 of its chunks.
	one, _, err := f.svc.Retrieve(ctx, f.spaceID, []string{f.kb1}, "注意力机制", 20, 20)
	if err != nil || len(one) != 8 {
		t.Fatalf("single KB topK=20: len=%d err=%v", len(one), err)
	}
}

func TestRetrieveDegenerateInputs(t *testing.T) {
	f := newRAGFixture(t)
	ctx := context.Background()
	if chunks, hit, err := f.svc.Retrieve(ctx, f.spaceID, nil, "q", 6, 10); err != nil || hit || len(chunks) != 0 {
		t.Fatalf("no KBs: chunks=%d hit=%v err=%v", len(chunks), hit, err)
	}
	if chunks, _, err := f.svc.Retrieve(ctx, f.spaceID, []string{f.kb1}, "   ", 6, 10); err != nil || len(chunks) != 0 {
		t.Fatalf("blank query: chunks=%d err=%v", len(chunks), err)
	}
	if f.embedder.Calls() != 0 {
		t.Fatalf("degenerate inputs should not embed: calls=%d", f.embedder.Calls())
	}
	// KB with no chunks (empty KB) -> empty result, no error.
	ctx2 := context.Background()
	now := time.Now().UTC()
	emptyKB := &domain.KnowledgeBase{ID: uuid.NewString(), SpaceID: f.spaceID, Name: "空库", CreatedBy: f.userID, CreatedAt: now, UpdatedAt: now}
	if err := f.store.CreateKnowledgeBase(ctx2, emptyKB); err != nil {
		t.Fatalf("create empty KB: %v", err)
	}
	chunks, _, err := f.svc.Retrieve(ctx2, f.spaceID, []string{emptyKB.ID}, "注意力机制", 6, 10)
	if err != nil || len(chunks) != 0 {
		t.Fatalf("empty KB retrieve: len=%d err=%v", len(chunks), err)
	}
	// Another space sees nothing (space isolation via store).
	otherSpace := uuid.NewString()
	chunks, _, err = f.svc.Retrieve(ctx, otherSpace, []string{f.kb1}, "注意力机制", 6, 10)
	if err != nil || len(chunks) != 0 {
		t.Fatalf("cross-space retrieve leaked chunks: len=%d err=%v", len(chunks), err)
	}
}

func TestRAGCacheKeyShape(t *testing.T) {
	// The cache key must include space, the sorted KB set, top_k, the total cap
	// and the normalized query hash; it must start with the invalidation prefix.
	base := RAGCacheKey("space-1", []string{"b", "a"}, 6, 10, "query")
	reordered := RAGCacheKey("space-1", []string{"a", "b"}, 6, 10, "query")
	if base != reordered {
		t.Errorf("KB order changed the cache key")
	}
	if got := RAGCacheKey("space-2", []string{"a", "b"}, 6, 10, "query"); got == base {
		t.Errorf("space is not part of the cache key")
	}
	if got := RAGCacheKey("space-1", []string{"a", "b"}, 5, 10, "query"); got == base {
		t.Errorf("top_k is not part of the cache key")
	}
	if got := RAGCacheKey("space-1", []string{"a", "b"}, 6, 9, "query"); got == base {
		t.Errorf("total cap is not part of the cache key")
	}
	if got := RAGCacheKey("space-1", []string{"a", "b"}, 6, 10, "other"); got == base {
		t.Errorf("query is not part of the cache key")
	}
	if want := "rag:space-1:"; len(base) <= len(want) || base[:len(want)] != want {
		t.Errorf("cache key %q does not carry the invalidation prefix %q", base, want)
	}
	k1 := QueryEmbeddingKey(embed.NewHash("m1", 384), "q")
	k2 := QueryEmbeddingKey(embed.NewHash("m2", 384), "q")
	if k1 == k2 {
		t.Errorf("query embedding key must include the model")
	}
	if QueryEmbeddingKey(embed.NewHash("m1", 128), "q") == k1 {
		t.Errorf("query embedding key must include dimensions")
	}
	if got := QueryEmbeddingKey(embed.NewHash("m1", 384), "  q  "); got != k1 {
		// Keys are built from an already-normalized query; verify callers
		// normalize by checking NormalizeQuery.
		t.Logf("unnormalized key differs as expected: %q vs %q", got, k1)
	}
}

var _ repo.Store = (*memory.Store)(nil)
