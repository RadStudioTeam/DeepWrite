package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"deepwrite/api/internal/domain"
)

func membersPath(spaceID string) string {
	return fmt.Sprintf("/api/v1/spaces/%s/members", spaceID)
}

func memberPath(spaceID, userID string) string {
	return fmt.Sprintf("/api/v1/spaces/%s/members/%s", spaceID, userID)
}

func TestSpacesAndMemberRBAC(t *testing.T) {
	h := newHarness(t)

	owner, pOwner := h.login("owner@university.edu", "导师")
	member, pMember := h.login("member@university.edu", "成员")
	admin, pAdmin := h.login("admin@university.edu", "管理员")
	extra, _ := h.login("extra@university.edu", "待加入")

	ownerPersonal := personalSpace(t, pOwner)

	// --- create a team space -------------------------------------------------
	res := owner.post("/api/v1/spaces", map[string]string{"name": "课题组"})
	res.expectStatus(t, http.StatusCreated)
	var team domain.Space
	res.decode(t, &team)
	if team.ID == "" || team.Name != "课题组" || team.Kind != domain.SpaceKindTeam ||
		team.Role != domain.RoleOwner || team.Plan != domain.PlanFree || team.CreatedBy != pOwner.User.ID {
		t.Fatalf("created team space = %+v", team)
	}
	// Creating does not switch the active space.
	if got := h.me(owner).ActiveSpaceID; got != ownerPersonal.ID {
		t.Fatalf("active space changed after create: %q", got)
	}
	// Tenant boundary: a path id that is not the active space is 404.
	owner.get("/api/v1/spaces/"+team.ID+"/members").expectError(t, http.StatusNotFound, "not_found")
	owner.get(fmt.Sprintf("/api/v1/spaces/%s", team.ID)).expectError(t, http.StatusNotFound, "not_found")

	// --- switch-space + refresh keeps the active space ----------------------
	preSwitchAccess := owner.cookie("/", "dw_access")
	p := h.switchSpace(owner, team.ID)
	// The pre-switch access token stops working immediately (its jti session is
	// now pinned to the team space), so it cannot keep acting in the old space.
	h.rawClient().get("/api/v1/auth/me", func(req *http.Request) {
		req.Header.Set("Cookie", "dw_access="+preSwitchAccess)
	}).expectError(t, http.StatusUnauthorized, "unauthenticated")
	// Cross-space paths from the old token are not reachable either.
	h.rawClient().get("/api/v1/spaces/"+ownerPersonal.ID+"/members", func(req *http.Request) {
		req.Header.Set("Cookie", "dw_access="+preSwitchAccess)
	}).expectError(t, http.StatusUnauthorized, "unauthenticated")
	if sp, ok := spaceByID(p, team.ID); !ok || sp.Role != domain.RoleOwner {
		t.Fatalf("switch payload = %+v", p)
	}
	if got := h.me(owner).ActiveSpaceID; got != team.ID {
		t.Fatalf("me active = %q after switch, want %q", got, team.ID)
	}
	res = owner.post("/api/v1/auth/refresh", nil).expectStatus(t, http.StatusOK)
	var refreshed mePayload
	res.decode(t, &refreshed)
	if refreshed.ActiveSpaceID != team.ID {
		t.Fatalf("refresh fell back to %q, want active team %q", refreshed.ActiveSpaceID, team.ID)
	}

	// --- add members ---------------------------------------------------------
	res = owner.post(membersPath(team.ID), map[string]string{"email": "Member@University.edu", "role": "member"})
	res.expectStatus(t, http.StatusCreated)
	var mem domain.Member
	res.decode(t, &mem)
	if mem.UserID != pMember.User.ID || mem.Email != "member@university.edu" || mem.Name != "成员" || mem.Role != domain.RoleMember || mem.CreatedAt.IsZero() {
		t.Fatalf("added member = %+v", mem)
	}
	res = owner.post(membersPath(team.ID), map[string]string{"email": "admin@university.edu", "role": "admin"})
	res.expectStatus(t, http.StatusCreated)
	var adm domain.Member
	res.decode(t, &adm)
	if adm.UserID != pAdmin.User.ID || adm.Role != domain.RoleAdmin {
		t.Fatalf("added admin = %+v", adm)
	}

	// Duplicate member -> 409.
	owner.post(membersPath(team.ID), map[string]string{"email": "member@university.edu", "role": "member"}).
		expectError(t, http.StatusConflict, "conflict")
	// Unknown user -> 404 user_not_found with guidance.
	body := owner.post(membersPath(team.ID), map[string]string{"email": "nobody@university.edu"}).
		expectError(t, http.StatusNotFound, "user_not_found")
	if !strings.Contains(body.Message, "登录") {
		t.Fatalf("user_not_found message should tell the admin to have the user sign in first: %q", body.Message)
	}
	// Bad email / bad role -> 400 validation_error.
	owner.post(membersPath(team.ID), map[string]string{"email": "not-an-email"}).
		expectError(t, http.StatusBadRequest, "validation_error")
	owner.post(membersPath(team.ID), map[string]string{"email": "extra@university.edu", "role": "owner"}).
		expectError(t, http.StatusBadRequest, "validation_error")

	// --- plain member has no management rights ------------------------------
	h.switchSpace(member, team.ID)
	member.post(membersPath(team.ID), map[string]string{"email": "extra@university.edu"}).
		expectError(t, http.StatusForbidden, "forbidden")
	member.patch("/api/v1/spaces/"+team.ID, map[string]string{"name": "篡改"}).
		expectError(t, http.StatusForbidden, "forbidden")
	member.patch(memberPath(team.ID, pMember.User.ID), map[string]string{"role": "admin"}).
		expectError(t, http.StatusForbidden, "forbidden")
	member.delete(memberPath(team.ID, pAdmin.User.ID)).expectError(t, http.StatusForbidden, "forbidden")
	member.get("/api/v1/audit-logs").expectError(t, http.StatusForbidden, "forbidden")
	// Members can list members and read the space's data endpoints.
	res = member.get(membersPath(team.ID)).expectStatus(t, http.StatusOK)
	var list struct {
		Items []domain.Member `json:"items"`
		Total int             `json:"total"`
	}
	res.decode(t, &list)
	if list.Total != 3 || len(list.Items) != 3 {
		t.Fatalf("members list = %+v", list)
	}
	member.get("/api/v1/overview").expectStatus(t, http.StatusOK)

	// --- admin: can add plain members, cannot add admins or change roles ----
	h.switchSpace(admin, team.ID)
	admin.post(membersPath(team.ID), map[string]string{"email": "extra@university.edu", "role": "admin"}).
		expectError(t, http.StatusForbidden, "forbidden")
	res = admin.post(membersPath(team.ID), map[string]string{"email": "extra@university.edu"})
	res.expectStatus(t, http.StatusCreated)
	var extraMember domain.Member
	res.decode(t, &extraMember)
	if extraMember.UserID == "" || extraMember.Role != domain.RoleMember {
		t.Fatalf("admin-added member = %+v", extraMember)
	}
	// Admin may rename the space; audit records the new name.
	res = admin.patch("/api/v1/spaces/"+team.ID, map[string]string{"name": "课题组 2"})
	res.expectStatus(t, http.StatusOK)
	var renamed domain.Space
	res.decode(t, &renamed)
	if renamed.Name != "课题组 2" || renamed.Role != domain.RoleAdmin {
		t.Fatalf("admin rename = %+v", renamed)
	}
	// Admin cannot change any role (only the owner may).
	admin.patch(memberPath(team.ID, pMember.User.ID), map[string]string{"role": "admin"}).
		expectError(t, http.StatusForbidden, "forbidden")
	// Admin cannot touch the owner.
	admin.delete(memberPath(team.ID, pOwner.User.ID)).expectError(t, http.StatusForbidden, "forbidden")
	// Admin can view audit logs.
	admin.get("/api/v1/audit-logs").expectStatus(t, http.StatusOK)

	// Owner can add plain members too, and the owner role is fixed.
	owner.post(membersPath(team.ID), map[string]string{"email": "extra@university.edu"}).
		expectError(t, http.StatusConflict, "conflict")
	owner.patch(memberPath(team.ID, pOwner.User.ID), map[string]string{"role": "member"}).
		expectError(t, http.StatusForbidden, "forbidden")
	owner.delete(memberPath(team.ID, pOwner.User.ID)).expectError(t, http.StatusForbidden, "forbidden")
	// No name in PATCH -> no-op returning the current space.
	res = owner.patch("/api/v1/spaces/"+team.ID, map[string]any{})
	res.expectStatus(t, http.StatusOK)
	res.decode(t, &renamed)
	if renamed.Name != "课题组 2" {
		t.Fatalf("no-op patch changed name to %q", renamed.Name)
	}

	// --- role changes take effect immediately, using the CURRENT role --------
	// The member's access token was issued while they were a plain member.
	owner.patch(memberPath(team.ID, pMember.User.ID), map[string]string{"role": "admin"}).
		expectStatus(t, http.StatusOK)
	// Same token (stale "member" role claim) now passes an admin-only check.
	res = member.patch("/api/v1/spaces/"+team.ID, map[string]string{"name": "课题组 3"})
	res.expectStatus(t, http.StatusOK)
	// Demote: the same token immediately loses admin rights.
	owner.patch(memberPath(team.ID, pMember.User.ID), map[string]string{"role": "member"}).
		expectStatus(t, http.StatusOK)
	member.patch("/api/v1/spaces/"+team.ID, map[string]string{"name": "篡改 2"}).
		expectError(t, http.StatusForbidden, "forbidden")

	// An admin cannot remove another admin; the owner can.
	owner.patch(memberPath(team.ID, pMember.User.ID), map[string]string{"role": "admin"}).
		expectStatus(t, http.StatusOK)
	admin.delete(memberPath(team.ID, pMember.User.ID)).expectError(t, http.StatusForbidden, "forbidden")
	owner.patch(memberPath(team.ID, pMember.User.ID), map[string]string{"role": "member"}).
		expectStatus(t, http.StatusOK)
	// Admin removes a plain member: 204.
	admin.delete(memberPath(team.ID, pMember.User.ID)).expectStatus(t, http.StatusNoContent)
	// Removed member loses access immediately, even with a still-valid access token.
	member.get("/api/v1/auth/me").expectError(t, http.StatusUnauthorized, "unauthenticated")
	member.get("/api/v1/overview").expectError(t, http.StatusUnauthorized, "unauthenticated")
	// Their refresh falls back to the personal space and succeeds.
	res = member.post("/api/v1/auth/refresh", nil).expectStatus(t, http.StatusOK)
	var fallback mePayload
	res.decode(t, &fallback)
	personal := personalSpace(t, pMember)
	if fallback.ActiveSpaceID != personal.ID {
		t.Fatalf("removed member refresh active = %q, want personal %q", fallback.ActiveSpaceID, personal.ID)
	}
	if _, stillMember := spaceByID(&fallback, team.ID); stillMember {
		t.Fatalf("removed member still lists the team space")
	}
	if got := h.me(member); got.ActiveSpaceID != personal.ID {
		t.Fatalf("me after fallback = %q", got.ActiveSpaceID)
	}

	// Admin removes the extra member; extra loses access too, and falls back.
	h.switchSpace(extra, team.ID)
	admin.delete(memberPath(team.ID, extraMember.UserID)).expectStatus(t, http.StatusNoContent)
	extra.get("/api/v1/auth/me").expectError(t, http.StatusUnauthorized, "unauthenticated")
	res = extra.post("/api/v1/auth/refresh", nil).expectStatus(t, http.StatusOK)
	res.decode(t, &fallback)
	extraPayload := mePayload{Spaces: fallback.Spaces}
	if pExtra := personalSpace(t, &extraPayload); pExtra.ID != fallback.ActiveSpaceID {
		t.Fatalf("extra refresh did not fall back to personal: %+v", fallback)
	}

	// Owner removes the admin: 204, admin loses access.
	owner.delete(memberPath(team.ID, pAdmin.User.ID)).expectStatus(t, http.StatusNoContent)
	admin.get("/api/v1/auth/me").expectError(t, http.StatusUnauthorized, "unauthenticated")

	// Removing / changing a non-member -> 404.
	owner.delete(memberPath(team.ID, "no-such-user")).expectError(t, http.StatusNotFound, "not_found")
	owner.patch(memberPath(team.ID, "no-such-user"), map[string]string{"role": "admin"}).
		expectError(t, http.StatusNotFound, "not_found")
	owner.patch(memberPath(team.ID, pOwner.User.ID), map[string]string{"role": "superuser"}).
		expectError(t, http.StatusBadRequest, "validation_error")

	// --- personal space rules ------------------------------------------------
	h.switchSpace(owner, ownerPersonal.ID)
	// Personal spaces cannot have members.
	owner.post(membersPath(ownerPersonal.ID), map[string]string{"email": "extra@university.edu"}).
		expectError(t, http.StatusBadRequest, "validation_error")
	// Cross-space path is 404 while the personal space is active.
	owner.get(membersPath(team.ID)).expectError(t, http.StatusNotFound, "not_found")
	owner.patch("/api/v1/spaces/"+team.ID, map[string]string{"name": "越权"}).
		expectError(t, http.StatusNotFound, "not_found")
	// Personal space rename works and enforces 1-80.
	res = owner.patch("/api/v1/spaces/"+ownerPersonal.ID, map[string]string{"name": "导师的个人空间"})
	res.expectStatus(t, http.StatusOK)
	var personalRenamed domain.Space
	res.decode(t, &personalRenamed)
	if personalRenamed.Name != "导师的个人空间" || personalRenamed.Role != domain.RoleOwner || personalRenamed.Kind != domain.SpaceKindPersonal {
		t.Fatalf("personal rename = %+v", personalRenamed)
	}
	owner.patch("/api/v1/spaces/"+ownerPersonal.ID, map[string]string{"name": "   "}).
		expectError(t, http.StatusBadRequest, "validation_error")
	owner.patch("/api/v1/spaces/"+ownerPersonal.ID, map[string]string{"name": strings.Repeat("长", 81)}).
		expectError(t, http.StatusBadRequest, "validation_error")
	// The owner is the only member of the personal space.
	res = owner.get(membersPath(ownerPersonal.ID)).expectStatus(t, http.StatusOK)
	res.decode(t, &list)
	if list.Total != 1 || list.Items[0].Role != domain.RoleOwner {
		t.Fatalf("personal members = %+v", list)
	}

}

