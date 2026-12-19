// Package memory provides an in-process, thread-safe implementation of
// repo.Store. It mirrors the semantics of the Postgres implementation
// (ordering, pagination, cascades, atomic operations, usage bucketing) and is
// the default store for local/demo runs and unit tests.
package memory

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo"
	"deepwrite/api/internal/repo/internal/rutil"
)

// Compile-time check that the memory store satisfies the persistence port.
var _ repo.Store = (*Store)(nil)

// Store is a thread-safe in-memory repo.Store. All exported methods are safe
// for concurrent use. Returned pointers/slices/maps are defensive copies:
// mutating them never mutates stored state.
type Store struct {
	mu sync.RWMutex

	users         map[string]*domain.User
	spaces        map[string]*domain.Space
	memberships   map[string]map[string]*domain.Membership // spaceID -> userID -> membership
	sessions      map[string]*domain.Session               // sessionID -> session
	sessionTokens map[string]string                        // tokenHash -> sessionID

	documents map[string]*domain.Document                // documentID -> document
	versions  map[string]map[int]*domain.DocumentVersion // documentID -> version -> snapshot

	references    map[string]*domain.Reference // referenceID -> reference
	referenceKeys map[string]string            // spaceID+"\x00"+lower(key) -> referenceID

	knowledgeBases map[string]*domain.KnowledgeBase
	sources        map[string]*domain.Source
	chunks         map[string]map[string]*domain.Chunk // sourceID -> chunkID -> chunk

	conversations map[string]*domain.Conversation
	messages      map[string][]*domain.Message // conversationID -> messages (insertion order)

	runs      map[string]*domain.Run
	usage     []*domain.UsageRecord
	auditLogs []*domain.AuditLog
}

// New returns an empty in-memory Store.
func New() *Store {
	return &Store{
		users:          make(map[string]*domain.User),
		spaces:         make(map[string]*domain.Space),
		memberships:    make(map[string]map[string]*domain.Membership),
		sessions:       make(map[string]*domain.Session),
		sessionTokens:  make(map[string]string),
		documents:      make(map[string]*domain.Document),
		versions:       make(map[string]map[int]*domain.DocumentVersion),
		references:     make(map[string]*domain.Reference),
		referenceKeys:  make(map[string]string),
		knowledgeBases: make(map[string]*domain.KnowledgeBase),
		sources:        make(map[string]*domain.Source),
		chunks:         make(map[string]map[string]*domain.Chunk),
		conversations:  make(map[string]*domain.Conversation),
		messages:       make(map[string][]*domain.Message),
		runs:           make(map[string]*domain.Run),
		usage:          make([]*domain.UsageRecord, 0),
		auditLogs:      make([]*domain.AuditLog, 0),
	}
}

// Ping always succeeds for the memory store (unless the context is done).
func (s *Store) Ping(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}

// ---------------------------------------------------------------------------
// internal helpers
// ---------------------------------------------------------------------------

func now() time.Time { return time.Now().UTC() }

func ctxErr(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	return ctx.Err()
}

// page returns the [start,end) bounds for a slice of length total following
// the store's shared pagination rules: offset is clamped to >= 0, a limit <= 0
// means "no limit", and out-of-range offsets yield an empty page.
func page(total, limit, offset int) (int, int) {
	if offset < 0 {
		offset = 0
	}
	if offset >= total {
		return total, total
	}
	end := total
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	return offset, end
}

func cloneUser(u *domain.User) *domain.User {
	if u == nil {
		return nil
	}
	c := *u
	return &c
}

func cloneSpace(sp *domain.Space) *domain.Space {
	if sp == nil {
		return nil
	}
	c := *sp
	return &c
}

func cloneMembership(m *domain.Membership) *domain.Membership {
	if m == nil {
		return nil
	}
	c := *m
	return &c
}

func cloneSession(s *domain.Session) *domain.Session {
	if s == nil {
		return nil
	}
	c := *s
	if s.RevokedAt != nil {
		t := s.RevokedAt.UTC()
		c.RevokedAt = &t
	}
	return &c
}

// ---------------------------------------------------------------------------
// users
// ---------------------------------------------------------------------------

