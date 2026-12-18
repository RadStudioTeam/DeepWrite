package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo/internal/rutil"
)

// CreateAuditLog appends an audit entry. Metadata nil/empty is stored as SQL
// NULL; otherwise it is marshalled to jsonb. A missing space (or a non-empty
// user id that does not exist) yields domain.ErrNotFound.
func (s *Store) CreateAuditLog(ctx context.Context, entry *domain.AuditLog) error {
	if entry == nil {
		return fmt.Errorf("postgres: CreateAuditLog: nil entry")
	}
	rutil.FillNow(&entry.CreatedAt)
	// Nil and empty metadata both mean SQL NULL, matching the memory store.
	var meta any
	if len(entry.Metadata) > 0 {
		var err error
		meta, err = jsonParamValue(entry.Metadata)
		if err != nil {
			return err
		}
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO audit_logs (id, space_id, user_id, action, resource_type, resource_id, metadata, ip, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		entry.ID, entry.SpaceID, nullableText(entry.UserID), entry.Action, entry.ResourceType,
		entry.ResourceID, meta, entry.IP, entry.CreatedAt)
	return mapErr(err)
}

// ListAuditLogs returns a space's audit logs newest first (created_at desc, id
// asc), with UserEmail joined from users and total.
func (s *Store) ListAuditLogs(ctx context.Context, spaceID string, limit, offset int) ([]domain.AuditLog, int, error) {
	total, err := s.count(ctx, `SELECT count(*) FROM audit_logs WHERE space_id = $1`, spaceID)
	if err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT a.id, a.space_id, COALESCE(a.user_id, ''), COALESCE(u.email, ''), a.action,
		       a.resource_type, a.resource_id, a.metadata, a.ip, a.created_at
		FROM audit_logs a
		LEFT JOIN users u ON u.id = a.user_id
		WHERE a.space_id = $1
		ORDER BY a.created_at DESC, a.id ASC
		LIMIT NULLIF($2::int, 0) OFFSET $3::int`,
		spaceID, clampLimit(limit), clampOffset(offset))
	if err != nil {
		return nil, 0, mapErr(err)
	}
	defer rows.Close()
	out := make([]domain.AuditLog, 0)
	for rows.Next() {
		var a domain.AuditLog
		var metaRaw []byte
		var created time.Time
		if err := rows.Scan(&a.ID, &a.SpaceID, &a.UserID, &a.UserEmail, &a.Action, &a.ResourceType,
			&a.ResourceID, &metaRaw, &a.IP, &created); err != nil {
			return nil, 0, mapErr(err)
		}
		if len(metaRaw) > 0 {
			var m map[string]any
			if err := json.Unmarshal(metaRaw, &m); err != nil {
				return nil, 0, fmt.Errorf("postgres: ListAuditLogs: decode metadata: %w", err)
			}
			a.Metadata = m
		}
		a.CreatedAt = utc(created)
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, mapErr(err)
	}
	return out, total, nil
}
