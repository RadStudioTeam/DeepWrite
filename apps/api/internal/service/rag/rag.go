// Package rag implements retrieval over knowledge-base chunks. It caches query
// embeddings for 10 minutes (keyed by provider+model+dims+query hash) and
// retrieved chunk lists for 5 minutes (keyed by space, KB set, top_k, query
// hash). Query embedding calls are not metered (documented simplification);
// ingestion embeddings are metered by the ingestion service.
package rag

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"strings"
	"time"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/infra/cache"
	"deepwrite/api/internal/providers"
	"deepwrite/api/internal/repo"
)

const (
	// PerKBTopK is the number of chunks retrieved from each selected KB.
	PerKBTopK = 6
	// MaxTotalChunks caps the merged RAG context injected into AI prompts.
	MaxTotalChunks = 10
	// QueryEmbedTTL is the query-embedding cache lifetime.
	QueryEmbedTTL = 10 * time.Minute
	// ResultTTL is the retrieved-chunk cache lifetime.
	ResultTTL = 5 * time.Minute

	queryEmbedPrefix = "qemb:"
	ragPrefix        = "rag:"
)

// Options configures the retrieval service.
type Options struct {
	Store    repo.Store
	Cache    cache.Cache
	Embedder providers.Embedder
	Logger   *slog.Logger
	// OnCache is called for every cache lookup (name: "retrieval" or
	// "query_embedding") so metrics can be recorded without coupling rag to
	// Prometheus.
	OnCache func(cacheName string, hit bool)
}

// Service performs cached k-NN retrieval for the AI endpoints and the KB test
// panel.
type Service struct {
	store    repo.Store
	cache    cache.Cache
	embedder providers.Embedder
	logger   *slog.Logger
	onCache  func(cacheName string, hit bool)
}

// New builds the retrieval service.
func New(opts Options) *Service {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{store: opts.Store, cache: opts.Cache, embedder: opts.Embedder, logger: logger, onCache: opts.OnCache}
}

// RAGCacheKey builds the cache key for a retrieval: space, sorted KB set,
// per-KB top_k, total cap and normalized query hash.
func RAGCacheKey(spaceID string, kbIDs []string, topK, maxTotal int, normalizedQuery string) string {
	kb := append([]string(nil), kbIDs...)
	sort.Strings(kb)
	h := sha256.New()
	h.Write([]byte(strings.Join(kb, ",")))
	h.Write([]byte("|"))
	h.Write([]byte(itoa(topK)))
	h.Write([]byte("|"))
	h.Write([]byte(itoa(maxTotal)))
	h.Write([]byte("|"))
	h.Write([]byte(normalizedQuery))
	return ragPrefix + spaceID + ":" + hex.EncodeToString(h.Sum(nil))
}

// QueryEmbeddingKey builds the query-embedding cache key. It includes the
// provider name, model and dimensions so switching providers never serves a
// stale vector.
func QueryEmbeddingKey(embedder providers.Embedder, normalizedQuery string) string {
	sum := sha256.Sum256([]byte(normalizedQuery))
	return queryEmbedPrefix + embedder.Name() + ":" + embedder.Model() + ":" + itoa(embedder.Dimensions()) + ":" + hex.EncodeToString(sum[:])
}

// NormalizeQuery trims and collapses whitespace for cache keys and searching.
func NormalizeQuery(q string) string {
	return strings.Join(strings.Fields(q), " ")
}

