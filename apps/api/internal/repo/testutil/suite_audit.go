package testutil

import (
	"testing"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo"
)

func testAuditLogs(t *testing.T, newStore func(*testing.T) repo.Store) {
	st := newStore(t)
	w := bootstrap(t, st, "audit", at(0))
	other := bootstrap(t, st, "audit-other", at(0))

	a1 := &domain.AuditLog{
		ID: uid(), SpaceID: w.space.ID, UserID: w.user.ID, Action: "document.create",
		ResourceType: "document", ResourceID: "doc-1",
		Metadata: map[string]any{"n": 2, "ok": true, "title": "x"}, IP: "127.0.0.1", CreatedAt: at(10),
	}
	a2 := &domain.AuditLog{
		ID: uid(), SpaceID: w.space.ID, UserID: w.user.ID, Action: "document.update",
		ResourceType: "document", ResourceID: "doc-1", IP: "127.0.0.2", CreatedAt: at(20),
	}
	a3 := &domain.AuditLog{
		ID: uid(), SpaceID: w.space.ID, UserID: other.user.ID, Action: "member.add",
		ResourceType: "member", ResourceID: other.user.ID, Metadata: map[string]any{}, IP: "127.0.0.3", CreatedAt: at(15),
	}
	// Audit rows may be system-generated: empty user id is allowed and joins to
	// an empty email.
	a4 := &domain.AuditLog{
		ID: uid(), SpaceID: w.space.ID, UserID: "", Action: "system.event",
		ResourceType: "system", ResourceID: "sys", IP: "", CreatedAt: at(30),
	}
	aOther := &domain.AuditLog{
		ID: uid(), SpaceID: other.space.ID, UserID: other.user.ID, Action: "kb.create",
		ResourceType: "knowledge_base", ResourceID: "kb-1", CreatedAt: at(100),
	}
	for _, a := range []*domain.AuditLog{a1, a2, a3, a4, aOther} {
		must(t, st.CreateAuditLog(ctx(), a))
	}

	// Newest first; UserEmail joined; metadata decoded; nil/empty metadata -> nil.
	logs, total, err := st.ListAuditLogs(ctx(), w.space.ID, 10, 0)
	must(t, err)
	if total != 4 || len(logs) != 4 {
		t.Fatalf("ListAuditLogs: total=%d len=%d", total, len(logs))
	}
	wantIDs := []string{a4.ID, a2.ID, a3.ID, a1.ID}
	for i, id := range wantIDs {
		if logs[i].ID != id {
			t.Fatalf("audit order[%d] = %s, want %s", i, logs[i].ID, id)
		}
	}
	full := logs[3]
	if full.Action != "document.create" || full.ResourceType != "document" || full.ResourceID != "doc-1" ||
		full.UserID != w.user.ID || full.UserEmail != w.user.Email || full.IP != "127.0.0.1" ||
		!full.CreatedAt.Equal(at(10)) || full.SpaceID != w.space.ID {
		t.Fatalf("audit entry fields: %+v", full)
	}
	mustJSONEqual(t, full.Metadata, a1.Metadata, "audit metadata")
	if m, ok := full.Metadata["n"].(float64); !ok || m != 2 {
		t.Fatalf("audit metadata number not decoded as float64: %#v", full.Metadata["n"])
	}
	if logs[2].UserID != other.user.ID || logs[2].UserEmail != other.user.Email {
		t.Fatalf("other user's audit join: %+v", logs[2])
	}
	if logs[2].Metadata != nil {
		t.Fatalf("empty metadata should round-trip as nil, got %#v", logs[2].Metadata)
	}
	if logs[1].Metadata != nil {
		t.Fatalf("nil metadata should stay nil, got %#v", logs[1].Metadata)
	}
	if logs[0].UserID != "" || logs[0].UserEmail != "" || logs[0].IP != "" || logs[0].Action != "system.event" {
		t.Fatalf("system audit entry: %+v", logs[0])
	}

	// Pagination and total.
	p1, total, err := st.ListAuditLogs(ctx(), w.space.ID, 2, 0)
	must(t, err)
	if total != 4 || len(p1) != 2 || p1[0].ID != a4.ID || p1[1].ID != a2.ID {
		t.Fatalf("audit page1: total=%d %+v", total, p1)
	}
	p2, total, err := st.ListAuditLogs(ctx(), w.space.ID, 2, 2)
	must(t, err)
	if total != 4 || len(p2) != 2 || p2[0].ID != a3.ID || p2[1].ID != a1.ID {
		t.Fatalf("audit page2: total=%d %+v", total, p2)
	}
	pEnd, total, err := st.ListAuditLogs(ctx(), w.space.ID, 2, 10)
	must(t, err)
	if total != 4 || len(pEnd) != 0 || pEnd == nil {
		t.Fatalf("audit page beyond end: total=%d %#v", total, pEnd)
	}
	all, total, err := st.ListAuditLogs(ctx(), w.space.ID, 0, 0)
	must(t, err)
	if total != 4 || len(all) != 4 {
		t.Fatalf("audit limit<=0 should mean no limit: total=%d len=%d", total, len(all))
	}

	// Scoping: other space only sees its own log.
	otherLogs, total, err := st.ListAuditLogs(ctx(), other.space.ID, 10, 0)
	must(t, err)
	if total != 1 || len(otherLogs) != 1 || otherLogs[0].ID != aOther.ID || otherLogs[0].UserEmail != other.user.Email {
		t.Fatalf("other space audit logs: total=%d %+v", total, otherLogs)
	}

	// CreateAuditLog validation: duplicate id, missing space, unknown user;
	// zero CreatedAt filled; empty user allowed.
	dup := *a1
	dup.CreatedAt = at(11)
	mustErr(t, st.CreateAuditLog(ctx(), &dup), domain.ErrConflict)
	mustErr(t, st.CreateAuditLog(ctx(), &domain.AuditLog{ID: uid(), SpaceID: uid(), UserID: w.user.ID, Action: "x", CreatedAt: at(11)}), domain.ErrNotFound)
	mustErr(t, st.CreateAuditLog(ctx(), &domain.AuditLog{ID: uid(), SpaceID: w.space.ID, UserID: uid(), Action: "x", CreatedAt: at(11)}), domain.ErrNotFound)

	filled := &domain.AuditLog{ID: uid(), SpaceID: other.space.ID, UserID: w.user.ID, Action: "auth.login", ResourceType: "session", ResourceID: "sess-1"}
	must(t, st.CreateAuditLog(ctx(), filled))
	if filled.CreatedAt.IsZero() {
		t.Fatal("CreateAuditLog did not fill zero CreatedAt")
	}
	otherLogs, total, err = st.ListAuditLogs(ctx(), other.space.ID, 10, 0)
	must(t, err)
	if total != 2 || len(otherLogs) != 2 || otherLogs[0].ID != filled.ID || otherLogs[0].UserEmail != w.user.Email {
		t.Fatalf("other space audit logs after insert: total=%d %+v", total, otherLogs)
	}
}
