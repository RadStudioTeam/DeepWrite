package testutil

import (
	"strings"
	"testing"
	"time"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo"
)

func testUsers(t *testing.T, newStore func(*testing.T) repo.Store) {
	st := newStore(t)

	// --- atomic user bootstrap, zero timestamps filled, obvious links defaulted
	email := "Owner-" + uid() + "@Example.Test"
	u := &domain.User{ID: uid(), Email: email, Name: "Owner"}
	sp := &domain.Space{ID: uid(), Name: "Personal", Kind: domain.SpaceKindPersonal, Plan: domain.PlanFree}
	mem := &domain.Membership{SpaceID: sp.ID, UserID: u.ID, Role: domain.RoleOwner}
	must(t, st.CreateUserWithSpace(ctx(), u, sp, mem))
	if u.CreatedAt.IsZero() || sp.CreatedAt.IsZero() || mem.CreatedAt.IsZero() {
		t.Fatalf("zero timestamps not filled: user=%v space=%v membership=%v", u.CreatedAt, sp.CreatedAt, mem.CreatedAt)
	}

	got, err := st.GetUserByID(ctx(), u.ID)
	must(t, err)
	if got.Email != u.Email || got.Name != "Owner" || !got.CreatedAt.Truncate(time.Microsecond).Equal(u.CreatedAt.Truncate(time.Microsecond)) {
		t.Fatalf("GetUserByID = %+v, want %+v", got, u)
	}

	// Email lookup is case-insensitive in both directions.
	byEmail, err := st.GetUserByEmail(ctx(), strings.ToUpper(email))
	must(t, err)
	if byEmail.ID != u.ID {
		t.Fatalf("GetUserByEmail(upper) = %s, want %s", byEmail.ID, u.ID)
	}
	_, err = st.GetUserByID(ctx(), uid())
	mustErr(t, err, domain.ErrNotFound)
	_, err = st.GetUserByEmail(ctx(), "nobody-"+uid()+"@example.test")
	mustErr(t, err, domain.ErrNotFound)

	// Duplicate email (different case, new ids) conflicts and must roll back
	// the whole bootstrap: neither the second user nor its space exists.
	dupU := &domain.User{ID: uid(), Email: strings.ToUpper(email), Name: "Dup"}
	dupS := &domain.Space{ID: uid(), Name: "Dup", Kind: domain.SpaceKindPersonal, Plan: domain.PlanFree}
	dupM := &domain.Membership{SpaceID: dupS.ID, UserID: dupU.ID, Role: domain.RoleOwner, CreatedAt: at(1)}
	mustErr(t, st.CreateUserWithSpace(ctx(), dupU, dupS, dupM), domain.ErrConflict)
	_, err = st.GetUserByID(ctx(), dupU.ID)
	mustErr(t, err, domain.ErrNotFound)
	_, err = st.GetSpace(ctx(), dupS.ID)
	mustErr(t, err, domain.ErrNotFound)

	// Membership and role are visible; exactly one space exists.
	spaces, err := st.ListSpacesByUser(ctx(), u.ID)
	must(t, err)
	if len(spaces) != 1 || spaces[0].ID != sp.ID || spaces[0].Role != domain.RoleOwner {
		t.Fatalf("ListSpacesByUser = %+v", spaces)
	}
	m, err := st.GetMembership(ctx(), sp.ID, u.ID)
	must(t, err)
	if m.Role != domain.RoleOwner {
		t.Fatalf("membership role = %q, want owner", m.Role)
	}

	// Partially filled bootstrap structs: CreatedBy, membership links and role
	// are defaulted.
	u2 := &domain.User{ID: uid(), Email: "defaults-" + uid() + "@example.test", Name: "Defaults"}
	s2 := &domain.Space{ID: uid(), Name: "Defaults", Kind: domain.SpaceKindPersonal, Plan: domain.PlanFree, Role: "admin"}
	m2 := &domain.Membership{}
	must(t, st.CreateUserWithSpace(ctx(), u2, s2, m2))
	gotS2, err := st.GetSpace(ctx(), s2.ID)
	must(t, err)
	if gotS2.CreatedBy != u2.ID {
		t.Fatalf("space.created_by = %q, want %q", gotS2.CreatedBy, u2.ID)
	}
	// Role is a view field and must never be persisted.
	if gotS2.Role != "" {
		t.Fatalf("GetSpace leaked a persisted Role: %q", gotS2.Role)
	}
	gotM2, err := st.GetMembership(ctx(), s2.ID, u2.ID)
	must(t, err)
	if gotM2.Role != domain.RoleOwner {
		t.Fatalf("defaulted membership role = %q, want owner", gotM2.Role)
	}

	// UpdateUserName returns the updated user and persists.
	upd, err := st.UpdateUserName(ctx(), u.ID, "New Name")
	must(t, err)
	if upd.Name != "New Name" || upd.Email != email {
		t.Fatalf("UpdateUserName = %+v", upd)
	}
	again, err := st.GetUserByID(ctx(), u.ID)
	must(t, err)
	if again.Name != "New Name" {
		t.Fatalf("name not persisted: %q", again.Name)
	}
	_, err = st.UpdateUserName(ctx(), uid(), "X")
	mustErr(t, err, domain.ErrNotFound)

	// Plain CreateUser: fills CreatedAt, enforces unique email (case-insensitive)
	// and unique id.
	u3 := &domain.User{ID: uid(), Email: "plain-" + uid() + "@example.test", Name: "Plain"}
	must(t, st.CreateUser(ctx(), u3))
	if u3.CreatedAt.IsZero() {
		t.Fatal("CreateUser did not fill CreatedAt")
	}
	gotU3, err := st.GetUserByID(ctx(), u3.ID)
	must(t, err)
	// "Now" auto-filled timestamps are compared at PostgreSQL's microsecond
	// precision (the memory store keeps the caller's nanosecond value).
	if !gotU3.CreatedAt.Truncate(time.Microsecond).Equal(u3.CreatedAt.Truncate(time.Microsecond)) {
		t.Fatalf("CreatedAt round trip: got %v want %v", gotU3.CreatedAt, u3.CreatedAt)
	}
	mustErr(t, st.CreateUser(ctx(), &domain.User{ID: uid(), Email: strings.ToUpper(u3.Email), Name: "Dup"}), domain.ErrConflict)
	mustErr(t, st.CreateUser(ctx(), &domain.User{ID: u3.ID, Email: "other-" + uid() + "@example.test", Name: "Dup"}), domain.ErrConflict)

	// CreateUserWithSpace duplicate ids conflict too.
	mustErr(t, st.CreateUserWithSpace(ctx(),
		&domain.User{ID: u2.ID, Email: "new-" + uid() + "@example.test", Name: "X"},
		&domain.Space{ID: uid(), Name: "X", Kind: domain.SpaceKindPersonal, Plan: domain.PlanFree},
		&domain.Membership{Role: domain.RoleOwner}), domain.ErrConflict)

	// Newly filled timestamps are UTC.
	if _, off := u.CreatedAt.Zone(); off != 0 {
		t.Fatalf("CreatedAt is not UTC: %v", u.CreatedAt)
	}
}