// Retrieve returns the best chunks for query across kbIDs, topK per KB, capped
// at maxTotal after dedupe. The bool reports whether the result came from the
// RAG cache. KB ownership/validity is the caller's responsibility.
func (s *Service) Retrieve(ctx context.Context, spaceID string, kbIDs []string, query string, topK, maxTotal int) ([]domain.RetrievedChunk, bool, error) {
	q := NormalizeQuery(query)
	if q == "" || len(kbIDs) == 0 {
		return []domain.RetrievedChunk{}, false, nil
	}
	if topK <= 0 {
		topK = PerKBTopK
	}
	if maxTotal <= 0 {
		maxTotal = MaxTotalChunks
	}
	// Dedupe and sort the KB set so cache keys are stable.
	seen := make(map[string]struct{}, len(kbIDs))
	kbs := make([]string, 0, len(kbIDs))
	for _, id := range kbIDs {
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		kbs = append(kbs, id)
	}
	if len(kbs) == 0 {
		return []domain.RetrievedChunk{}, false, nil
	}
	sort.Strings(kbs)

	// 1) RAG cache lookup.
	key := RAGCacheKey(spaceID, kbs, topK, maxTotal, q)
	if raw, ok, err := s.cache.Get(ctx, key); err == nil && ok {
		var cached []domain.RetrievedChunk
		if uerr := json.Unmarshal(raw, &cached); uerr == nil {
			if cached == nil {
				cached = []domain.RetrievedChunk{}
			}
			s.cacheEvent("retrieval", true)
			return cached, true, nil
		}
	} else if err != nil {
		s.logger.Warn("rag cache get failed", "error", err)
	}
	s.cacheEvent("retrieval", false)

	// 2) Query embedding (cached 10m, not metered).
	vector, err := s.queryEmbedding(ctx, q)
	if err != nil {
		return nil, false, err
	}
	if len(vector) == 0 {
		return []domain.RetrievedChunk{}, false, nil
	}

	// 3) Search each KB separately so the per-KB top_k is honored, then merge.
	merged := make([]domain.RetrievedChunk, 0, len(kbs)*topK)
	seenChunk := make(map[string]struct{}, len(kbs)*topK)
	for _, kbID := range kbs {
		chunks, serr := s.store.SearchChunks(ctx, spaceID, []string{kbID}, vector, topK)
		if serr != nil {
			return nil, false, serr
		}
		for _, ch := range chunks {
			if ch.ID == "" {
				continue
			}
			if _, dup := seenChunk[ch.ID]; dup {
				continue
			}
			seenChunk[ch.ID] = struct{}{}
			rc := domain.RetrievedChunk{
				ChunkID:     ch.ID,
				SourceID:    ch.SourceID,
				SourceTitle: ch.SourceTitle,
				Ordinal:     ch.Ordinal,
				Content:     ch.Content,
				Score:       ch.Score,
			}
			if ch.SourceType == domain.SourceTypeURL {
				rc.URL = ch.SourceURI
			}
			merged = append(merged, rc)
		}
	}
	sort.SliceStable(merged, func(i, j int) bool {
		if merged[i].Score != merged[j].Score {
			return merged[i].Score > merged[j].Score
		}
		if merged[i].SourceID != merged[j].SourceID {
			return merged[i].SourceID < merged[j].SourceID
		}
		return merged[i].ChunkID < merged[j].ChunkID
	})
	if len(merged) > maxTotal {
		merged = merged[:maxTotal]
	}

	// 4) Store in the RAG cache (best effort).
	if raw, merr := json.Marshal(merged); merr == nil {
		if serr := s.cache.Set(ctx, key, raw, ResultTTL); serr != nil {
			s.logger.Warn("rag cache set failed", "error", serr)
		}
	}
	return merged, false, nil
}

// queryEmbedding returns the embedding of a normalized query, using the
// 10-minute query-embedding cache when possible.
func (s *Service) queryEmbedding(ctx context.Context, normalizedQuery string) ([]float32, error) {
	if s.embedder == nil {
		return nil, errors.New("rag: no embedder configured")
	}
	key := QueryEmbeddingKey(s.embedder, normalizedQuery)
	if raw, ok, err := s.cache.Get(ctx, key); err == nil && ok {
		var vec []float32
		if uerr := json.Unmarshal(raw, &vec); uerr == nil && len(vec) > 0 {
			s.cacheEvent("query_embedding", true)
			return vec, nil
		}
	} else if err != nil {
		s.logger.Warn("query embedding cache get failed", "error", err)
	}
	s.cacheEvent("query_embedding", false)
	res, err := s.embedder.Embed(ctx, []string{normalizedQuery})
	if err != nil {
		return nil, err
	}
	if res == nil || len(res.Vectors) != 1 || len(res.Vectors[0]) == 0 {
		return nil, errors.New("rag: embedder returned no vector")
	}
	vec := res.Vectors[0]
	if raw, merr := json.Marshal(vec); merr == nil {
		if serr := s.cache.Set(ctx, key, raw, QueryEmbedTTL); serr != nil {
			s.logger.Warn("query embedding cache set failed", "error", serr)
		}
	}
	return vec, nil
}

func (s *Service) cacheEvent(name string, hit bool) {
	if s.onCache != nil {
		s.onCache(name, hit)
	}
}

// Invalidate drops all cached retrieval results for a space. It must be called
// whenever a KB or source changes (create/update/delete, ingestion terminal
// state). Query embeddings are keyed by model+text and remain valid.
func (s *Service) Invalidate(ctx context.Context, spaceID string) {
	if s.cache == nil || spaceID == "" {
		return
	}
	if err := s.cache.DeletePrefix(ctx, ragPrefix+spaceID+":"); err != nil {
		s.logger.Warn("rag cache invalidation failed", "error", err)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