func (s *Store) findUserByEmailLocked(email string) *domain.User {
	for _, u := range s.users {
		if strings.EqualFold(u.Email, email) {
			return u
		}
	}
	return nil
}

func (s *Store) CreateUser(ctx context.Context, user *domain.User) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if user == nil {
		return fmt.Errorf("memory: CreateUser: nil user")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[user.ID]; ok {
		return domain.ErrConflict
	}
	if s.findUserByEmailLocked(user.Email) != nil {
		return domain.ErrConflict
	}
	rutil.FillNow(&user.CreatedAt)
	s.users[user.ID] = cloneUser(user)
	return nil
}

func (s *Store) GetUserByID(ctx context.Context, id string) (*domain.User, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	u, ok := s.users[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return cloneUser(u), nil
}

func (s *Store) GetUserByEmail(ctx context.Context, email string) (*domain.User, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	u := s.findUserByEmailLocked(email)
	if u == nil {
		return nil, domain.ErrNotFound
	}
	return cloneUser(u), nil
}

func (s *Store) UpdateUserName(ctx context.Context, id, name string) (*domain.User, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	u.Name = name
	return cloneUser(u), nil
}

// CreateUserWithSpace atomically creates the user, their personal space and
// the owner membership. It returns domain.ErrConflict on a duplicate email
// (case-insensitive) or duplicate IDs.
func (s *Store) CreateUserWithSpace(ctx context.Context, user *domain.User, space *domain.Space, membership *domain.Membership) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if user == nil || space == nil || membership == nil {
		return fmt.Errorf("memory: CreateUserWithSpace: nil argument")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	// Validate everything before mutating anything so the operation is atomic.
	if _, ok := s.users[user.ID]; ok {
		return domain.ErrConflict
	}
	if s.findUserByEmailLocked(user.Email) != nil {
		return domain.ErrConflict
	}
	if _, ok := s.spaces[space.ID]; ok {
		return domain.ErrConflict
	}
	if m := s.memberships[space.ID]; m != nil {
		if _, ok := m[membership.UserID]; ok {
			return domain.ErrConflict
		}
	}
	// Tolerate partially filled structs: default the obvious links.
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
	if !validSpaceKind(space.Kind) || !validRole(membership.Role) {
		return domain.ErrConflict
	}
	// A membership pointing at a different user/space still needs those rows to
	// exist, exactly like the FK constraints in Postgres.
	if membership.UserID != user.ID {
		if _, ok := s.users[membership.UserID]; !ok {
			return domain.ErrNotFound
		}
	}
	if membership.SpaceID != space.ID {
		if _, ok := s.spaces[membership.SpaceID]; !ok {
			return domain.ErrNotFound
		}
	}
	if space.CreatedBy != user.ID {
		if _, ok := s.users[space.CreatedBy]; !ok {
			return domain.ErrNotFound
		}
	}

	rutil.FillNow(&user.CreatedAt)
	rutil.FillNow(&space.CreatedAt)
	rutil.FillNow(&membership.CreatedAt)

	s.users[user.ID] = cloneUser(user)
	storedSpace := cloneSpace(space)
	storedSpace.Role = "" // Role is a read-only view field and is never persisted.
	s.spaces[space.ID] = storedSpace
	if s.memberships[membership.SpaceID] == nil {
		s.memberships[membership.SpaceID] = make(map[string]*domain.Membership)
	}
	s.memberships[membership.SpaceID][membership.UserID] = cloneMembership(membership)
	return nil
}

// ---------------------------------------------------------------------------
// spaces, memberships, sessions
// ---------------------------------------------------------------------------

func (s *Store) CreateSpace(ctx context.Context, space *domain.Space) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if space == nil {
		return fmt.Errorf("memory: CreateSpace: nil space")
	}
	if !validSpaceKind(space.Kind) {
		return domain.ErrConflict
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.spaces[space.ID]; ok {
		return domain.ErrConflict
	}
	if _, ok := s.users[space.CreatedBy]; !ok {
		return domain.ErrNotFound
	}
	rutil.FillNow(&space.CreatedAt)
	cp := cloneSpace(space)
	cp.Role = "" // Role is a read-only view field and is never persisted.
	s.spaces[space.ID] = cp
	return nil
}

func (s *Store) GetSpace(ctx context.Context, id string) (*domain.Space, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	sp, ok := s.spaces[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return cloneSpace(sp), nil
}

// ListSpacesByUser returns the user's spaces with Role set, personal space
// first, then by created_at ascending (id as deterministic tie-break).
func (s *Store) ListSpacesByUser(ctx context.Context, userID string) ([]domain.Space, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.Space, 0)
	for spaceID, members := range s.memberships {
		m, ok := members[userID]
		if !ok {
			continue
		}
		sp, ok := s.spaces[spaceID]
		if !ok {
			continue
		}
		c := *sp
		c.Role = m.Role
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		pi := out[i].Kind == domain.SpaceKindPersonal
		pj := out[j].Kind == domain.SpaceKindPersonal
		if pi != pj {
			return pi
		}
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// UpdateSpace updates name, kind and plan; CreatedBy/CreatedAt are immutable.
func (s *Store) UpdateSpace(ctx context.Context, space *domain.Space) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if space == nil {
		return fmt.Errorf("memory: UpdateSpace: nil space")
	}
	if !validSpaceKind(space.Kind) {
		return domain.ErrConflict
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	existing, ok := s.spaces[space.ID]
	if !ok {
		return domain.ErrNotFound
	}
	existing.Name = space.Name
	existing.Kind = space.Kind
	existing.Plan = space.Plan
	existing.Role = ""
	return nil
}

func (s *Store) AddMembership(ctx context.Context, membership *domain.Membership) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if membership == nil {
		return fmt.Errorf("memory: AddMembership: nil membership")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sp, ok := s.spaces[membership.SpaceID]
	if !ok {
		return domain.ErrNotFound
	}
	if _, ok := s.users[membership.UserID]; !ok {
		return domain.ErrNotFound
	}
	if sp.Kind == domain.SpaceKindPersonal {
		return domain.ErrForbidden
	}
	if !validRole(membership.Role) {
		return domain.ErrConflict
	}
	if m := s.memberships[membership.SpaceID]; m != nil {
		if _, ok := m[membership.UserID]; ok {
			return domain.ErrConflict
		}
	}
	rutil.FillNow(&membership.CreatedAt)
	if s.memberships[membership.SpaceID] == nil {
		s.memberships[membership.SpaceID] = make(map[string]*domain.Membership)
	}
	s.memberships[membership.SpaceID][membership.UserID] = cloneMembership(membership)
	return nil
}

func (s *Store) GetMembership(ctx context.Context, spaceID, userID string) (*domain.Membership, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, ok := s.memberships[spaceID][userID]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return cloneMembership(m), nil
}

func roleRank(role string) int {
	switch role {
	case domain.RoleOwner:
		return 0
	case domain.RoleAdmin:
		return 1
	case domain.RoleMember:
		return 2
	default:
		return 3
	}
}

// ListMembers returns members ordered owner, admin, member, then by
// created_at ascending and user_id.
func (s *Store) ListMembers(ctx context.Context, spaceID string) ([]domain.Member, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.Member, 0)
	for userID, m := range s.memberships[spaceID] {
		u := s.users[userID]
		member := domain.Member{UserID: userID, Role: m.Role, CreatedAt: m.CreatedAt}
		if u != nil {
			member.Email = u.Email
			member.Name = u.Name
		}
		out = append(out, member)
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := roleRank(out[i].Role), roleRank(out[j].Role)
		if ri != rj {
			return ri < rj
		}
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].UserID < out[j].UserID
	})
	return out, nil
}

