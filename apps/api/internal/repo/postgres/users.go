package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo/internal/rutil"
)

// ---------------------------------------------------------------------------
// users
// ---------------------------------------------------------------------------

func (s *Store) CreateUser(ctx context.Context, user *domain.User) error {
	if user == nil {
		return fmt.Errorf("postgres: CreateUser: nil user")
	}
	rutil.FillNow(&user.CreatedAt)
	_, err := s.pool.Exec(ctx,
		`INSERT INTO users (id, email, name, created_at) VALUES ($1, $2, $3, $4)`,
		user.ID, user.Email, user.Name, user.CreatedAt)
	return mapErr(err)
}

func scanUser(row pgx.Row) (*domain.User, error) {
	var u domain.User
	var created time.Time
	if err := row.Scan(&u.ID, &u.Email, &u.Name, &created); err != nil {
		return nil, mapErr(err)
	}
	u.CreatedAt = utc(created)
	return &u, nil
}

func (s *Store) GetUserByID(ctx context.Context, id string) (*domain.User, error) {
	row := s.pool.QueryRow(ctx, `SELECT id, email, name, created_at FROM users WHERE id = $1`, id)
	return scanUser(row)
}

func (s *Store) GetUserByEmail(ctx context.Context, email string) (*domain.User, error) {
	row := s.pool.QueryRow(ctx,
		`SELECT id, email, name, created_at FROM users WHERE lower(email) = lower($1)`, email)
	return scanUser(row)
}

func (s *Store) UpdateUserName(ctx context.Context, id, name string) (*domain.User, error) {
	row := s.pool.QueryRow(ctx,
		`UPDATE users SET name = $2 WHERE id = $1 RETURNING id, email, name, created_at`, id, name)
	u, err := scanUser(row)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	return u, nil
}

// CreateUserWithSpace atomically creates the user, personal space and owner
// membership. Empty links are defaulted (space.CreatedBy → user.ID,
// membership.UserID/SpaceID → user/space, membership.Role → owner), matching
// the memory store. A duplicate email (case-insensitive) or id yields
// domain.ErrConflict.
func (s *Store) CreateUserWithSpace(ctx context.Context, user *domain.User, space *domain.Space, membership *domain.Membership) error {
	if user == nil || space == nil || membership == nil {
		return fmt.Errorf("postgres: CreateUserWithSpace: nil argument")
	}
	rutil.FillNow(&user.CreatedAt)
	rutil.FillNow(&space.CreatedAt)
	rutil.FillNow(&membership.CreatedAt)
	if space.CreatedBy == "" {
		space.CreatedBy = user.ID
	}
	if membership.UserID == "" {
		membership.UserID = user.ID
	}
	if membership.SpaceID == "" {
		membership.SpaceID = space.ID
	}
	if membership.Role == "" {
		membership.Role = domain.RoleOwner
	}

	return s.withTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`INSERT INTO users (id, email, name, created_at) VALUES ($1, $2, $3, $4)`,
			user.ID, user.Email, user.Name, user.CreatedAt); err != nil {
			return mapErr(err)
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO spaces (id, name, kind, plan, created_by, created_at) VALUES ($1, $2, $3, $4, $5, $6)`,
			space.ID, space.Name, space.Kind, space.Plan, nullableText(space.CreatedBy), space.CreatedAt); err != nil {
			return mapErr(err)
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO memberships (space_id, user_id, role, created_at) VALUES ($1, $2, $3, $4)`,
			membership.SpaceID, membership.UserID, membership.Role, membership.CreatedAt); err != nil {
			return mapErr(err)
		}
		return nil
	})
}

// ---------------------------------------------------------------------------
// spaces & memberships
// ---------------------------------------------------------------------------

func (s *Store) CreateSpace(ctx context.Context, space *domain.Space) error {
	if space == nil {
		return fmt.Errorf("postgres: CreateSpace: nil space")
	}
	rutil.FillNow(&space.CreatedAt)
	_, err := s.pool.Exec(ctx,
		`INSERT INTO spaces (id, name, kind, plan, created_by, created_at) VALUES ($1, $2, $3, $4, $5, $6)`,
		space.ID, space.Name, space.Kind, space.Plan, nullableText(space.CreatedBy), space.CreatedAt)
	return mapErr(err)
}

func (s *Store) GetSpace(ctx context.Context, id string) (*domain.Space, error) {
	var sp domain.Space
	var created time.Time
	err := s.pool.QueryRow(ctx,
		`SELECT id, name, kind, plan, COALESCE(created_by, ''), created_at FROM spaces WHERE id = $1`, id).
		Scan(&sp.ID, &sp.Name, &sp.Kind, &sp.Plan, &sp.CreatedBy, &created)
	if err != nil {
		return nil, mapErr(err)
	}
	sp.CreatedAt = utc(created)
	return &sp, nil
}

