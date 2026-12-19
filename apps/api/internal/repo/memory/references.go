package memory

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo/internal/rutil"
)

func cloneReferenceAuthor(a domain.ReferenceAuthor) domain.ReferenceAuthor { return a }

func cloneReferenceAuthors(in []domain.ReferenceAuthor) []domain.ReferenceAuthor {
	out := make([]domain.ReferenceAuthor, len(in))
	for i, a := range in {
		out[i] = cloneReferenceAuthor(a)
	}
	return out
}

func cloneReference(ref *domain.Reference) *domain.Reference {
	if ref == nil {
		return nil
	}
	c := *ref
	c.Authors = cloneReferenceAuthors(ref.Authors)
	c.Editors = cloneReferenceAuthors(ref.Editors)
	return &c
}

func referenceKeyIndexKey(spaceID, key string) string {
	return spaceID + "\x00" + strings.ToLower(strings.TrimSpace(key))
}

func (s *Store) findReferenceByKeyLocked(spaceID, key string) *domain.Reference {
	id, ok := s.referenceKeys[referenceKeyIndexKey(spaceID, key)]
	if !ok {
		return nil
	}
	ref, ok := s.references[id]
	if !ok || ref.SpaceID != spaceID {
		return nil
	}
	return ref
}

// CreateReference inserts a reference. Duplicate IDs or case-insensitive
// duplicate citation keys within the same space return domain.ErrConflict.
func (s *Store) CreateReference(ctx context.Context, ref *domain.Reference) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if ref == nil {
		return fmt.Errorf("memory: CreateReference: nil reference")
	}
	if !domain.ValidReferenceType(ref.Type) {
		return domain.ErrConflict
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.references[ref.ID]; ok {
		return domain.ErrConflict
	}
	if _, ok := s.spaces[ref.SpaceID]; !ok {
		return domain.ErrNotFound
	}
	if ref.CreatedBy != "" {
		if _, ok := s.users[ref.CreatedBy]; !ok {
			return domain.ErrNotFound
		}
	}
	if s.findReferenceByKeyLocked(ref.SpaceID, ref.Key) != nil {
		return domain.ErrConflict
	}
	rutil.FillNow(&ref.CreatedAt)
	if ref.UpdatedAt.IsZero() {
		ref.UpdatedAt = ref.CreatedAt
	} else {
		ref.UpdatedAt = ref.UpdatedAt.UTC()
	}
	stored := cloneReference(ref)
	if stored.Authors == nil {
		stored.Authors = []domain.ReferenceAuthor{}
	}
	if stored.Editors == nil {
		stored.Editors = []domain.ReferenceAuthor{}
	}
	s.references[stored.ID] = stored
	s.referenceKeys[referenceKeyIndexKey(stored.SpaceID, stored.Key)] = stored.ID
	return nil
}

// GetReference returns a reference scoped to its space.
func (s *Store) GetReference(ctx context.Context, spaceID, id string) (*domain.Reference, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	ref, ok := s.references[id]
	if !ok || ref.SpaceID != spaceID {
		return nil, domain.ErrNotFound
	}
	return cloneReference(ref), nil
}

// GetReferenceByKey returns a reference by case-insensitive citation key.
func (s *Store) GetReferenceByKey(ctx context.Context, spaceID, key string) (*domain.Reference, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	ref := s.findReferenceByKeyLocked(spaceID, key)
	if ref == nil {
		return nil, domain.ErrNotFound
	}
	return cloneReference(ref), nil
}

// referenceMatches reports whether ref matches the lower-cased search term.
func referenceMatches(ref *domain.Reference, needle string) bool {
	if needle == "" {
		return true
	}
	fields := []string{
		ref.Key, ref.Title, ref.Year, ref.ContainerTitle, ref.Publisher,
		ref.PublisherPlace, ref.Institution, ref.Volume, ref.Issue, ref.Pages,
		ref.DOI, ref.URL, ref.ISBN, ref.Note,
	}
	for _, a := range ref.Authors {
		fields = append(fields, a.Family, a.Given, a.Literal)
	}
	for _, e := range ref.Editors {
		fields = append(fields, e.Family, e.Given, e.Literal)
	}
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), needle) {
			return true
		}
	}
	return false
}

// ListReferences returns references in a space ordered by updated_at desc,
// id asc. q searches key, title, authors, venue and year (case-insensitive).
func (s *Store) ListReferences(ctx context.Context, spaceID, q string, limit, offset int) ([]domain.Reference, int, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, 0, err
	}
	needle := strings.ToLower(strings.TrimSpace(q))
	s.mu.RLock()
	matched := make([]*domain.Reference, 0)
	for _, ref := range s.references {
		if ref.SpaceID != spaceID {
			continue
		}
		if referenceMatches(ref, needle) {
			matched = append(matched, ref)
		}
	}
	out := make([]domain.Reference, 0, len(matched))
	for _, ref := range matched {
		out = append(out, *cloneReference(ref))
	}
	s.mu.RUnlock()

	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].ID < out[j].ID
	})
	total := len(out)
	start, end := page(total, limit, offset)
	return out[start:end], total, nil
}

// UpdateReference updates mutable fields. CreatedBy/CreatedAt/SpaceID/ID are
// immutable. A key collision with another reference returns ErrConflict.
func (s *Store) UpdateReference(ctx context.Context, ref *domain.Reference) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if ref == nil {
		return fmt.Errorf("memory: UpdateReference: nil reference")
	}
	if !domain.ValidReferenceType(ref.Type) {
		return domain.ErrConflict
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	existing, ok := s.references[ref.ID]
	if !ok || existing.SpaceID != ref.SpaceID {
		return domain.ErrNotFound
	}
	if other := s.findReferenceByKeyLocked(ref.SpaceID, ref.Key); other != nil && other.ID != ref.ID {
		return domain.ErrConflict
	}
	if ref.UpdatedAt.IsZero() {
		ref.UpdatedAt = now()
	} else {
		ref.UpdatedAt = ref.UpdatedAt.UTC()
	}
	oldKey := existing.Key
	delete(s.referenceKeys, referenceKeyIndexKey(existing.SpaceID, oldKey))
	updated := cloneReference(ref)
	updated.CreatedBy = existing.CreatedBy
	updated.CreatedAt = existing.CreatedAt
	if updated.Authors == nil {
		updated.Authors = []domain.ReferenceAuthor{}
	}
	if updated.Editors == nil {
		updated.Editors = []domain.ReferenceAuthor{}
	}
	s.references[updated.ID] = updated
	s.referenceKeys[referenceKeyIndexKey(updated.SpaceID, updated.Key)] = updated.ID
	return nil
}

// DeleteReference removes a reference scoped to its space.
func (s *Store) DeleteReference(ctx context.Context, spaceID, id string) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ref, ok := s.references[id]
	if !ok || ref.SpaceID != spaceID {
		return domain.ErrNotFound
	}
	delete(s.references, id)
	delete(s.referenceKeys, referenceKeyIndexKey(spaceID, ref.Key))
	return nil
}

var _ = sort.SliceStable
