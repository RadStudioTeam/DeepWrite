package memory

import (
	"context"
	"fmt"
	"sort"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo/internal/rutil"
)

// CreateAuditLog appends an audit entry. Metadata is normalised through JSON
// so it matches the Postgres jsonb round-trip. A missing space (or a non-empty
// user id that does not exist) yields domain.ErrNotFound.
func (s *Store) CreateAuditLog(ctx context.Context, entry *domain.AuditLog) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if entry == nil {
		return fmt.Errorf("memory: CreateAuditLog: nil entry")
	}
	rutil.FillNow(&entry.CreatedAt)
	meta, err := normMetadata(entry.Metadata)
	if err != nil {
		return err
	}
	entry.Metadata = meta
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.auditLogs {
		if a.ID == entry.ID {
			return domain.ErrConflict
		}
	}
	if _, ok := s.spaces[entry.SpaceID]; !ok {
		return domain.ErrNotFound
	}
	if entry.UserID != "" {
		if _, ok := s.users[entry.UserID]; !ok {
			return domain.ErrNotFound
		}
	}
	s.auditLogs = append(s.auditLogs, cloneAudit(entry))
	return nil
}

// ListAuditLogs returns a space's audit logs newest first (created_at desc, id
// asc), with UserEmail joined from users and total.
func (s *Store) ListAuditLogs(ctx context.Context, spaceID string, limit, offset int) ([]domain.AuditLog, int, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, 0, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	matched := make([]*domain.AuditLog, 0)
	for _, a := range s.auditLogs {
		if a.SpaceID == spaceID {
			matched = append(matched, a)
		}
	}
	sort.SliceStable(matched, func(i, j int) bool {
		if !matched[i].CreatedAt.Equal(matched[j].CreatedAt) {
			return matched[i].CreatedAt.After(matched[j].CreatedAt)
		}
		return matched[i].ID < matched[j].ID
	})
	total := len(matched)
	start, end := page(total, limit, offset)
	out := make([]domain.AuditLog, 0, end-start)
	for _, a := range matched[start:end] {
		c := *cloneAudit(a)
		if a.UserID != "" {
			if u, ok := s.users[a.UserID]; ok {
				c.UserEmail = u.Email
			}
		}
		out = append(out, c)
	}
	return out, total, nil
}