// ListSpacesByUser joins memberships and fills Role, ordered personal first
// then created_at ascending (id tie-break).
func (s *Store) ListSpacesByUser(ctx context.Context, userID string) ([]domain.Space, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT s.id, s.name, s.kind, s.plan, COALESCE(s.created_by, ''), s.created_at, m.role
		FROM spaces s
		JOIN memberships m ON m.space_id = s.id
		WHERE m.user_id = $1
		ORDER BY (s.kind = 'personal') DESC, s.created_at ASC, s.id ASC`, userID)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := make([]domain.Space, 0)
	for rows.Next() {
		var sp domain.Space
		var created time.Time
		if err := rows.Scan(&sp.ID, &sp.Name, &sp.Kind, &sp.Plan, &sp.CreatedBy, &created, &sp.Role); err != nil {
			return nil, mapErr(err)
		}
		sp.CreatedAt = utc(created)
		out = append(out, sp)
	}
	if err := rows.Err(); err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}

// UpdateSpace updates name, kind and plan; CreatedBy/CreatedAt are immutable.
func (s *Store) UpdateSpace(ctx context.Context, space *domain.Space) error {
	if space == nil {
		return fmt.Errorf("postgres: UpdateSpace: nil space")
	}
	tag, err := s.pool.Exec(ctx,
		`UPDATE spaces SET name = $2, kind = $3, plan = $4 WHERE id = $1`,
		space.ID, space.Name, space.Kind, space.Plan)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (s *Store) AddMembership(ctx context.Context, membership *domain.Membership) error {
	if membership == nil {
		return fmt.Errorf("postgres: AddMembership: nil membership")
	}
	rutil.FillNow(&membership.CreatedAt)
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		var kind string
		err := tx.QueryRow(ctx, `SELECT kind FROM spaces WHERE id = $1`, membership.SpaceID).Scan(&kind)
		if err != nil {
			return mapErr(err)
		}
		if kind == domain.SpaceKindPersonal {
			return domain.ErrForbidden
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO memberships (space_id, user_id, role, created_at) VALUES ($1, $2, $3, $4)`,
			membership.SpaceID, membership.UserID, membership.Role, membership.CreatedAt); err != nil {
			return mapErr(err)
		}
		return nil
	})
	return err
}

func (s *Store) GetMembership(ctx context.Context, spaceID, userID string) (*domain.Membership, error) {
	m := domain.Membership{SpaceID: spaceID, UserID: userID}
	var created time.Time
	err := s.pool.QueryRow(ctx,
		`SELECT role, created_at FROM memberships WHERE space_id = $1 AND user_id = $2`, spaceID, userID).
		Scan(&m.Role, &created)
	if err != nil {
		return nil, mapErr(err)
	}
	m.CreatedAt = utc(created)
	return &m, nil
}

// ListMembers joins users and orders owner, admin, member, then created_at
// ascending (user_id tie-break).
func (s *Store) ListMembers(ctx context.Context, spaceID string) ([]domain.Member, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT m.user_id, u.email, u.name, m.role, m.created_at
		FROM memberships m
		JOIN users u ON u.id = m.user_id
		WHERE m.space_id = $1
		ORDER BY CASE m.role WHEN 'owner' THEN 0 WHEN 'admin' THEN 1 WHEN 'member' THEN 2 ELSE 3 END,
		         m.created_at ASC, m.user_id ASC`, spaceID)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := make([]domain.Member, 0)
	for rows.Next() {
		var m domain.Member
		var created time.Time
		if err := rows.Scan(&m.UserID, &m.Email, &m.Name, &m.Role, &created); err != nil {
			return nil, mapErr(err)
		}
		m.CreatedAt = utc(created)
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}

// UpdateMembershipRole changes a role under a row lock. The owner's role cannot
// be changed (domain.ErrForbidden), mirroring the "last owner" invariant.
func (s *Store) UpdateMembershipRole(ctx context.Context, spaceID, userID, role string) error {
	return s.withTx(ctx, func(tx pgx.Tx) error {
		var current string
		err := tx.QueryRow(ctx,
			`SELECT role FROM memberships WHERE space_id = $1 AND user_id = $2 FOR UPDATE`, spaceID, userID).
			Scan(&current)
		if err != nil {
			return mapErr(err)
		}
		if current == domain.RoleOwner && role != domain.RoleOwner {
			return domain.ErrForbidden
		}
		if _, err := tx.Exec(ctx,
			`UPDATE memberships SET role = $3 WHERE space_id = $1 AND user_id = $2`, spaceID, userID, role); err != nil {
			return mapErr(err)
		}
		return nil
	})
}

// RemoveMembership removes a member under a row lock; the owner cannot be
// removed (domain.ErrForbidden).
func (s *Store) RemoveMembership(ctx context.Context, spaceID, userID string) error {
	return s.withTx(ctx, func(tx pgx.Tx) error {
		var current string
		err := tx.QueryRow(ctx,
			`SELECT role FROM memberships WHERE space_id = $1 AND user_id = $2 FOR UPDATE`, spaceID, userID).
			Scan(&current)
		if err != nil {
			return mapErr(err)
		}
		if current == domain.RoleOwner {
			return domain.ErrForbidden
		}
		if _, err := tx.Exec(ctx,
			`DELETE FROM memberships WHERE space_id = $1 AND user_id = $2`, spaceID, userID); err != nil {
			return mapErr(err)
		}
		return nil
	})
}

// ---------------------------------------------------------------------------
// sessions
// ---------------------------------------------------------------------------

func (s *Store) CreateSession(ctx context.Context, session *domain.Session) error {
	if session == nil {
		return fmt.Errorf("postgres: CreateSession: nil session")
	}
	rutil.FillNow(&session.CreatedAt)
	session.ExpiresAt = session.ExpiresAt.UTC()
	var revokedAt any
	if session.RevokedAt != nil {
		t := session.RevokedAt.UTC()
		session.RevokedAt = &t
		revokedAt = t
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO sessions (id, user_id, active_space_id, token_hash, user_agent, ip, expires_at, revoked_at, created_at)
		VALUES ($1, $2, NULLIF($3, ''), $4, $5, $6, $7, $8, $9)`,
		session.ID, session.UserID, session.ActiveSpaceID, session.TokenHash, session.UserAgent, session.IP,
		session.ExpiresAt, revokedAt, session.CreatedAt)
	return mapErr(err)
}