func testSpacesAndMembers(t *testing.T, newStore func(*testing.T) repo.Store) {
	st := newStore(t)

	owner := bootstrap(t, st, "owner", at(0))
	other := bootstrap(t, st, "other", at(0))
	admin := bootstrap(t, st, "admin", at(0)).user
	member := bootstrap(t, st, "member", at(0)).user

	// owner: personal (at 0), teamB (at 10), teamA (at 20).
	teamA := teamSpace(t, st, owner.user, "Team A", at(20))
	teamB := teamSpace(t, st, owner.user, "Team B", at(10))

	spaces, err := st.ListSpacesByUser(ctx(), owner.user.ID)
	must(t, err)
	if len(spaces) != 3 {
		t.Fatalf("ListSpacesByUser(owner) returned %d spaces: %+v", len(spaces), spaces)
	}
	if spaces[0].ID != owner.space.ID || spaces[1].ID != teamB.ID || spaces[2].ID != teamA.ID {
		t.Fatalf("space order wrong: got [%s %s %s], want [personal teamB teamA]", spaces[0].ID, spaces[1].ID, spaces[2].ID)
	}
	if spaces[0].Kind != domain.SpaceKindPersonal || spaces[0].Role != domain.RoleOwner {
		t.Fatalf("personal space fields wrong: %+v", spaces[0])
	}
	for _, sp := range spaces {
		if sp.Role != domain.RoleOwner {
			t.Fatalf("space %s role = %q, want owner", sp.ID, sp.Role)
		}
	}

	// A member sees the team space with their own role; it sorts after personal.
	must(t, st.AddMembership(ctx(), &domain.Membership{SpaceID: teamA.ID, UserID: other.user.ID, Role: domain.RoleAdmin, CreatedAt: at(30)}))
	otherSpaces, err := st.ListSpacesByUser(ctx(), other.user.ID)
	must(t, err)
	if len(otherSpaces) != 2 || otherSpaces[0].ID != other.space.ID || otherSpaces[1].ID != teamA.ID {
		t.Fatalf("other's spaces wrong: %+v", otherSpaces)
	}
	if otherSpaces[1].Role != domain.RoleAdmin {
		t.Fatalf("other's role in teamA = %q, want admin", otherSpaces[1].Role)
	}

	// Team membership adds: admin at(2), member at(1). ListMembers orders by
	// role rank (owner, admin, member), then created_at.
	must(t, st.AddMembership(ctx(), &domain.Membership{SpaceID: teamB.ID, UserID: admin.ID, Role: domain.RoleAdmin, CreatedAt: at(2)}))
	must(t, st.AddMembership(ctx(), &domain.Membership{SpaceID: teamB.ID, UserID: member.ID, Role: domain.RoleMember, CreatedAt: at(1)}))
	members, err := st.ListMembers(ctx(), teamB.ID)
	must(t, err)
	if len(members) != 3 {
		t.Fatalf("ListMembers returned %d: %+v", len(members), members)
	}
	wantRoles := []string{domain.RoleOwner, domain.RoleAdmin, domain.RoleMember}
	wantUsers := []string{owner.user.ID, admin.ID, member.ID}
	for i := range wantRoles {
		if members[i].Role != wantRoles[i] || members[i].UserID != wantUsers[i] {
			t.Fatalf("member[%d] = %+v, want user=%s role=%s", i, members[i], wantUsers[i], wantRoles[i])
		}
		if members[i].Email == "" || members[i].Name == "" {
			t.Fatalf("member[%d] profile not joined: %+v", i, members[i])
		}
		if !members[i].CreatedAt.Equal([]time.Time{at(10), at(2), at(1)}[i]) {
			t.Fatalf("member[%d] created_at = %v", i, members[i].CreatedAt)
		}
	}

	// Duplicate membership conflicts; adding to a personal space is forbidden;
	// unknown space/user are not found; invalid role is rejected.
	mustErr(t, st.AddMembership(ctx(), &domain.Membership{SpaceID: teamB.ID, UserID: admin.ID, Role: domain.RoleAdmin, CreatedAt: at(3)}), domain.ErrConflict)
	mustErr(t, st.AddMembership(ctx(), &domain.Membership{SpaceID: owner.space.ID, UserID: other.user.ID, Role: domain.RoleMember, CreatedAt: at(3)}), domain.ErrForbidden)
	mustErr(t, st.AddMembership(ctx(), &domain.Membership{SpaceID: teamB.ID, UserID: uid(), Role: domain.RoleMember, CreatedAt: at(3)}), domain.ErrNotFound)
	mustErr(t, st.AddMembership(ctx(), &domain.Membership{SpaceID: uid(), UserID: other.user.ID, Role: domain.RoleMember, CreatedAt: at(3)}), domain.ErrNotFound)
	mustErr(t, st.AddMembership(ctx(), &domain.Membership{SpaceID: teamB.ID, UserID: other.user.ID, Role: "viewer", CreatedAt: at(3)}), domain.ErrConflict)
	_, err = st.GetMembership(ctx(), teamB.ID, other.user.ID)
	mustErr(t, err, domain.ErrNotFound)

	// Role changes: the owner cannot be demoted; member → admin; invalid or
	// missing targets are rejected.
	mustErr(t, st.UpdateMembershipRole(ctx(), teamB.ID, owner.user.ID, domain.RoleMember), domain.ErrForbidden)
	gotM, err := st.GetMembership(ctx(), teamB.ID, owner.user.ID)
	must(t, err)
	if gotM.Role != domain.RoleOwner {
		t.Fatalf("owner role changed to %q", gotM.Role)
	}
	must(t, st.UpdateMembershipRole(ctx(), teamB.ID, member.ID, domain.RoleAdmin))
	gotM, err = st.GetMembership(ctx(), teamB.ID, member.ID)
	must(t, err)
	if gotM.Role != domain.RoleAdmin {
		t.Fatalf("member role = %q, want admin", gotM.Role)
	}
	mustErr(t, st.UpdateMembershipRole(ctx(), teamB.ID, member.ID, "viewer"), domain.ErrConflict)
	mustErr(t, st.UpdateMembershipRole(ctx(), teamB.ID, other.user.ID, domain.RoleAdmin), domain.ErrNotFound)
	// Both admins now; member (created at(1)) before admin (created at(2)).
	members, err = st.ListMembers(ctx(), teamB.ID)
	must(t, err)
	if len(members) != 3 || members[1].UserID != member.ID || members[2].UserID != admin.ID {
		t.Fatalf("admin ordering wrong: %+v", members)
	}

	// Removing the owner is forbidden; removing an admin works; removing again
	// is not found.
	mustErr(t, st.RemoveMembership(ctx(), teamB.ID, owner.user.ID), domain.ErrForbidden)
	must(t, st.RemoveMembership(ctx(), teamB.ID, admin.ID))
	_, err = st.GetMembership(ctx(), teamB.ID, admin.ID)
	mustErr(t, err, domain.ErrNotFound)
	mustErr(t, st.RemoveMembership(ctx(), teamB.ID, admin.ID), domain.ErrNotFound)

	// UpdateSpace changes name/kind/plan; CreatedBy/CreatedAt are immutable.
	upd := *teamA
	upd.Name = "Renamed Team"
	upd.Plan = "pro"
	must(t, st.UpdateSpace(ctx(), &upd))
	gotSpace, err := st.GetSpace(ctx(), teamA.ID)
	must(t, err)
	if gotSpace.Name != "Renamed Team" || gotSpace.Plan != "pro" || gotSpace.Kind != domain.SpaceKindTeam {
		t.Fatalf("UpdateSpace result: %+v", gotSpace)
	}
	if gotSpace.CreatedBy != owner.user.ID || !gotSpace.CreatedAt.Equal(at(20)) {
		t.Fatalf("UpdateSpace changed immutable fields: %+v", gotSpace)
	}
	mustErr(t, st.UpdateSpace(ctx(), &domain.Space{ID: uid(), Name: "X", Kind: domain.SpaceKindTeam, Plan: domain.PlanFree}), domain.ErrNotFound)
	mustErr(t, st.UpdateSpace(ctx(), &domain.Space{ID: teamA.ID, Name: "X", Kind: "club", Plan: domain.PlanFree}), domain.ErrConflict)

	// CreateSpace: duplicate id conflicts, unknown creator is not found,
	// invalid kind is rejected.
	mustErr(t, st.CreateSpace(ctx(), &domain.Space{ID: teamA.ID, Name: "Dup", Kind: domain.SpaceKindTeam, Plan: domain.PlanFree, CreatedBy: owner.user.ID}), domain.ErrConflict)
	mustErr(t, st.CreateSpace(ctx(), &domain.Space{ID: uid(), Name: "Ghost", Kind: domain.SpaceKindTeam, Plan: domain.PlanFree, CreatedBy: uid()}), domain.ErrNotFound)
	mustErr(t, st.CreateSpace(ctx(), &domain.Space{ID: uid(), Name: "Bad", Kind: "club", Plan: domain.PlanFree, CreatedBy: owner.user.ID}), domain.ErrConflict)

	// Users without memberships get an empty (non-nil) slice.
	none, err := st.ListSpacesByUser(ctx(), uid())
	must(t, err)
	if none == nil || len(none) != 0 {
		t.Fatalf("spaces for unknown user = %#v, want empty non-nil slice", none)
	}
}

