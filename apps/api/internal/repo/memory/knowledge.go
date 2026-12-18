package memory

import (
	"context"
	"fmt"
	"math"
	"sort"

	"github.com/google/uuid"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo/internal/rutil"
)

func (s *Store) CreateKnowledgeBase(ctx context.Context, kb *domain.KnowledgeBase) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if kb == nil {
		return fmt.Errorf("memory: CreateKnowledgeBase: nil knowledge base")
	}
	rutil.FillNow(&kb.CreatedAt)
	if kb.UpdatedAt.IsZero() {
		kb.UpdatedAt = kb.CreatedAt
	} else {
		kb.UpdatedAt = kb.UpdatedAt.UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.knowledgeBases[kb.ID]; ok {
		return domain.ErrConflict
	}
	if _, ok := s.spaces[kb.SpaceID]; !ok {
		return domain.ErrNotFound
	}
	if kb.CreatedBy != "" {
		if _, ok := s.users[kb.CreatedBy]; !ok {
			return domain.ErrNotFound
		}
	}
	cp := cloneKB(kb)
	cp.SourceCount, cp.ChunkCount = 0, 0
	s.knowledgeBases[kb.ID] = cp
	return nil
}

func (s *Store) kbCountsLocked(kbID string) (sources, chunks int) {
	for _, src := range s.sources {
		if src.KBID == kbID {
			sources++
			chunks += len(s.chunks[src.ID])
		}
	}
	return sources, chunks
}

func (s *Store) GetKnowledgeBase(ctx context.Context, spaceID, id string) (*domain.KnowledgeBase, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	kb, ok := s.knowledgeBases[id]
	if !ok || kb.SpaceID != spaceID {
		return nil, domain.ErrNotFound
	}
	out := cloneKB(kb)
	out.SourceCount, out.ChunkCount = s.kbCountsLocked(id)
	return out, nil
}

// ListKnowledgeBases returns the space's KBs with source/chunk counts, newest
// created first (id as tie-break).
func (s *Store) ListKnowledgeBases(ctx context.Context, spaceID string) ([]domain.KnowledgeBase, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.KnowledgeBase, 0)
	for _, kb := range s.knowledgeBases {
		if kb.SpaceID != spaceID {
			continue
		}
		c := *kb
		c.SourceCount, c.ChunkCount = s.kbCountsLocked(kb.ID)
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// UpdateKnowledgeBase updates name, description and updated_at; CreatedBy and
// CreatedAt are immutable.
func (s *Store) UpdateKnowledgeBase(ctx context.Context, kb *domain.KnowledgeBase) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if kb == nil {
		return fmt.Errorf("memory: UpdateKnowledgeBase: nil knowledge base")
	}
	if kb.UpdatedAt.IsZero() {
		kb.UpdatedAt = now()
	} else {
		kb.UpdatedAt = kb.UpdatedAt.UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	existing, ok := s.knowledgeBases[kb.ID]
	if !ok || existing.SpaceID != kb.SpaceID {
		return domain.ErrNotFound
	}
	existing.Name = kb.Name
	existing.Description = kb.Description
	existing.UpdatedAt = kb.UpdatedAt
	return nil
}

// DeleteKnowledgeBase cascades to sources, chunks and embeddings.
func (s *Store) DeleteKnowledgeBase(ctx context.Context, spaceID, id string) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	kb, ok := s.knowledgeBases[id]
	if !ok || kb.SpaceID != spaceID {
		return domain.ErrNotFound
	}
	for srcID, src := range s.sources {
		if src.KBID == id {
			delete(s.chunks, srcID)
			delete(s.sources, srcID)
		}
	}
	delete(s.knowledgeBases, id)
	return nil
}

