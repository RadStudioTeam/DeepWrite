package postgres

import (
	"context"

	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo/internal/rutil"
)

// CreateDocumentWithVersion atomically inserts the document and its first
// version snapshot. Document.Version defaults to 1; version.DocumentID
// defaults to the document id and version.Version defaults to the document
// version.
func (s *Store) CreateDocumentWithVersion(ctx context.Context, doc *domain.Document, version *domain.DocumentVersion) error {
	if doc == nil {
		return fmt.Errorf("postgres: CreateDocumentWithVersion: nil document")
	}
	if doc.Version <= 0 {
		doc.Version = 1
	}
	contentJSON, err := jsonParam(doc.ContentJSON)
	if err != nil {
		return err
	}
	rutil.FillNow(&doc.CreatedAt)
	if doc.UpdatedAt.IsZero() {
		doc.UpdatedAt = doc.CreatedAt
	} else {
		doc.UpdatedAt = doc.UpdatedAt.UTC()
	}

	var verContentJSON any
	if version != nil {
		if version.DocumentID == "" {
			version.DocumentID = doc.ID
		}
		if version.DocumentID != doc.ID {
			return fmt.Errorf("postgres: CreateDocumentWithVersion: version document id %q does not match document id %q", version.DocumentID, doc.ID)
		}
		if version.Version <= 0 {
			version.Version = doc.Version
		}
		verContentJSON, err = jsonParam(version.ContentJSON)
		if err != nil {
			return err
		}
		rutil.FillNow(&version.CreatedAt)
	}

	return s.withTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO documents (id, space_id, title, content_md, content_tex, content_json, word_count, version, created_by, updated_by, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
			doc.ID, doc.SpaceID, doc.Title, doc.ContentMD, doc.ContentTex, contentJSON, doc.WordCount, doc.Version,
			nullableText(doc.CreatedBy), nullableText(doc.UpdatedBy), doc.CreatedAt, doc.UpdatedAt); err != nil {
			return mapErr(err)
		}
		if version != nil {
			if _, err := tx.Exec(ctx, `
				INSERT INTO document_versions (document_id, version, title, content_md, content_tex, content_json, word_count, label, created_by, created_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
				version.DocumentID, version.Version, version.Title, version.ContentMD, version.ContentTex, verContentJSON,
				version.WordCount, version.Label, nullableText(version.CreatedBy), version.CreatedAt); err != nil {
				return mapErr(err)
			}
		}
		return nil
	})
}

func (s *Store) GetDocument(ctx context.Context, spaceID, id string) (*domain.Document, error) {
	var d domain.Document
	var contentJSON []byte
	var created, updated time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT id, space_id, title, content_md, content_tex, content_json, word_count, version,
		       COALESCE(created_by, ''), COALESCE(updated_by, ''), created_at, updated_at
		FROM documents WHERE id = $1 AND space_id = $2`, id, spaceID).
		Scan(&d.ID, &d.SpaceID, &d.Title, &d.ContentMD, &d.ContentTex, &contentJSON, &d.WordCount, &d.Version,
			&d.CreatedBy, &d.UpdatedBy, &created, &updated)
	if err != nil {
		return nil, mapErr(err)
	}
	d.ContentJSON = rawBytes(contentJSON)
	d.CreatedAt = utc(created)
	d.UpdatedAt = utc(updated)
	return &d, nil
}

// ListDocuments searches title/content with a case-insensitive literal
// substring match (strpos, so % and _ are not wildcards), newest updated first.
// The excerpt is computed from the canonical content (LaTeX when present,
// legacy Markdown otherwise) with the same helper as the memory store.
func (s *Store) ListDocuments(ctx context.Context, spaceID, q string, limit, offset int) ([]domain.DocumentSummary, int, error) {
	const where = `space_id = $1 AND ($2 = '' OR strpos(lower(title), lower($2)) > 0 OR strpos(lower(content_md), lower($2)) > 0 OR strpos(lower(content_tex), lower($2)) > 0)`
	total, err := s.count(ctx, `SELECT count(*) FROM documents WHERE `+where, spaceID, q)
	if err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, title, content_md, content_tex, word_count, version, COALESCE(created_by, ''), updated_at, created_at
		FROM documents
		WHERE `+where+`
		ORDER BY updated_at DESC, id ASC
		LIMIT NULLIF($3::int, 0) OFFSET $4::int`,
		spaceID, q, clampLimit(limit), clampOffset(offset))
	if err != nil {
		return nil, 0, mapErr(err)
	}
	defer rows.Close()
	out := make([]domain.DocumentSummary, 0)
	for rows.Next() {
		var sum domain.DocumentSummary
		var contentMD, contentTex string
		var updated, created time.Time
		if err := rows.Scan(&sum.ID, &sum.Title, &contentMD, &contentTex, &sum.WordCount, &sum.Version, &sum.CreatedBy, &updated, &created); err != nil {
			return nil, 0, mapErr(err)
		}
		sum.Excerpt = rutil.DocumentExcerpt(contentTex, contentMD)
		sum.UpdatedAt = utc(updated)
		sum.CreatedAt = utc(created)
		out = append(out, sum)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, mapErr(err)
	}
	return out, total, nil
}

// UpdateDocument updates the document row and, when version is non-nil, inserts
// that snapshot in the same transaction, under a row lock on the document.
//
// Optimistic concurrency (identical to the memory store): a content update
// carrying a snapshot must advance the stored version by exactly one
// (doc.Version 0 means current+1) and the snapshot must carry the same version
// (snapshot.Version 0 defaults to it); otherwise domain.ErrConflict. A
// title-only update (version == nil) keeps its read version (0 means current)
// and a doc.Version below the stored version is a stale write → ErrConflict.
// The unique (document_id, version) key is a second line of defence: two
// concurrent content updates can never both succeed, and the loser's document
// update is rolled back with its transaction.
//
// CreatedBy/CreatedAt are immutable. A missing document (or one in another
// space) yields domain.ErrNotFound.
func (s *Store) UpdateDocument(ctx context.Context, doc *domain.Document, version *domain.DocumentVersion) error {
	if doc == nil {
		return fmt.Errorf("postgres: UpdateDocument: nil document")
	}
	contentJSON, err := jsonParam(doc.ContentJSON)
	if err != nil {
		return err
	}
	var verContentJSON any
	if version != nil {
		if version.DocumentID == "" {
			version.DocumentID = doc.ID
		}
		if version.DocumentID != doc.ID {
			return fmt.Errorf("postgres: UpdateDocument: version document id %q does not match document id %q", version.DocumentID, doc.ID)
		}
		verContentJSON, err = jsonParam(version.ContentJSON)
		if err != nil {
			return err
		}
	}

	return s.withTx(ctx, func(tx pgx.Tx) error {
		var current int
		err := tx.QueryRow(ctx,
			`SELECT version FROM documents WHERE id = $1 AND space_id = $2 FOR UPDATE`,
			doc.ID, doc.SpaceID).Scan(&current)
		if err != nil {
			return mapErr(err)
		}

		if version != nil {
			if doc.Version <= 0 {
				doc.Version = current + 1
			}
			if doc.Version != current+1 {
				return domain.ErrConflict
			}
			if version.Version <= 0 {
				version.Version = doc.Version
			}
			if version.Version != doc.Version {
				return domain.ErrConflict
			}
		} else {
			if doc.Version <= 0 {
				doc.Version = current
			}
			if doc.Version < current {
				return domain.ErrConflict
			}
		}

		// Fill timestamps only after validation so failed updates do not
		// mutate the caller's structs.
		if doc.UpdatedAt.IsZero() {
			doc.UpdatedAt = nowUTC()
		} else {
			doc.UpdatedAt = doc.UpdatedAt.UTC()
		}
		if version != nil {
			rutil.FillNow(&version.CreatedAt)
		}

		tag, err := tx.Exec(ctx, `
			UPDATE documents
			SET title = $3, content_md = $4, content_tex = $5, content_json = $6, word_count = $7,
			    version = $8, updated_by = $9, updated_at = $10
			WHERE id = $1 AND space_id = $2`,
			doc.ID, doc.SpaceID, doc.Title, doc.ContentMD, doc.ContentTex, contentJSON, doc.WordCount,
			doc.Version, nullableText(doc.UpdatedBy), doc.UpdatedAt)
		if err != nil {
			return mapErr(err)
		}
		if tag.RowsAffected() == 0 {
			return domain.ErrNotFound
		}
		if version != nil {
			if _, err := tx.Exec(ctx, `
				INSERT INTO document_versions (document_id, version, title, content_md, content_tex, content_json, word_count, label, created_by, created_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
				version.DocumentID, version.Version, version.Title, version.ContentMD, version.ContentTex, verContentJSON,
				version.WordCount, version.Label, nullableText(version.CreatedBy), version.CreatedAt); err != nil {
				return mapErr(err)
			}
		}
		return nil
	})
}