// TestAuditTrailContentAndPermissions verifies the recorded admin actions,
// audit permissions, pagination and that no OTP/code ever lands in audit data.
func TestAuditTrailContentAndPermissions(t *testing.T) {
	h := newHarness(t)
	owner, pOwner := h.login("audit-owner@university.edu", "审计")
	member, pMember := h.login("audit-member@university.edu", "成员")
	admin, pAdmin := h.login("audit-admin@university.edu", "管理")

	res := owner.post("/api/v1/spaces", map[string]string{"name": "审计空间"}).expectStatus(t, http.StatusCreated)
	var team domain.Space
	res.decode(t, &team)
	h.switchSpace(owner, team.ID)
	// Members must exist before they can switch to the team space.
	owner.post(membersPath(team.ID), map[string]string{"email": pMember.User.Email, "role": "member"}).expectStatus(t, http.StatusCreated)
	owner.post(membersPath(team.ID), map[string]string{"email": pAdmin.User.Email, "role": "admin"}).expectStatus(t, http.StatusCreated)
	h.switchSpace(member, team.ID)
	h.switchSpace(admin, team.ID)

	owner.patch("/api/v1/spaces/"+team.ID, map[string]string{"name": "审计空间 2"}).expectStatus(t, http.StatusOK)
	owner.patch(memberPath(team.ID, pMember.User.ID), map[string]string{"role": "admin"}).expectStatus(t, http.StatusOK)
	owner.patch(memberPath(team.ID, pMember.User.ID), map[string]string{"role": "member"}).expectStatus(t, http.StatusOK)
	owner.delete(memberPath(team.ID, pMember.User.ID)).expectStatus(t, http.StatusNoContent)

	// Owner and admin can read; plain members cannot.
	ownerRes := owner.get("/api/v1/audit-logs").expectStatus(t, http.StatusOK)
	admin.get("/api/v1/audit-logs").expectStatus(t, http.StatusOK)

	var page struct {
		Items  []domain.AuditLog `json:"items"`
		Total  int               `json:"total"`
		Limit  int               `json:"limit"`
		Offset int               `json:"offset"`
	}
	ownerRes.decode(t, &page)
	if page.Limit != 50 || page.Offset != 0 || page.Total != len(page.Items) || page.Total < 7 {
		t.Fatalf("audit page = total %d limit %d offset %d items %d", page.Total, page.Limit, page.Offset, len(page.Items))
	}
	// Newest first.
	for i := 1; i < len(page.Items); i++ {
		if page.Items[i].CreatedAt.After(page.Items[i-1].CreatedAt) {
			t.Fatalf("audit logs are not newest-first")
		}
	}
	counts := map[string]int{}
	for _, entry := range page.Items {
		counts[entry.Action]++
		if entry.ID == "" || entry.SpaceID != team.ID || entry.UserID == "" || entry.CreatedAt.IsZero() {
			t.Fatalf("incomplete audit entry: %+v", entry)
		}
		for key, val := range entry.Metadata {
			if strings.Contains(strings.ToLower(key), "code") || strings.Contains(strings.ToLower(key), "otp_secret") {
				t.Fatalf("audit metadata must never contain codes: %v", entry.Metadata)
			}
			if s, ok := val.(string); ok && sixDigitRe.MatchString(s) {
				t.Fatalf("audit metadata value looks like an OTP: %v", entry.Metadata)
			}
		}
	}
	// auth.login is recorded in the space that was active at sign-in (personal);
	// everything done inside the team space lands in the team's audit trail.
	for _, want := range []string{"space.create", "space.update", "member.add", "member.update", "member.remove"} {
		if counts[want] == 0 {
			t.Fatalf("audit trail missing %q; got %v", want, counts)
		}
	}
	if strings.Contains(string(ownerRes.Raw), `"code"`) || strings.Contains(string(ownerRes.Raw), `"otp"`) {
		t.Fatalf("audit response contains a code/otp field: %s", ownerRes.Raw)
	}
	// member.add metadata carries email+role but never secrets.
	for _, entry := range page.Items {
		if entry.Action == "member.add" {
			if entry.ResourceType != "member" || entry.ResourceID != pMember.User.ID && entry.ResourceID != pAdmin.User.ID {
				t.Fatalf("member.add audit entry = %+v", entry)
			}
			if entry.Metadata["email"] == nil || entry.Metadata["role"] == nil {
				t.Fatalf("member.add metadata = %v", entry.Metadata)
			}
		}
		if entry.Action == "space.update" && entry.Metadata["name"] != "审计空间 2" {
			t.Fatalf("space.update metadata = %v", entry.Metadata)
		}
	}
	// Pagination: limit=1 returns the newest entry and total is unchanged.
	res = owner.get("/api/v1/audit-logs?limit=1&offset=0").expectStatus(t, http.StatusOK)
	var one struct {
		Items  []domain.AuditLog `json:"items"`
		Total  int               `json:"total"`
		Limit  int               `json:"limit"`
		Offset int               `json:"offset"`
	}
	res.decode(t, &one)
	if len(one.Items) != 1 || one.Total != page.Total || one.Limit != 1 || one.Offset != 0 {
		t.Fatalf("audit pagination = %+v", one)
	}
	// Audit logs are scoped to the active space: the personal space only has
	// the auth.login entry.
	p := h.switchSpace(owner, pOwner.ActiveSpaceID)
	if p.ActiveSpaceID != pOwner.ActiveSpaceID {
		t.Fatalf("could not switch back to personal")
	}
	res = owner.get("/api/v1/audit-logs").expectStatus(t, http.StatusOK)
	var personalLogs struct {
		Items []domain.AuditLog `json:"items"`
		Total int               `json:"total"`
	}
	res.decode(t, &personalLogs)
	if personalLogs.Total != 1 || personalLogs.Items[0].Action != "auth.login" {
		t.Fatalf("personal audit logs = %+v", personalLogs)
	}
}