const sessionSelect = `
	SELECT id, user_id, COALESCE(active_space_id, ''), token_hash, user_agent, ip, expires_at, revoked_at, created_at
	FROM sessions`

func scanSession(row pgx.Row) (*domain.Session, error) {
	var sess domain.Session
	var activeSpace string
	var expires, created time.Time
	var revoked pgtype.Timestamptz
	if err := row.Scan(&sess.ID, &sess.UserID, &activeSpace, &sess.TokenHash, &sess.UserAgent, &sess.IP,
		&expires, &revoked, &created); err != nil {
		return nil, mapErr(err)
	}
	sess.ActiveSpaceID = activeSpace
	sess.ExpiresAt = utc(expires)
	sess.CreatedAt = utc(created)
	if revoked.Valid {
		t := revoked.Time.UTC()
		sess.RevokedAt = &t
	}
	return &sess, nil
}

func (s *Store) GetSessionByTokenHash(ctx context.Context, tokenHash string) (*domain.Session, error) {
	return scanSession(s.pool.QueryRow(ctx, sessionSelect+` WHERE token_hash = $1`, tokenHash))
}

// GetSessionByID returns a session by id regardless of its revoked/expired
// state (the caller decides what is active). A missing session yields
// domain.ErrNotFound.
func (s *Store) GetSessionByID(ctx context.Context, id string) (*domain.Session, error) {
	return scanSession(s.pool.QueryRow(ctx, sessionSelect+` WHERE id = $1`, id))
}

func (s *Store) UpdateSessionActiveSpace(ctx context.Context, sessionID, spaceID string) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE sessions SET active_space_id = NULLIF($2, '') WHERE id = $1`, sessionID, spaceID)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// RotateSession atomically revokes oldSessionID (at next.CreatedAt, or now when
// zero) and inserts next. The conditional UPDATE plus the transaction make the
// rotation single-use: if the old session is already revoked the caller gets
// domain.ErrConflict; a missing old session yields domain.ErrNotFound.
func (s *Store) RotateSession(ctx context.Context, oldSessionID string, next *domain.Session) error {
	if next == nil {
		return fmt.Errorf("postgres: RotateSession: nil next session")
	}
	rutil.FillNow(&next.CreatedAt)
	next.ExpiresAt = next.ExpiresAt.UTC()
	var revokedAt any
	if next.RevokedAt != nil {
		t := next.RevokedAt.UTC()
		next.RevokedAt = &t
		revokedAt = t
	}
	return s.withTx(ctx, func(tx pgx.Tx) error {
		var oldRevoked time.Time
		err := tx.QueryRow(ctx, `
			UPDATE sessions SET revoked_at = $2
			WHERE id = $1 AND revoked_at IS NULL
			RETURNING revoked_at`, oldSessionID, next.CreatedAt).Scan(&oldRevoked)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				var exists bool
				if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sessions WHERE id = $1)`, oldSessionID).Scan(&exists); err != nil {
					return mapErr(err)
				}
				if exists {
					return domain.ErrConflict
				}
				return domain.ErrNotFound
			}
			return mapErr(err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO sessions (id, user_id, active_space_id, token_hash, user_agent, ip, expires_at, revoked_at, created_at)
			VALUES ($1, $2, NULLIF($3, ''), $4, $5, $6, $7, $8, $9)`,
			next.ID, next.UserID, next.ActiveSpaceID, next.TokenHash, next.UserAgent, next.IP,
			next.ExpiresAt, revokedAt, next.CreatedAt); err != nil {
			return mapErr(err)
		}
		return nil
	})
}

// RevokeSession marks a session revoked at now(). Revoking an already revoked
// session is a no-op; a missing session yields domain.ErrNotFound.
func (s *Store) RevokeSession(ctx context.Context, sessionID string) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE sessions SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL`, sessionID)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		var exists bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sessions WHERE id = $1)`, sessionID).Scan(&exists); err != nil {
			return mapErr(err)
		}
		if !exists {
			return domain.ErrNotFound
		}
	}
	return nil
}
