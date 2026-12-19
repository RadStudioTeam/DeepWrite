package memory

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo/internal/rutil"
)

// CreateDocumentWithVersion atomically inserts the document and its first
// version snapshot. Document.Version defaults to 1; the version's DocumentID
// defaults to the document id and its Version defaults to Document.Version.
func (s *Store) CreateDocumentWithVersion(ctx context.Context, doc *domain.Document, version *domain.DocumentVersion) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if doc == nil {
		return fmt.Errorf("memory: CreateDocumentWithVersion: nil document")
	}
	if doc.Version <= 0 {
		doc.Version = 1
	}
	contentJSON, err := normRaw(doc.ContentJSON)
	if err != nil {
		return err
	}
	if doc.CreatedAt.IsZero() {
		doc.CreatedAt = now()
	} else {
		doc.CreatedAt = doc.CreatedAt.UTC()
	}
	if doc.UpdatedAt.IsZero() {
		doc.UpdatedAt = doc.CreatedAt
	} else {
		doc.UpdatedAt = doc.UpdatedAt.UTC()
	}
	var ver *domain.DocumentVersion
	if version != nil {
		if version.DocumentID == "" {
			version.DocumentID = doc.ID
		}
		if version.DocumentID != doc.ID {
			return fmt.Errorf("memory: CreateDocumentWithVersion: version document id %q does not match document id %q", version.DocumentID, doc.ID)
		}
		if version.Version <= 0 {
			version.Version = doc.Version
		}
		ver = cloneVersion(version)
		ver.ContentJSON = cloneRaw(version.ContentJSON)
		if ver.CreatedAt.IsZero() {
			ver.CreatedAt = now()
		} else {
			ver.CreatedAt = ver.CreatedAt.UTC()
		}
		version.CreatedAt = ver.CreatedAt
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.documents[doc.ID]; ok {
		return domain.ErrConflict
	}
	if ver != nil {
		if existing := s.versions[doc.ID]; existing != nil {
			if _, ok := existing[ver.Version]; ok {
				return domain.ErrConflict
			}
		}
	}
	if _, ok := s.spaces[doc.SpaceID]; !ok {
		return domain.ErrNotFound
	}
	if doc.CreatedBy != "" {
		if _, ok := s.users[doc.CreatedBy]; !ok {
			return domain.ErrNotFound
		}
	}
	if doc.UpdatedBy != "" {
		if _, ok := s.users[doc.UpdatedBy]; !ok {
			return domain.ErrNotFound
		}
	}
	if ver != nil && ver.CreatedBy != "" {
		if _, ok := s.users[ver.CreatedBy]; !ok {
			return domain.ErrNotFound
		}
	}

	stored := cloneDocument(doc)
	stored.ContentJSON = contentJSON
	stored.SpaceID = doc.SpaceID
	s.documents[doc.ID] = stored
	if ver != nil {
		if s.versions[doc.ID] == nil {
			s.versions[doc.ID] = make(map[int]*domain.DocumentVersion)
		}
		s.versions[doc.ID][ver.Version] = ver
	}
	return nil
}

func (s *Store) GetDocument(ctx context.Context, spaceID, id string) (*domain.Document, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	d, ok := s.documents[id]
	if !ok || d.SpaceID != spaceID {
		return nil, domain.ErrNotFound
	}
	return cloneDocument(d), nil
}

// ListDocuments returns document summaries matching q in title or content
// (case-insensitive substring), newest updated first, with excerpt and total.
func (s *Store) ListDocuments(ctx context.Context, spaceID, q string, limit, offset int) ([]domain.DocumentSummary, int, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, 0, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	needle := strings.ToLower(q)
	matched := make([]*domain.Document, 0)
	for _, d := range s.documents {
		if d.SpaceID != spaceID {
			continue
		}
		if needle != "" &&
			!strings.Contains(strings.ToLower(d.Title), needle) &&
			!strings.Contains(strings.ToLower(d.ContentMD), needle) &&
			!strings.Contains(strings.ToLower(d.ContentTex), needle) {
			continue
		}
		matched = append(matched, d)
	}
	sort.SliceStable(matched, func(i, j int) bool {
		if !matched[i].UpdatedAt.Equal(matched[j].UpdatedAt) {
			return matched[i].UpdatedAt.After(matched[j].UpdatedAt)
		}
		return matched[i].ID < matched[j].ID
	})
	total := len(matched)
	start, end := page(total, limit, offset)
	out := make([]domain.DocumentSummary, 0, end-start)
	for _, d := range matched[start:end] {
		out = append(out, documentSummary(d))
	}
	return out, total, nil
}

func documentSummary(d *domain.Document) domain.DocumentSummary {
	return domain.DocumentSummary{
		ID:        d.ID,
		Title:     d.Title,
		Excerpt:   rutil.DocumentExcerpt(d.ContentTex, d.ContentMD),
		WordCount: d.WordCount,
		Version:   d.Version,
		CreatedBy: d.CreatedBy,
		UpdatedAt: d.UpdatedAt,
		CreatedAt: d.CreatedAt,
	}
}