// UpdateMembershipRole changes a member's role. The owner's role cannot be
// changed (domain.ErrForbidden), mirroring the "last owner" invariant.
func (s *Store) UpdateMembershipRole(ctx context.Context, spaceID, userID, role string) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.memberships[spaceID][userID]
	if !ok {
		return domain.ErrNotFound
	}
	if m.Role == domain.RoleOwner && role != domain.RoleOwner {
		return domain.ErrForbidden
	}
	if !validRole(role) {
		return domain.ErrConflict
	}
	m.Role = role
	return nil
}

// RemoveMembership removes a member. The owner cannot be removed
// (domain.ErrForbidden).
func (s *Store) RemoveMembership(ctx context.Context, spaceID, userID string) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.memberships[spaceID][userID]
	if !ok {
		return domain.ErrNotFound
	}
	if m.Role == domain.RoleOwner {
		return domain.ErrForbidden
	}
	delete(s.memberships[spaceID], userID)
	return nil
}

func (s *Store) CreateSession(ctx context.Context, session *domain.Session) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if session == nil {
		return fmt.Errorf("memory: CreateSession: nil session")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sessions[session.ID]; ok {
		return domain.ErrConflict
	}
	if _, ok := s.sessionTokens[session.TokenHash]; ok {
		return domain.ErrConflict
	}
	if _, ok := s.users[session.UserID]; !ok {
		return domain.ErrNotFound
	}
	if session.ActiveSpaceID != "" {
		if _, ok := s.spaces[session.ActiveSpaceID]; !ok {
			return domain.ErrNotFound
		}
	}
	rutil.FillNow(&session.CreatedAt)
	if session.RevokedAt != nil {
		t := session.RevokedAt.UTC()
		session.RevokedAt = &t
	}
	s.sessions[session.ID] = cloneSession(session)
	s.sessionTokens[session.TokenHash] = session.ID
	return nil
}

