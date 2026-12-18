package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo/internal/rutil"
)

func (s *Store) CreateKnowledgeBase(ctx context.Context, kb *domain.KnowledgeBase) error {
	if kb == nil {
		return fmt.Errorf("postgres: CreateKnowledgeBase: nil knowledge base")
	}
	rutil.FillNow(&kb.CreatedAt)
	if kb.UpdatedAt.IsZero() {
		kb.UpdatedAt = kb.CreatedAt
	} else {
		kb.UpdatedAt = kb.UpdatedAt.UTC()
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO knowledge_bases (id, space_id, name, description, created_by, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		kb.ID, kb.SpaceID, kb.Name, kb.Description, nullableText(kb.CreatedBy), kb.CreatedAt, kb.UpdatedAt)
	return mapErr(err)
}

const kbSelect = `
	SELECT kb.id, kb.space_id, kb.name, kb.description, COALESCE(kb.created_by, ''),
	       kb.created_at, kb.updated_at,
	       (SELECT count(*) FROM kb_sources s WHERE s.kb_id = kb.id),
	       (SELECT count(*) FROM chunks c WHERE c.kb_id = kb.id)
	FROM knowledge_bases kb`

func scanKB(row pgx.Row) (*domain.KnowledgeBase, error) {
	var kb domain.KnowledgeBase
	var created, updated time.Time
	if err := row.Scan(&kb.ID, &kb.SpaceID, &kb.Name, &kb.Description, &kb.CreatedBy,
		&created, &updated, &kb.SourceCount, &kb.ChunkCount); err != nil {
		return nil, mapErr(err)
	}
	kb.CreatedAt = utc(created)
	kb.UpdatedAt = utc(updated)
	return &kb, nil
}

func (s *Store) GetKnowledgeBase(ctx context.Context, spaceID, id string) (*domain.KnowledgeBase, error) {
	return scanKB(s.pool.QueryRow(ctx, kbSelect+` WHERE kb.id = $1 AND kb.space_id = $2`, id, spaceID))
}

// ListKnowledgeBases returns the space's KBs with SourceCount/ChunkCount
// populated, newest created first (id tie-break).
func (s *Store) ListKnowledgeBases(ctx context.Context, spaceID string) ([]domain.KnowledgeBase, error) {
	rows, err := s.pool.Query(ctx, kbSelect+` WHERE kb.space_id = $1 ORDER BY kb.created_at DESC, kb.id ASC`, spaceID)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := make([]domain.KnowledgeBase, 0)
	for rows.Next() {
		kb, err := scanKB(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *kb)
	}
	if err := rows.Err(); err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}

// UpdateKnowledgeBase updates name, description and updated_at; CreatedBy and
// CreatedAt are immutable.
func (s *Store) UpdateKnowledgeBase(ctx context.Context, kb *domain.KnowledgeBase) error {
	if kb == nil {
		return fmt.Errorf("postgres: UpdateKnowledgeBase: nil knowledge base")
	}
	if kb.UpdatedAt.IsZero() {
		kb.UpdatedAt = nowUTC()
	} else {
		kb.UpdatedAt = kb.UpdatedAt.UTC()
	}
	tag, err := s.pool.Exec(ctx,
		`UPDATE knowledge_bases SET name = $3, description = $4, updated_at = $5 WHERE id = $1 AND space_id = $2`,
		kb.ID, kb.SpaceID, kb.Name, kb.Description, kb.UpdatedAt)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// DeleteKnowledgeBase cascades to kb_sources, chunks and embeddings via FKs.
func (s *Store) DeleteKnowledgeBase(ctx context.Context, spaceID, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM knowledge_bases WHERE id = $1 AND space_id = $2`, id, spaceID)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (s *Store) CountKnowledgeBases(ctx context.Context, spaceID string) (int, error) {
	return s.count(ctx, `SELECT count(*) FROM knowledge_bases WHERE space_id = $1`, spaceID)
}

func (s *Store) CreateSource(ctx context.Context, source *domain.Source) error {
	if source == nil {
		return fmt.Errorf("postgres: CreateSource: nil source")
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
	// INSERT ... SELECT only when the KB belongs to the source's space; zero
	// affected rows means the KB/space pair does not exist → ErrNotFound.
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO kb_sources (id, kb_id, space_id, type, title, uri, status, error, mime_type, size_bytes, chunk_count, created_at, updated_at)
		SELECT $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13
		WHERE EXISTS (SELECT 1 FROM knowledge_bases kb WHERE kb.id = $2 AND kb.space_id = $3)`,
		source.ID, source.KBID, source.SpaceID, source.Type, source.Title, source.URI, source.Status,
		source.Error, source.MimeType, source.SizeBytes, source.ChunkCount, source.CreatedAt, source.UpdatedAt)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

const sourceSelect = `
	SELECT id, kb_id, space_id, type, title, uri, status, error, mime_type, size_bytes, chunk_count, created_at, updated_at
	FROM kb_sources`

func scanSource(row pgx.Row) (*domain.Source, error) {
	var src domain.Source
	var created, updated time.Time
	if err := row.Scan(&src.ID, &src.KBID, &src.SpaceID, &src.Type, &src.Title, &src.URI, &src.Status,
		&src.Error, &src.MimeType, &src.SizeBytes, &src.ChunkCount, &created, &updated); err != nil {
		return nil, mapErr(err)
	}
	src.CreatedAt = utc(created)
	src.UpdatedAt = utc(updated)
	return &src, nil
}

func (s *Store) GetSource(ctx context.Context, spaceID, id string) (*domain.Source, error) {
	return scanSource(s.pool.QueryRow(ctx, sourceSelect+` WHERE id = $1 AND space_id = $2`, id, spaceID))
}

// ListSources returns a KB's kb_sources newest first (created_at desc, id asc).
func (s *Store) ListSources(ctx context.Context, kbID string) ([]domain.Source, error) {
	rows, err := s.pool.Query(ctx, sourceSelect+` WHERE kb_id = $1 ORDER BY created_at DESC, id ASC`, kbID)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := make([]domain.Source, 0)
	for rows.Next() {
		src, err := scanSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *src)
	}
	if err := rows.Err(); err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}

func (s *Store) CountSources(ctx context.Context, kbID string) (int, error) {
	return s.count(ctx, `SELECT count(*) FROM kb_sources WHERE kb_id = $1`, kbID)
}

// ListSourcesByStatus returns kb_sources whose status is in statuses (all
// statuses when empty), oldest first for worker recovery. limit <= 0 means no
// limit.
func (s *Store) ListSourcesByStatus(ctx context.Context, statuses []string, limit int) ([]domain.Source, error) {
	if statuses == nil {
		statuses = []string{}
	}
	rows, err := s.pool.Query(ctx, sourceSelect+`
		WHERE (cardinality($1::text[]) = 0 OR status = ANY($1::text[]))
		ORDER BY created_at ASC, id ASC
		LIMIT NULLIF($2::int, 0)`, statuses, clampLimit(limit))
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := make([]domain.Source, 0)
	for rows.Next() {
		src, err := scanSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *src)
	}
	if err := rows.Err(); err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}

