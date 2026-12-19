package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo/internal/rutil"
)

func encodeReferenceAuthors(in []domain.ReferenceAuthor) (string, error) {
	if in == nil {
		in = []domain.ReferenceAuthor{}
	}
	b, err := json.Marshal(in)
	if err != nil {
		return "", fmt.Errorf("postgres: encode reference authors: %w", err)
	}
	return string(b), nil
}

func decodeReferenceAuthors(raw []byte) []domain.ReferenceAuthor {
	out := make([]domain.ReferenceAuthor, 0)
	if len(raw) == 0 {
		return out
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return []domain.ReferenceAuthor{}
	}
	if out == nil {
		out = []domain.ReferenceAuthor{}
	}
	return out
}

const referenceColumns = `id, space_id, cite_key, type, title, authors, editors, year,
	container_title, publisher, publisher_place, institution, volume, issue, pages,
	edition, doi, url, isbn, note, COALESCE(created_by, ''), created_at, updated_at`

func scanReference(row interface{ Scan(...any) error }) (*domain.Reference, error) {
	var r domain.Reference
	var authorsRaw, editorsRaw []byte
	var created, updated time.Time
	if err := row.Scan(
		&r.ID, &r.SpaceID, &r.Key, &r.Type, &r.Title, &authorsRaw, &editorsRaw, &r.Year,
		&r.ContainerTitle, &r.Publisher, &r.PublisherPlace, &r.Institution, &r.Volume, &r.Issue, &r.Pages,
		&r.Edition, &r.DOI, &r.URL, &r.ISBN, &r.Note, &r.CreatedBy, &created, &updated,
	); err != nil {
		return nil, mapErr(err)
	}
	r.Authors = decodeReferenceAuthors(authorsRaw)
	r.Editors = decodeReferenceAuthors(editorsRaw)
	r.CreatedAt = utc(created)
	r.UpdatedAt = utc(updated)
	return &r, nil
}

// CreateReference inserts a reference. Duplicate keys (case-insensitive within
// a space) map to domain.ErrConflict via the unique index.
func (s *Store) CreateReference(ctx context.Context, ref *domain.Reference) error {
	if ref == nil {
		return fmt.Errorf("postgres: CreateReference: nil reference")
	}
	authors, err := encodeReferenceAuthors(ref.Authors)
	if err != nil {
		return err
	}
	editors, err := encodeReferenceAuthors(ref.Editors)
	if err != nil {
		return err
	}
	rutil.FillNow(&ref.CreatedAt)
	if ref.UpdatedAt.IsZero() {
		ref.UpdatedAt = ref.CreatedAt
	} else {
		ref.UpdatedAt = ref.UpdatedAt.UTC()
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO reference_items (id, space_id, cite_key, type, title, authors, editors, year,
			container_title, publisher, publisher_place, institution, volume, issue, pages,
			edition, doi, url, isbn, note, created_by, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23)`,
		ref.ID, ref.SpaceID, ref.Key, ref.Type, ref.Title, authors, editors, ref.Year,
		ref.ContainerTitle, ref.Publisher, ref.PublisherPlace, ref.Institution, ref.Volume, ref.Issue, ref.Pages,
		ref.Edition, ref.DOI, ref.URL, ref.ISBN, ref.Note, nullableText(ref.CreatedBy), ref.CreatedAt, ref.UpdatedAt)
	return mapErr(err)
}

func (s *Store) GetReference(ctx context.Context, spaceID, id string) (*domain.Reference, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+referenceColumns+` FROM reference_items WHERE id = $1 AND space_id = $2`, id, spaceID)
	return scanReference(row)
}

func (s *Store) GetReferenceByKey(ctx context.Context, spaceID, key string) (*domain.Reference, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+referenceColumns+` FROM reference_items WHERE space_id = $1 AND lower(cite_key) = lower($2)`, spaceID, key)
	return scanReference(row)
}

// ListReferences searches key/title/authors/venue/year with a case-insensitive
// literal substring match (strpos, so % and _ are not wildcards), newest
// updated first then id ascending. limit <= 0 means no limit.
func (s *Store) ListReferences(ctx context.Context, spaceID, q string, limit, offset int) ([]domain.Reference, int, error) {
	const where = `space_id = $1 AND ($2 = ''
		OR strpos(lower(cite_key), lower($2)) > 0
		OR strpos(lower(title), lower($2)) > 0
		OR strpos(lower(authors::text), lower($2)) > 0
		OR strpos(lower(editors::text), lower($2)) > 0
		OR strpos(lower(container_title), lower($2)) > 0
		OR strpos(lower(publisher), lower($2)) > 0
		OR strpos(lower(year), lower($2)) > 0)`
	total, err := s.count(ctx, `SELECT count(*) FROM reference_items WHERE `+where, spaceID, q)
	if err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+referenceColumns+`
		FROM reference_items
		WHERE `+where+`
		ORDER BY updated_at DESC, id ASC
		LIMIT NULLIF($3::int, 0) OFFSET $4::int`,
		spaceID, q, clampLimit(limit), clampOffset(offset))
	if err != nil {
		return nil, 0, mapErr(err)
	}
	defer rows.Close()
	out := make([]domain.Reference, 0)
	for rows.Next() {
		ref, err := scanReference(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *ref)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, mapErr(err)
	}
	return out, total, nil
}

// UpdateReference updates mutable fields. CreatedBy/CreatedAt/SpaceID/ID are
// immutable. A missing reference (or one in another space) returns
// domain.ErrNotFound; a duplicate citation key returns domain.ErrConflict.
func (s *Store) UpdateReference(ctx context.Context, ref *domain.Reference) error {
	if ref == nil {
		return fmt.Errorf("postgres: UpdateReference: nil reference")
	}
	authors, err := encodeReferenceAuthors(ref.Authors)
	if err != nil {
		return err
	}
	editors, err := encodeReferenceAuthors(ref.Editors)
	if err != nil {
		return err
	}
	if ref.UpdatedAt.IsZero() {
		ref.UpdatedAt = nowUTC()
	} else {
		ref.UpdatedAt = ref.UpdatedAt.UTC()
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE reference_items
		SET cite_key = $3, type = $4, title = $5, authors = $6, editors = $7, year = $8,
			container_title = $9, publisher = $10, publisher_place = $11, institution = $12,
			volume = $13, issue = $14, pages = $15, edition = $16, doi = $17, url = $18,
			isbn = $19, note = $20, updated_at = $21
		WHERE id = $1 AND space_id = $2`,
		ref.ID, ref.SpaceID, ref.Key, ref.Type, ref.Title, authors, editors, ref.Year,
		ref.ContainerTitle, ref.Publisher, ref.PublisherPlace, ref.Institution,
		ref.Volume, ref.Issue, ref.Pages, ref.Edition, ref.DOI, ref.URL,
		ref.ISBN, ref.Note, ref.UpdatedAt)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (s *Store) DeleteReference(ctx context.Context, spaceID, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM reference_items WHERE id = $1 AND space_id = $2`, id, spaceID)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}