// TestSpaceLimit enforces 20 spaces per user (personal + team).
func TestSpaceLimit(t *testing.T) {
	h := newHarness(t)
	c, _ := h.login("limit@university.edu", "上限")
	// 1 personal + 19 team = 20 allowed; the next create is rejected.
	for i := 0; i < 19; i++ {
		res := c.post("/api/v1/spaces", map[string]string{"name": fmt.Sprintf("团队空间 %d", i+1)})
		if res.Status != http.StatusCreated {
			t.Fatalf("create #%d: status %d body %s", i+1, res.Status, res.Raw)
		}
	}
	res := c.post("/api/v1/spaces", map[string]string{"name": "超出上限"})
	body := res.expectError(t, http.StatusPaymentRequired, "quota_exceeded")
	if !strings.Contains(body.Message, "20") {
		t.Fatalf("limit message = %q", body.Message)
	}
	// Validation errors do not consume the limit.
	if got := len(h.me(c).Spaces); got != 20 {
		t.Fatalf("spaces count = %d, want 20", got)
	}
	// Empty name is a 400 validation_error.
	c.post("/api/v1/spaces", map[string]string{"name": "  "}).expectError(t, http.StatusBadRequest, "validation_error")
	c.post("/api/v1/spaces", map[string]string{"name": strings.Repeat("空", 81)}).expectError(t, http.StatusBadRequest, "validation_error")
}