// DeleteDocument hard-deletes a document scoped to its space; versions and
// runs.document_id cascade/set null via foreign keys.
func (s *Store) DeleteDocument(ctx context.Context, spaceID, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM documents WHERE id = $1 AND space_id = $2`, id, spaceID)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (s *Store) CountDocuments(ctx context.Context, spaceID string) (int, error) {
	return s.count(ctx, `SELECT count(*) FROM documents WHERE space_id = $1`, spaceID)
}

// ListDocumentVersions returns version summaries newest first (version desc)
// with total. Unknown documents simply have no versions.
func (s *Store) ListDocumentVersions(ctx context.Context, documentID string, limit, offset int) ([]domain.DocumentVersionSummary, int, error) {
	total, err := s.count(ctx, `SELECT count(*) FROM document_versions WHERE document_id = $1`, documentID)
	if err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT document_id, version, title, label, word_count, COALESCE(created_by, ''), created_at
		FROM document_versions
		WHERE document_id = $1
		ORDER BY version DESC
		LIMIT NULLIF($2::int, 0) OFFSET $3::int`,
		documentID, clampLimit(limit), clampOffset(offset))
	if err != nil {
		return nil, 0, mapErr(err)
	}
	defer rows.Close()
	out := make([]domain.DocumentVersionSummary, 0)
	for rows.Next() {
		var v domain.DocumentVersionSummary
		var created time.Time
		if err := rows.Scan(&v.DocumentID, &v.Version, &v.Title, &v.Label, &v.WordCount, &v.CreatedBy, &created); err != nil {
			return nil, 0, mapErr(err)
		}
		v.CreatedAt = utc(created)
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, mapErr(err)
	}
	return out, total, nil
}

func (s *Store) GetDocumentVersion(ctx context.Context, documentID string, version int) (*domain.DocumentVersion, error) {
	var v domain.DocumentVersion
	var contentJSON []byte
	var created time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT document_id, version, title, content_md, content_tex, content_json, word_count, label,
		       COALESCE(created_by, ''), created_at
		FROM document_versions WHERE document_id = $1 AND version = $2`, documentID, version).
		Scan(&v.DocumentID, &v.Version, &v.Title, &v.ContentMD, &v.ContentTex, &contentJSON, &v.WordCount, &v.Label,
			&v.CreatedBy, &created)
	if err != nil {
		return nil, mapErr(err)
	}
	v.ContentJSON = rawBytes(contentJSON)
	v.CreatedAt = utc(created)
	return &v, nil
}