func (s *Store) CountKnowledgeBases(ctx context.Context, spaceID string) (int, error) {
	if err := ctxErr(ctx); err != nil {
		return 0, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := 0
	for _, kb := range s.knowledgeBases {
		if kb.SpaceID == spaceID {
			n++
		}
	}
	return n, nil
}

func (s *Store) CreateSource(ctx context.Context, source *domain.Source) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if source == nil {
		return fmt.Errorf("memory: CreateSource: nil source")
	}
	rutil.FillNow(&source.CreatedAt)
	if source.UpdatedAt.IsZero() {
		source.UpdatedAt = source.CreatedAt
	} else {
		source.UpdatedAt = source.UpdatedAt.UTC()
	}
	if source.Status == "" {
		source.Status = domain.SourcePending
	}
	if !validSourceType(source.Type) || !validSourceStatus(source.Status) {
		return domain.ErrConflict
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sources[source.ID]; ok {
		return domain.ErrConflict
	}
	kb, ok := s.knowledgeBases[source.KBID]
	if !ok || kb.SpaceID != source.SpaceID {
		return domain.ErrNotFound
	}
	cp := cloneSource(source)
	s.sources[source.ID] = cp
	return nil
}

func (s *Store) GetSource(ctx context.Context, spaceID, id string) (*domain.Source, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	src, ok := s.sources[id]
	if !ok || src.SpaceID != spaceID {
		return nil, domain.ErrNotFound
	}
	return cloneSource(src), nil
}

// ListSources returns a KB's sources newest first (created_at desc, id asc).
func (s *Store) ListSources(ctx context.Context, kbID string) ([]domain.Source, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.Source, 0)
	for _, src := range s.sources {
		if src.KBID == kbID {
			out = append(out, *cloneSource(src))
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (s *Store) CountSources(ctx context.Context, kbID string) (int, error) {
	if err := ctxErr(ctx); err != nil {
		return 0, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := 0
	for _, src := range s.sources {
		if src.KBID == kbID {
			n++
		}
	}
	return n, nil
}

// ListSourcesByStatus returns sources whose status is in statuses (all
// statuses when empty), oldest first for worker recovery. limit <= 0 means no
// limit.
func (s *Store) ListSourcesByStatus(ctx context.Context, statuses []string, limit int) ([]domain.Source, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	if len(statuses) > 0 {
		statuses = append([]string(nil), statuses...)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	want := make(map[string]struct{}, len(statuses))
	for _, st := range statuses {
		want[st] = struct{}{}
	}
	out := make([]domain.Source, 0)
	for _, src := range s.sources {
		if len(want) > 0 {
			if _, ok := want[src.Status]; !ok {
				continue
			}
		}
		out = append(out, *cloneSource(src))
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// UpdateSource updates title, uri, status, error, mime type, size, chunk count
// and updated_at for a source scoped to its space. KBID, SpaceID, Type and
// CreatedAt are immutable.
func (s *Store) UpdateSource(ctx context.Context, source *domain.Source) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if source == nil {
		return fmt.Errorf("memory: UpdateSource: nil source")
	}
	if source.UpdatedAt.IsZero() {
		source.UpdatedAt = now()
	} else {
		source.UpdatedAt = source.UpdatedAt.UTC()
	}
	if !validSourceStatus(source.Status) {
		return domain.ErrConflict
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	existing, ok := s.sources[source.ID]
	if !ok || existing.SpaceID != source.SpaceID {
		return domain.ErrNotFound
	}
	existing.Title = source.Title
	existing.URI = source.URI
	existing.Status = source.Status
	existing.Error = source.Error
	existing.MimeType = source.MimeType
	existing.SizeBytes = source.SizeBytes
	existing.ChunkCount = source.ChunkCount
	existing.UpdatedAt = source.UpdatedAt
	return nil
}

// DeleteSource removes a source and its chunks/embeddings, scoped to space.
func (s *Store) DeleteSource(ctx context.Context, spaceID, id string) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	src, ok := s.sources[id]
	if !ok || src.SpaceID != spaceID {
		return domain.ErrNotFound
	}
	delete(s.sources, id)
	delete(s.chunks, id)
	return nil
}

// ReplaceSourceChunks atomically replaces all chunks/embeddings of one source
// and touches the KB's updated_at. Chunk IDs are preserved; a missing id is
// assigned a fresh UUID. Chunk KBID/SourceID/SpaceID are forced to the
// parameters. Duplicate or already-used chunk ids yield domain.ErrConflict.
func (s *Store) ReplaceSourceChunks(ctx context.Context, spaceID, kbID, sourceID string, chunks []domain.Chunk) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	src, ok := s.sources[sourceID]
	if !ok || src.SpaceID != spaceID || src.KBID != kbID {
		return domain.ErrNotFound
	}
	kb, ok := s.knowledgeBases[kbID]
	if !ok || kb.SpaceID != spaceID {
		return domain.ErrNotFound
	}

	fresh := make(map[string]*domain.Chunk, len(chunks))
	for i := range chunks {
		ch := cloneChunk(&chunks[i])
		if ch.ID == "" {
			ch.ID = uuid.NewString()
		}
		if _, dup := fresh[ch.ID]; dup {
			return domain.ErrConflict
		}
		// IDs are globally unique: an id owned by a different source conflicts.
		for otherSource, otherChunks := range s.chunks {
			if otherSource == sourceID {
				continue
			}
			if _, used := otherChunks[ch.ID]; used {
				return domain.ErrConflict
			}
		}
		ch.SourceID = sourceID
		ch.KBID = kbID
		ch.SpaceID = spaceID
		ch.Score = 0
		ch.SourceTitle, ch.SourceType, ch.SourceURI = "", "", ""
		fresh[ch.ID] = ch
	}

	// Commit.
	s.chunks[sourceID] = fresh
	touch := now()
	if touch.After(kb.UpdatedAt) {
		kb.UpdatedAt = touch
	}
	return nil
}

func cosineSimilarity(a, b []float32) (float64, bool) {
	var dot, na, nb float64
	for i := range a {
		av := float64(a[i])
		bv := float64(b[i])
		dot += av * bv
		na += av * av
		nb += bv * bv
	}
	if na == 0 || nb == 0 || math.IsNaN(dot) || math.IsInf(dot, 0) {
		return 0, false
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb)), true
}

// SearchChunks returns the top-limit chunks by cosine similarity (score =
// 1 - cosine distance = cosine similarity) across the given KBs (all KBs in
// the space when kbIDs is empty), only from ready sources with an embedding of
// the same dimension as embedding. Embeddings are not returned.
func (s *Store) SearchChunks(ctx context.Context, spaceID string, kbIDs []string, embedding []float32, limit int) ([]domain.Chunk, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	out := make([]domain.Chunk, 0)
	if limit <= 0 || len(embedding) == 0 {
		return out, nil
	}
	query := make([]float32, len(embedding))
	copy(query, embedding)
	kbFilter := make(map[string]struct{}, len(kbIDs))
	for _, id := range kbIDs {
		kbFilter[id] = struct{}{}
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	type scored struct {
		chunk domain.Chunk
		score float64
	}
	matches := make([]scored, 0)
	for sourceID, chunkMap := range s.chunks {
		src, ok := s.sources[sourceID]
		if !ok || src.Status != domain.SourceReady || src.SpaceID != spaceID {
			continue
		}
		if len(kbFilter) > 0 {
			if _, ok := kbFilter[src.KBID]; !ok {
				continue
			}
		}
		for _, ch := range chunkMap {
			if ch.SpaceID != spaceID || len(ch.Embedding) != len(query) {
				continue
			}
			score, ok := cosineSimilarity(query, ch.Embedding)
			if !ok {
				continue
			}
			c := *ch
			c.Embedding = nil
			c.SourceTitle = src.Title
			c.SourceType = src.Type
			c.SourceURI = src.URI
			c.Score = score
			matches = append(matches, scored{chunk: c, score: score})
		}
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		return matches[i].chunk.ID < matches[j].chunk.ID
	})
	if len(matches) > limit {
		matches = matches[:limit]
	}
	for _, m := range matches {
		out = append(out, m.chunk)
	}
	return out, nil
}