func (s *Store) GetSessionByTokenHash(ctx context.Context, tokenHash string) (*domain.Session, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	id, ok := s.sessionTokens[tokenHash]
	if !ok {
		return nil, domain.ErrNotFound
	}
	sess, ok := s.sessions[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return cloneSession(sess), nil
}

// GetSessionByID returns a session by id regardless of its revoked/expired
// state (the caller decides what is active). A missing session yields
// domain.ErrNotFound.
func (s *Store) GetSessionByID(ctx context.Context, id string) (*domain.Session, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	sess, ok := s.sessions[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return cloneSession(sess), nil
}

func (s *Store) UpdateSessionActiveSpace(ctx context.Context, sessionID, spaceID string) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[sessionID]
	if !ok {
		return domain.ErrNotFound
	}
	if spaceID != "" {
		if _, ok := s.spaces[spaceID]; !ok {
			return domain.ErrNotFound
		}
	}
	sess.ActiveSpaceID = spaceID
	return nil
}

// RotateSession atomically revokes oldSessionID and inserts next. The old
// session is revoked at next.CreatedAt (or now when that is zero). A missing
// old session yields domain.ErrNotFound; an already revoked old session yields
// domain.ErrConflict, so a refresh token can only be rotated once. Nothing is
// changed when the insert would conflict.
func (s *Store) RotateSession(ctx context.Context, oldSessionID string, next *domain.Session) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if next == nil {
		return fmt.Errorf("memory: RotateSession: nil next session")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.sessions[oldSessionID]
	if !ok {
		return domain.ErrNotFound
	}
	if old.RevokedAt != nil {
		return domain.ErrConflict
	}
	if _, ok := s.sessions[next.ID]; ok {
		return domain.ErrConflict
	}
	if _, ok := s.sessionTokens[next.TokenHash]; ok {
		return domain.ErrConflict
	}
	if _, ok := s.users[next.UserID]; !ok {
		return domain.ErrNotFound
	}
	if next.ActiveSpaceID != "" {
		if _, ok := s.spaces[next.ActiveSpaceID]; !ok {
			return domain.ErrNotFound
		}
	}
	rutil.FillNow(&next.CreatedAt)
	if next.RevokedAt != nil {
		t := next.RevokedAt.UTC()
		next.RevokedAt = &t
	}
	revokedAt := next.CreatedAt
	old.RevokedAt = &revokedAt
	s.sessions[next.ID] = cloneSession(next)
	s.sessionTokens[next.TokenHash] = next.ID
	return nil
}

// RevokeSession marks a session revoked at the current time. Revoking an
// already revoked session is a no-op; a missing session yields ErrNotFound.
func (s *Store) RevokeSession(ctx context.Context, sessionID string) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[sessionID]
	if !ok {
		return domain.ErrNotFound
	}
	if sess.RevokedAt == nil {
		t := now()
		sess.RevokedAt = &t
	}
	return nil
}