// UpdateDocument updates the document row and, when version is non-nil,
// inserts that snapshot atomically.
//
// Optimistic concurrency: a content update carrying a snapshot must advance
// the stored version by exactly one (doc.Version 0 means "current+1") and the
// snapshot must carry the same version (snapshot.Version 0 defaults to
// doc.Version); otherwise domain.ErrConflict is returned. A title-only update
// (version == nil) keeps the version it was read at (0 means "current") and
// regresses nothing: a doc.Version below the stored version is a stale write
// and yields domain.ErrConflict. Both rules, plus the unique
// (document_id, version) key, mean two concurrent content updates can never
// both succeed.
//
// CreatedBy/CreatedAt are immutable. A missing document (or one in another
// space) yields domain.ErrNotFound. Timestamps are only filled on success.
func (s *Store) UpdateDocument(ctx context.Context, doc *domain.Document, version *domain.DocumentVersion) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if doc == nil {
		return fmt.Errorf("memory: UpdateDocument: nil document")
	}
	contentJSON, err := normRaw(doc.ContentJSON)
	if err != nil {
		return err
	}
	var ver *domain.DocumentVersion
	if version != nil {
		if version.DocumentID == "" {
			version.DocumentID = doc.ID
		}
		if version.DocumentID != doc.ID {
			return fmt.Errorf("memory: UpdateDocument: version document id %q does not match document id %q", version.DocumentID, doc.ID)
		}
		ver = cloneVersion(version)
		ver.ContentJSON = cloneRaw(version.ContentJSON)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	existing, ok := s.documents[doc.ID]
	if !ok || existing.SpaceID != doc.SpaceID {
		return domain.ErrNotFound
	}
	if ver != nil {
		if doc.Version <= 0 {
			doc.Version = existing.Version + 1
		}
		if doc.Version != existing.Version+1 {
			return domain.ErrConflict
		}
		if ver.Version <= 0 {
			ver.Version = doc.Version
		}
		if ver.Version != doc.Version {
			return domain.ErrConflict
		}
		if s.versions[doc.ID] != nil {
			if _, dup := s.versions[doc.ID][ver.Version]; dup {
				return domain.ErrConflict
			}
		}
	} else {
		if doc.Version <= 0 {
			doc.Version = existing.Version
		}
		if doc.Version < existing.Version {
			return domain.ErrConflict
		}
	}
	if ver != nil && ver.CreatedBy != "" {
		if _, ok := s.users[ver.CreatedBy]; !ok {
			return domain.ErrNotFound
		}
	}
	if doc.UpdatedBy != "" {
		if _, ok := s.users[doc.UpdatedBy]; !ok {
			return domain.ErrNotFound
		}
	}
	// Timestamps are filled only after validation so failed updates do not
	// mutate the caller's struct.
	if doc.UpdatedAt.IsZero() {
		doc.UpdatedAt = now()
	} else {
		doc.UpdatedAt = doc.UpdatedAt.UTC()
	}
	if ver != nil {
		if ver.CreatedAt.IsZero() {
			ver.CreatedAt = now()
		} else {
			ver.CreatedAt = ver.CreatedAt.UTC()
		}
		version.CreatedAt = ver.CreatedAt
		version.Version = ver.Version
	}

	updated := *existing
	updated.Title = doc.Title
	updated.ContentMD = doc.ContentMD
	updated.ContentTex = doc.ContentTex
	updated.ContentJSON = contentJSON
	updated.WordCount = doc.WordCount
	updated.Version = doc.Version
	updated.UpdatedBy = doc.UpdatedBy
	updated.UpdatedAt = doc.UpdatedAt
	s.documents[doc.ID] = &updated
	if ver != nil {
		if s.versions[doc.ID] == nil {
			s.versions[doc.ID] = make(map[int]*domain.DocumentVersion)
		}
		s.versions[doc.ID][ver.Version] = ver
	}
	return nil
}

// DeleteDocument hard-deletes a document scoped to its space; versions and
// runs' document links are cleaned up.
func (s *Store) DeleteDocument(ctx context.Context, spaceID, id string) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.documents[id]
	if !ok || d.SpaceID != spaceID {
		return domain.ErrNotFound
	}
	delete(s.documents, id)
	delete(s.versions, id)
	for _, r := range s.runs {
		if r.DocumentID == id {
			r.DocumentID = ""
		}
	}
	return nil
}

func (s *Store) CountDocuments(ctx context.Context, spaceID string) (int, error) {
	if err := ctxErr(ctx); err != nil {
		return 0, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := 0
	for _, d := range s.documents {
		if d.SpaceID == spaceID {
			n++
		}
	}
	return n, nil
}

// ListDocumentVersions returns version summaries newest first (version desc)
// with total. Unknown documents simply have no versions.
func (s *Store) ListDocumentVersions(ctx context.Context, documentID string, limit, offset int) ([]domain.DocumentVersionSummary, int, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, 0, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	versions := make([]*domain.DocumentVersion, 0, len(s.versions[documentID]))
	for _, v := range s.versions[documentID] {
		versions = append(versions, v)
	}
	sort.SliceStable(versions, func(i, j int) bool { return versions[i].Version > versions[j].Version })
	total := len(versions)
	start, end := page(total, limit, offset)
	out := make([]domain.DocumentVersionSummary, 0, end-start)
	for _, v := range versions[start:end] {
		out = append(out, domain.DocumentVersionSummary{
			DocumentID: v.DocumentID,
			Version:    v.Version,
			Title:      v.Title,
			Label:      v.Label,
			WordCount:  v.WordCount,
			CreatedBy:  v.CreatedBy,
			CreatedAt:  v.CreatedAt,
		})
	}
	return out, total, nil
}

func (s *Store) GetDocumentVersion(ctx context.Context, documentID string, version int) (*domain.DocumentVersion, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, ok := s.versions[documentID][version]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return cloneVersion(v), nil
}