func testSessions(t *testing.T, newStore func(*testing.T) repo.Store) {
	st := newStore(t)
	owner := bootstrap(t, st, "session-owner", at(0))
	team := teamSpace(t, st, owner.user, "Session Team", at(1))

	newSession := func(activeSpace string, tokenHash string, created time.Time) *domain.Session {
		return &domain.Session{
			ID: uid(), UserID: owner.user.ID, ActiveSpaceID: activeSpace, TokenHash: tokenHash,
			UserAgent: "ua-test", IP: "10.0.0.1", ExpiresAt: at(3600), CreatedAt: created,
		}
	}

	// Create + look up by token hash (all fields round-trip).
	token1 := "hash-" + uid()
	s1 := newSession(owner.space.ID, token1, at(0))
	must(t, st.CreateSession(ctx(), s1))
	got, err := st.GetSessionByTokenHash(ctx(), token1)
	must(t, err)
	if got.ID != s1.ID || got.UserID != s1.UserID || got.ActiveSpaceID != s1.ActiveSpaceID ||
		got.TokenHash != token1 || got.UserAgent != "ua-test" || got.IP != "10.0.0.1" ||
		!got.ExpiresAt.Equal(at(3600)) || !got.CreatedAt.Equal(at(0)) || got.RevokedAt != nil {
		t.Fatalf("session round trip mismatch: %+v", got)
	}
	_, err = st.GetSessionByTokenHash(ctx(), "hash-"+uid())
	mustErr(t, err, domain.ErrNotFound)

	// Lookup by id returns the same session (revoked/expired state included);
	// unknown ids are not found.
	byID, err := st.GetSessionByID(ctx(), s1.ID)
	must(t, err)
	if byID.ID != s1.ID || byID.UserID != s1.UserID || byID.TokenHash != token1 || byID.ActiveSpaceID != owner.space.ID ||
		byID.RevokedAt != nil || !byID.CreatedAt.Equal(at(0)) || !byID.ExpiresAt.Equal(at(3600)) {
		t.Fatalf("GetSessionByID mismatch: %+v", byID)
	}
	_, err = st.GetSessionByID(ctx(), uid())
	mustErr(t, err, domain.ErrNotFound)

	// Unique token hash, unique id, existing user, existing active space.
	token1Dup := "hash-" + uid()
	mustErr(t, st.CreateSession(ctx(), newSession(owner.space.ID, token1, at(1))), domain.ErrConflict)
	mustErr(t, st.CreateSession(ctx(), &domain.Session{ID: s1.ID, UserID: owner.user.ID, TokenHash: token1Dup, ExpiresAt: at(3600), CreatedAt: at(1)}), domain.ErrConflict)
	ghostUser := newSession(owner.space.ID, "hash-"+uid(), at(1))
	ghostUser.UserID = uid()
	mustErr(t, st.CreateSession(ctx(), ghostUser), domain.ErrNotFound)
	ghostSpace := newSession(uid(), "hash-"+uid(), at(1))
	mustErr(t, st.CreateSession(ctx(), ghostSpace), domain.ErrNotFound)

	// Empty active space is allowed (stored as NULL, read back as "").
	emptyActive := &domain.Session{ID: uid(), UserID: owner.user.ID, TokenHash: "hash-" + uid(), ExpiresAt: at(3600), CreatedAt: at(1)}
	must(t, st.CreateSession(ctx(), emptyActive))
	gotEmpty, err := st.GetSessionByTokenHash(ctx(), emptyActive.TokenHash)
	must(t, err)
	if gotEmpty.ActiveSpaceID != "" {
		t.Fatalf("empty active space came back as %q", gotEmpty.ActiveSpaceID)
	}

	// UpdateSessionActiveSpace + error cases.
	must(t, st.UpdateSessionActiveSpace(ctx(), s1.ID, team.ID))
	got, err = st.GetSessionByTokenHash(ctx(), token1)
	must(t, err)
	if got.ActiveSpaceID != team.ID {
		t.Fatalf("active space = %q, want %q", got.ActiveSpaceID, team.ID)
	}
	mustErr(t, st.UpdateSessionActiveSpace(ctx(), uid(), team.ID), domain.ErrNotFound)
	mustErr(t, st.UpdateSessionActiveSpace(ctx(), s1.ID, uid()), domain.ErrNotFound)

	// Rotate: old revoked at next.CreatedAt, next inserted.
	token2 := "hash-" + uid()
	next1 := newSession(team.ID, token2, at(5))
	must(t, st.RotateSession(ctx(), s1.ID, next1))
	oldGot, err := st.GetSessionByTokenHash(ctx(), token1)
	must(t, err)
	if oldGot.ID != s1.ID || oldGot.RevokedAt == nil || !oldGot.RevokedAt.Equal(at(5)) {
		t.Fatalf("old session after rotate: %+v", oldGot)
	}
	newGot, err := st.GetSessionByTokenHash(ctx(), token2)
	must(t, err)
	if newGot.ID != next1.ID || newGot.RevokedAt != nil || newGot.ActiveSpaceID != team.ID || !newGot.CreatedAt.Equal(at(5)) {
		t.Fatalf("new session after rotate: %+v", newGot)
	}
	// GetSessionByID exposes the same revoked state used to invalidate access
	// tokens immediately after rotation.
	oldByID, err := st.GetSessionByID(ctx(), s1.ID)
	must(t, err)
	if oldByID.RevokedAt == nil || !oldByID.RevokedAt.Equal(at(5)) {
		t.Fatalf("GetSessionByID(old) after rotate: %+v", oldByID)
	}
	newByID, err := st.GetSessionByID(ctx(), next1.ID)
	must(t, err)
	if newByID.RevokedAt != nil || newByID.TokenHash != token2 {
		t.Fatalf("GetSessionByID(next) after rotate: %+v", newByID)
	}

	// Rotating an already revoked session conflicts and does not insert next.
	next2 := newSession(team.ID, "hash-"+uid(), at(6))
	mustErr(t, st.RotateSession(ctx(), s1.ID, next2), domain.ErrConflict)
	_, err = st.GetSessionByTokenHash(ctx(), next2.TokenHash)
	mustErr(t, err, domain.ErrNotFound)

	// Rotating a missing session is not found and does not insert next.
	next3 := newSession(team.ID, "hash-"+uid(), at(7))
	mustErr(t, st.RotateSession(ctx(), uid(), next3), domain.ErrNotFound)
	_, err = st.GetSessionByTokenHash(ctx(), next3.TokenHash)
	mustErr(t, err, domain.ErrNotFound)

	// A conflicting next token hash leaves the old session unrevoked (atomic).
	token3 := "hash-" + uid()
	s3 := newSession(owner.space.ID, token3, at(10))
	must(t, st.CreateSession(ctx(), s3))
	conflictingNext := newSession(team.ID, token2, at(11)) // token2 already belongs to next1
	mustErr(t, st.RotateSession(ctx(), s3.ID, conflictingNext), domain.ErrConflict)
	gotS3, err := st.GetSessionByTokenHash(ctx(), token3)
	must(t, err)
	if gotS3.RevokedAt != nil {
		t.Fatalf("failed rotation still revoked the old session: %+v", gotS3)
	}

	// Revoke: sets revoked_at, is idempotent, and keeps the first timestamp.
	must(t, st.RevokeSession(ctx(), next1.ID))
	revoked, err := st.GetSessionByTokenHash(ctx(), token2)
	must(t, err)
	if revoked.RevokedAt == nil {
		t.Fatal("RevokeSession did not set revoked_at")
	}
	firstRevoked := *revoked.RevokedAt
	must(t, st.RevokeSession(ctx(), next1.ID))
	revokedAgain, err := st.GetSessionByTokenHash(ctx(), token2)
	must(t, err)
	if revokedAgain.RevokedAt == nil || !revokedAgain.RevokedAt.Equal(firstRevoked) {
		t.Fatalf("second RevokeSession changed revoked_at: %v -> %v", firstRevoked, revokedAgain.RevokedAt)
	}
	mustErr(t, st.RevokeSession(ctx(), uid()), domain.ErrNotFound)

	// Revoked sessions are still returned by token hash (the auth layer needs
	// them to detect refresh-token reuse).
	stillThere, err := st.GetSessionByTokenHash(ctx(), token1)
	must(t, err)
	if stillThere.RevokedAt == nil {
		t.Fatal("revoked session no longer reported as revoked")
	}
}
