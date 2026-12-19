// Package testutil holds the shared repo.Store behaviour suite that both the
// memory and postgres implementations run, so their semantics stay identical.
package testutil

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo"
)

// Suite runs the shared Store behaviour suite. newStore is called once per
// subtest and must return an isolated, empty store (a fresh memory store, or a
// truncated Postgres database). Tests create their own uniquely identified
// users/spaces and never depend on data from other subtests.
func Suite(t *testing.T, newStore func(t *testing.T) repo.Store) {
	t.Helper()
	cases := []struct {
		name string
		fn   func(*testing.T, func(*testing.T) repo.Store)
	}{
		{"Users", testUsers},
		{"SpacesAndMembers", testSpacesAndMembers},
		{"Sessions", testSessions},
		{"Documents", testDocuments},
		{"References", testReferences},
		{"KnowledgeBases", testKnowledgeBases},
		{"SearchChunks", testSearchChunks},
		{"Conversations", testConversations},
		{"Runs", testRuns},
		{"UsageSummary", testUsageSummary},
		{"AuditLogs", testAuditLogs},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) { tc.fn(t, newStore) })
	}
}

const scoreTolerance = 1e-4

func ctx() context.Context { return context.Background() }

func uid() string { return uuid.NewString() }

// baseTS is a fixed, microsecond-aligned instant so timestamps round-trip
// exactly through PostgreSQL's timestamptz precision.
func baseTS() time.Time { return time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC) }

func at(seconds int) time.Time {
	return baseTS().Add(time.Duration(seconds) * time.Second)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func mustErr(t *testing.T, err, want error) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error %v, got nil", want)
	}
	if !errors.Is(err, want) {
		t.Fatalf("expected error %v, got %v", want, err)
	}
}

// mustFail asserts the call failed (any error), for inputs rejected by the
// enum checks (both stores return domain.ErrConflict for those).
func mustFail(t *testing.T, err error, what string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: expected an error, got nil", what)
	}
}

func mustJSONEqual(t *testing.T, got, want any, what string) {
	t.Helper()
	gb, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("%s: marshal got: %v", what, err)
	}
	wb, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("%s: marshal want: %v", what, err)
	}
	var gv, wv any
	if err := json.Unmarshal(gb, &gv); err != nil {
		t.Fatalf("%s: unmarshal got: %v", what, err)
	}
	if err := json.Unmarshal(wb, &wv); err != nil {
		t.Fatalf("%s: unmarshal want: %v", what, err)
	}
	if !reflect.DeepEqual(gv, wv) {
		t.Fatalf("%s: JSON mismatch\n got: %s\nwant: %s", what, gb, wb)
	}
}

func rawJSON(s string) json.RawMessage { return json.RawMessage(s) }

func containsAll(t *testing.T, haystack string, needles ...string) {
	t.Helper()
	for _, n := range needles {
		if !strings.Contains(haystack, n) {
			t.Fatalf("expected %q to contain %q", haystack, n)
		}
	}
}

func containsNone(t *testing.T, haystack string, needles ...string) {
	t.Helper()
	for _, n := range needles {
		if strings.Contains(haystack, n) {
			t.Fatalf("expected %q NOT to contain %q", haystack, n)
		}
	}
}

func runeLen(s string) int { return len([]rune(s)) }

// ws is a bootstrapped user + personal space.
type ws struct {
	user  *domain.User
	space *domain.Space
}

// bootstrap creates a user with a personal space and owner membership, all
// with the supplied timestamp.
func bootstrap(t *testing.T, st repo.Store, prefix string, created time.Time) ws {
	t.Helper()
	u := &domain.User{ID: uid(), Email: prefix + "-" + uid() + "@example.test", Name: prefix, CreatedAt: created}
	sp := &domain.Space{ID: uid(), Name: prefix + " space", Kind: domain.SpaceKindPersonal, Plan: domain.PlanFree, CreatedBy: u.ID, CreatedAt: created}
	mem := &domain.Membership{SpaceID: sp.ID, UserID: u.ID, Role: domain.RoleOwner, CreatedAt: created}
	must(t, st.CreateUserWithSpace(ctx(), u, sp, mem))
	return ws{user: u, space: sp}
}

// teamSpace creates a team space owned by owner, with the owner membership.
func teamSpace(t *testing.T, st repo.Store, owner *domain.User, name string, created time.Time) *domain.Space {
	t.Helper()
	sp := &domain.Space{ID: uid(), Name: name, Kind: domain.SpaceKindTeam, Plan: domain.PlanFree, CreatedBy: owner.ID, CreatedAt: created}
	must(t, st.CreateSpace(ctx(), sp))
	must(t, st.AddMembership(ctx(), &domain.Membership{SpaceID: sp.ID, UserID: owner.ID, Role: domain.RoleOwner, CreatedAt: created}))
	return sp
}

// createDoc inserts a document with its initial version snapshot.
func createDoc(t *testing.T, st repo.Store, spaceID, userID, title, contentMD string, created, updated time.Time) *domain.Document {
	t.Helper()
	doc := &domain.Document{
		ID: uid(), SpaceID: spaceID, Title: title, ContentMD: contentMD, WordCount: len([]rune(contentMD)),
		Version: 1, CreatedBy: userID, UpdatedBy: userID, CreatedAt: created, UpdatedAt: updated,
	}
	ver := &domain.DocumentVersion{
		DocumentID: doc.ID, Version: 1, Title: title, ContentMD: contentMD, WordCount: doc.WordCount,
		Label: "initial", CreatedBy: userID, CreatedAt: created,
	}
	must(t, st.CreateDocumentWithVersion(ctx(), doc, ver))
	return doc
}

// createKB inserts a knowledge base.
func createKB(t *testing.T, st repo.Store, spaceID, userID, name string, created time.Time) *domain.KnowledgeBase {
	t.Helper()
	kb := &domain.KnowledgeBase{ID: uid(), SpaceID: spaceID, Name: name, Description: name + " description", CreatedBy: userID, CreatedAt: created, UpdatedAt: created}
	must(t, st.CreateKnowledgeBase(ctx(), kb))
	return kb
}

// createSource inserts a note source inside a KB.
func createSource(t *testing.T, st repo.Store, spaceID, kbID, title, status string, created time.Time) *domain.Source {
	t.Helper()
	src := &domain.Source{
		ID: uid(), KBID: kbID, SpaceID: spaceID, Type: domain.SourceTypeNote, Title: title,
		URI: "note://" + title, Status: status, MimeType: "text/markdown", SizeBytes: 42,
		CreatedAt: created, UpdatedAt: created,
	}
	must(t, st.CreateSource(ctx(), src))
	return src
}