// UpdateSource updates title, uri, status, error, mime type, size, chunk count
// and updated_at for a source scoped to its space. KBID, SpaceID, Type and
// CreatedAt are immutable.
func (s *Store) UpdateSource(ctx context.Context, source *domain.Source) error {
	if source == nil {
		return fmt.Errorf("postgres: UpdateSource: nil source")
	}
	if source.UpdatedAt.IsZero() {
		source.UpdatedAt = nowUTC()
	} else {
		source.UpdatedAt = source.UpdatedAt.UTC()
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE kb_sources
		SET title = $3, uri = $4, status = $5, error = $6, mime_type = $7, size_bytes = $8,
		    chunk_count = $9, updated_at = $10
		WHERE id = $1 AND space_id = $2`,
		source.ID, source.SpaceID, source.Title, source.URI, source.Status, source.Error,
		source.MimeType, source.SizeBytes, source.ChunkCount, source.UpdatedAt)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// DeleteSource removes a source scoped to its space; chunks and embeddings
// cascade via FKs.
func (s *Store) DeleteSource(ctx context.Context, spaceID, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM kb_sources WHERE id = $1 AND space_id = $2`, id, spaceID)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// ReplaceSourceChunks atomically replaces all chunks/embeddings of one source
// and touches its KB's updated_at. It locks the source row first so a
// concurrently deleted source yields domain.ErrNotFound and no orphan chunks.
// Chunk fields KBID/SourceID/SpaceID are forced to the parameters; an empty
// Chunk.ID is assigned a fresh UUID; duplicate or already-used chunk ids yield
// domain.ErrConflict and roll the whole replacement back.
func (s *Store) ReplaceSourceChunks(ctx context.Context, spaceID, kbID, sourceID string, chunks []domain.Chunk) error {
	return s.withTx(ctx, func(tx pgx.Tx) error {
		// Lock the source row, verifying it still belongs to (space, kb). A
		// concurrent delete waits for this lock and then cascades our committed
		// chunks; a missing/moved source yields ErrNotFound before any write.
		var lockedID string
		err := tx.QueryRow(ctx, `
			SELECT s.id FROM kb_sources s
			JOIN knowledge_bases kb ON kb.id = s.kb_id
			WHERE s.id = $1 AND s.kb_id = $2 AND s.space_id = $3 AND kb.space_id = $3
			FOR UPDATE OF s`, sourceID, kbID, spaceID).Scan(&lockedID)
		if err != nil {
			return mapErr(err)
		}

		if _, err := tx.Exec(ctx, `DELETE FROM chunks WHERE source_id = $1`, sourceID); err != nil {
			return mapErr(err)
		}
		for i := range chunks {
			ch := &chunks[i]
			chunkID := ch.ID
			if chunkID == "" {
				chunkID = uuid.NewString()
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO chunks (id, source_id, kb_id, space_id, ordinal, content, token_count)
				VALUES ($1, $2, $3, $4, $5, $6, $7)`,
				chunkID, sourceID, kbID, spaceID, ch.Ordinal, ch.Content, ch.TokenCount); err != nil {
				return mapErr(err)
			}
			if len(ch.Embedding) > 0 {
				if _, err := tx.Exec(ctx,
					`INSERT INTO embeddings (chunk_id, embedding) VALUES ($1, $2::vector)`,
					chunkID, vectorLiteral(ch.Embedding)); err != nil {
					return mapErr(err)
				}
			}
		}
		if _, err := tx.Exec(ctx,
			`UPDATE knowledge_bases SET updated_at = GREATEST(updated_at, $3) WHERE id = $1 AND space_id = $2`,
			kbID, spaceID, nowUTC()); err != nil {
			return mapErr(err)
		}
		return nil
	})
}

// SearchChunks returns the top-limit chunks by cosine similarity across the
// given KBs (all space KBs when kbIDs is empty), only from ready kb_sources with a
// vector whose dimension matches embedding. Cosine distance is `<=>`; score is
// 1 - distance (= cosine similarity, can be negative for opposite vectors),
// ordered best first with chunk id as tie-break. Zero-norm vectors are
// excluded on both backends. Embeddings are never returned.
func (s *Store) SearchChunks(ctx context.Context, spaceID string, kbIDs []string, embedding []float32, limit int) ([]domain.Chunk, error) {
	out := make([]domain.Chunk, 0)
	if limit <= 0 || len(embedding) == 0 {
		return out, nil
	}
	// A zero query vector has no defined cosine direction. Both stores treat it
	// as "no results" instead of returning NaN scores.
	var qnorm float64
	for _, f := range embedding {
		qnorm += float64(f) * float64(f)
	}
	if qnorm == 0 {
		return out, nil
	}
	if kbIDs == nil {
		kbIDs = []string{}
	}
	vec := vectorLiteral(embedding)
	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.kb_id, c.source_id, c.space_id, c.ordinal, c.content, c.token_count,
		       s.title, s.type, s.uri,
		       1 - (e.embedding <=> $2::vector) AS score
		FROM chunks c
		JOIN embeddings e ON e.chunk_id = c.id
		JOIN kb_sources s ON s.id = c.source_id
		WHERE c.space_id = $1
		  AND s.space_id = $1
		  AND s.status = 'ready'
		  AND (cardinality($3::text[]) = 0 OR c.kb_id = ANY($3::text[]))
		  AND vector_dims(e.embedding) = $4
		  AND vector_norm(e.embedding) > 0
		ORDER BY (e.embedding <=> $2::vector) ASC, c.id ASC
		LIMIT $5`, spaceID, vec, kbIDs, len(embedding), limit)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	for rows.Next() {
		var ch domain.Chunk
		var score float64
		if err := rows.Scan(&ch.ID, &ch.KBID, &ch.SourceID, &ch.SpaceID, &ch.Ordinal, &ch.Content,
			&ch.TokenCount, &ch.SourceTitle, &ch.SourceType, &ch.SourceURI, &score); err != nil {
			return nil, mapErr(err)
		}
		ch.Score = score
		ch.Embedding = nil
		out = append(out, ch)
	}
	if err := rows.Err(); err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}
