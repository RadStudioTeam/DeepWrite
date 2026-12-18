package memory_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo"
	"deepwrite/api/internal/repo/memory"
	"deepwrite/api/internal/repo/testutil"
)

// TestMemoryStoreSuite runs the shared Store behaviour suite against the
// in-memory store. The Postgres integration test runs the exact same suite.
func TestMemoryStoreSuite(t *testing.T) {
	testutil.Suite(t, func(t *testing.T) repo.Store { return memory.New() })
}

func TestMemoryPing(t *testing.T) {
	st := memory.New()
	if err := st.Ping(context.Background()); err != nil {
		t.Fatalf("Ping: %v", err)
	}
}

func ctxbg() context.Context { return context.Background() }

func TestConcurrentUpdateDocument(t *testing.T) {
	st := memory.New()
	ctx := ctxbg()
	base := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	user := &domain.User{ID: "u1", Email: "u1@example.test", Name: "U1", CreatedAt: base}
	space := &domain.Space{ID: "s1", Name: "S1", Kind: domain.SpaceKindPersonal, Plan: domain.PlanFree, CreatedBy: user.ID, CreatedAt: base}
	if err := st.CreateUserWithSpace(ctx, user, space, &domain.Membership{SpaceID: space.ID, UserID: user.ID, Role: domain.RoleOwner, CreatedAt: base}); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	doc := &domain.Document{ID: "d1", SpaceID: space.ID, Title: "D", ContentMD: "v1", WordCount: 1, Version: 1, CreatedBy: user.ID, UpdatedBy: user.ID, CreatedAt: base, UpdatedAt: base}
	if err := st.CreateDocumentWithVersion(ctx, doc, &domain.DocumentVersion{DocumentID: doc.ID, Version: 1, Title: "D", ContentMD: "v1", WordCount: 1, CreatedBy: user.ID, CreatedAt: base}); err != nil {
		t.Fatalf("create doc: %v", err)
	}

	const writers = 16
	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make(chan error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			d := *doc
			d.ContentMD = "v2"
			d.Version = 2
			d.UpdatedAt = base.Add(time.Duration(i+1) * time.Second)
			v := &domain.DocumentVersion{DocumentID: doc.ID, Version: 2, Title: "D", ContentMD: "v2", WordCount: 1, CreatedBy: user.ID, CreatedAt: d.UpdatedAt}
			results <- st.UpdateDocument(ctx, &d, v)
		}(i)
	}
	close(start)
	wg.Wait()
	close(results)

	okCount, conflictCount := 0, 0
	for err := range results {
		switch {
		case err == nil:
			okCount++
		case errors.Is(err, domain.ErrConflict):
			conflictCount++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if okCount != 1 || conflictCount != writers-1 {
		t.Fatalf("got %d successes, %d conflicts; want 1 and %d", okCount, conflictCount, writers-1)
	}
	got, err := st.GetDocument(ctx, space.ID, doc.ID)
	if err != nil {
		t.Fatalf("GetDocument: %v", err)
	}
	if got.Version != 2 || got.ContentMD != "v2" {
		t.Fatalf("document after race: %+v", got)
	}
	versions, total, err := st.ListDocumentVersions(ctx, doc.ID, 50, 0)
	if err != nil {
		t.Fatalf("ListDocumentVersions: %v", err)
	}
	if total != 2 || len(versions) != 2 {
		t.Fatalf("versions after race: total=%d len=%d", total, len(versions))
	}
}

func TestConcurrentUserBootstrap(t *testing.T) {
	st := memory.New()
	ctx := ctxbg()
	base := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)

	const n = 12
	var wg sync.WaitGroup
	start := make(chan struct{})
	type outcome struct {
		user  *domain.User
		space *domain.Space
		err   error
	}
	outcomes := make(chan outcome, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			u := &domain.User{ID: fmt.Sprintf("race-u-%d", i), Email: "same-race@example.test", Name: "R", CreatedAt: base}
			sp := &domain.Space{ID: fmt.Sprintf("race-s-%d", i), Name: "R", Kind: domain.SpaceKindPersonal, Plan: domain.PlanFree, CreatedBy: u.ID, CreatedAt: base}
			mem := &domain.Membership{SpaceID: sp.ID, UserID: u.ID, Role: domain.RoleOwner, CreatedAt: base}
			outcomes <- outcome{user: u, space: sp, err: st.CreateUserWithSpace(ctx, u, sp, mem)}
		}()
	}
	close(start)
	wg.Wait()
	close(outcomes)

	successes := 0
	var winner outcome
	for o := range outcomes {
		switch {
		case o.err == nil:
			successes++
			winner = o
		case errors.Is(o.err, domain.ErrConflict):
			// Losers must not have left a partial user or space behind.
			if _, err := st.GetUserByID(ctx, o.user.ID); !errors.Is(err, domain.ErrNotFound) {
				t.Fatalf("losing bootstrap left a user behind: %v", err)
			}
			if _, err := st.GetSpace(ctx, o.space.ID); !errors.Is(err, domain.ErrNotFound) {
				t.Fatalf("losing bootstrap left a space behind: %v", err)
			}
		default:
			t.Fatalf("unexpected bootstrap error: %v", o.err)
		}
	}
	if successes != 1 {
		t.Fatalf("bootstrap race: %d successes, want 1", successes)
	}
	byEmail, err := st.GetUserByEmail(ctx, "same-race@example.test")
	if err != nil {
		t.Fatalf("GetUserByEmail: %v", err)
	}
	if byEmail.ID != winner.user.ID {
		t.Fatalf("winning user = %s, want %s", byEmail.ID, winner.user.ID)
	}
	members, err := st.ListMembers(ctx, winner.space.ID)
	if err != nil {
		t.Fatalf("ListMembers: %v", err)
	}
	if len(members) != 1 || members[0].UserID != winner.user.ID || members[0].Role != domain.RoleOwner {
		t.Fatalf("winner's members = %+v", members)
	}
}

func TestConcurrentRotateSession(t *testing.T) {
	st := memory.New()
	ctx := ctxbg()
	base := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	user := &domain.User{ID: "u1", Email: "u1@example.test", Name: "U1", CreatedAt: base}
	space := &domain.Space{ID: "s1", Name: "S1", Kind: domain.SpaceKindPersonal, Plan: domain.PlanFree, CreatedBy: user.ID, CreatedAt: base}
	if err := st.CreateUserWithSpace(ctx, user, space, &domain.Membership{SpaceID: space.ID, UserID: user.ID, Role: domain.RoleOwner, CreatedAt: base}); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	old := &domain.Session{ID: "sess-old", UserID: user.ID, ActiveSpaceID: space.ID, TokenHash: "hash-old", ExpiresAt: base.Add(24 * time.Hour), CreatedAt: base}
	if err := st.CreateSession(ctx, old); err != nil {
		t.Fatalf("create session: %v", err)
	}

	const n = 12
	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make(chan error, n)
	nexts := make([]*domain.Session, n)
	for i := 0; i < n; i++ {
		next := &domain.Session{ID: "sess-next-" + string(rune('a'+i)), UserID: user.ID, ActiveSpaceID: space.ID, TokenHash: "hash-next-" + string(rune('a'+i)), ExpiresAt: base.Add(48 * time.Hour), CreatedAt: base.Add(time.Duration(i+1) * time.Second)}
		nexts[i] = next
		wg.Add(1)
		go func(next *domain.Session) {
			defer wg.Done()
			<-start
			results <- st.RotateSession(ctx, old.ID, next)
		}(next)
	}
	close(start)
	wg.Wait()
	close(results)

	successes, conflicts := 0, 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, domain.ErrConflict):
			conflicts++
		default:
			t.Fatalf("unexpected rotate error: %v", err)
		}
	}
	if successes != 1 || conflicts != n-1 {
		t.Fatalf("rotate race: %d successes, %d conflicts; want 1 and %d", successes, conflicts, n-1)
	}
	oldNow, err := st.GetSessionByTokenHash(ctx, old.TokenHash)
	if err != nil {
		t.Fatalf("old session: %v", err)
	}
	if oldNow.RevokedAt == nil {
		t.Fatal("old session was not revoked")
	}
	inserted := 0
	for _, next := range nexts {
		if _, err := st.GetSessionByTokenHash(ctx, next.TokenHash); err == nil {
			inserted++
		} else if !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("lookup next: %v", err)
		}
	}
	if inserted != 1 {
		t.Fatalf("rotate race inserted %d next sessions, want 1", inserted)
	}
}

func TestConcurrentMessagesAndSessionTouches(t *testing.T) {
	st := memory.New()
	ctx := ctxbg()
	base := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	user := &domain.User{ID: "u1", Email: "u1@example.test", Name: "U1", CreatedAt: base}
	space := &domain.Space{ID: "s1", Name: "S1", Kind: domain.SpaceKindPersonal, Plan: domain.PlanFree, CreatedBy: user.ID, CreatedAt: base}
	if err := st.CreateUserWithSpace(ctx, user, space, &domain.Membership{SpaceID: space.ID, UserID: user.ID, Role: domain.RoleOwner, CreatedAt: base}); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	conv := &domain.Conversation{ID: "c1", SpaceID: space.ID, UserID: user.ID, Title: "C", CreatedAt: base, UpdatedAt: base}
	if err := st.CreateConversation(ctx, conv); err != nil {
		t.Fatalf("create conversation: %v", err)
	}

	const n = 25
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			m := &domain.Message{ID: fmt.Sprintf("m-%d", i), ConversationID: conv.ID, Role: domain.RoleUser, Content: "hello", CreatedAt: base.Add(time.Duration(i+1) * time.Second)}
			errs <- st.CreateMessage(ctx, m)
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent CreateMessage: %v", err)
		}
	}
	msgs, err := st.ListMessages(ctx, conv.ID)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	if len(msgs) != n {
		t.Fatalf("ListMessages len = %d, want %d", len(msgs), n)
	}
	for i := 1; i < len(msgs); i++ {
		if msgs[i].CreatedAt.Before(msgs[i-1].CreatedAt) {
			t.Fatalf("messages not ascending: %v then %v", msgs[i-1].CreatedAt, msgs[i].CreatedAt)
		}
	}
	gotConv, err := st.GetConversation(ctx, space.ID, conv.ID)
	if err != nil {
		t.Fatalf("GetConversation: %v", err)
	}
	if gotConv.MessageCount != n {
		t.Fatalf("MessageCount = %d, want %d", gotConv.MessageCount, n)
	}
}

func TestConcurrentReplaceAndSearch(t *testing.T) {
	st := memory.New()
	ctx := ctxbg()
	base := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	user := &domain.User{ID: "u1", Email: "u1@example.test", Name: "U1", CreatedAt: base}
	space := &domain.Space{ID: "s1", Name: "S1", Kind: domain.SpaceKindPersonal, Plan: domain.PlanFree, CreatedBy: user.ID, CreatedAt: base}
	if err := st.CreateUserWithSpace(ctx, user, space, &domain.Membership{SpaceID: space.ID, UserID: user.ID, Role: domain.RoleOwner, CreatedAt: base}); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	kb := &domain.KnowledgeBase{ID: "kb1", SpaceID: space.ID, Name: "KB", CreatedBy: user.ID, CreatedAt: base, UpdatedAt: base}
	if err := st.CreateKnowledgeBase(ctx, kb); err != nil {
		t.Fatalf("create kb: %v", err)
	}
	src := &domain.Source{ID: "src1", KBID: kb.ID, SpaceID: space.ID, Type: domain.SourceTypeNote, Title: "S", URI: "note://s", Status: domain.SourceReady, CreatedAt: base, UpdatedAt: base}
	if err := st.CreateSource(ctx, src); err != nil {
		t.Fatalf("create source: %v", err)
	}

	const writers = 10
	const readers = 8
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make(chan error, writers+readers)
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			<-start
			chunks := []domain.Chunk{
				{ID: "w-" + string(rune('a'+w)) + "-0", Ordinal: 0, Content: "writer", Embedding: []float32{1, 0, 0}},
				{ID: "w-" + string(rune('a'+w)) + "-1", Ordinal: 1, Content: "writer", Embedding: []float32{0, 1, 0}},
			}
			errs <- st.ReplaceSourceChunks(ctx, space.ID, kb.ID, src.ID, chunks)
		}(w)
	}
	for r := 0; r < readers; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < 50; i++ {
				if _, err := st.SearchChunks(ctx, space.ID, nil, []float32{1, 0, 0}, 5); err != nil {
					errs <- err
					return
				}
				if _, err := st.GetKnowledgeBase(ctx, space.ID, kb.ID); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent replace/search: %v", err)
		}
	}

	gotKB, err := st.GetKnowledgeBase(ctx, space.ID, kb.ID)
	if err != nil {
		t.Fatalf("GetKnowledgeBase: %v", err)
	}
	if gotKB.ChunkCount != 2 {
		t.Fatalf("ChunkCount after concurrent replaces = %d, want 2", gotKB.ChunkCount)
	}
	results, err := st.SearchChunks(ctx, space.ID, nil, []float32{1, 0, 0}, 10)
	if err != nil {
		t.Fatalf("SearchChunks: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("search after concurrent replaces = %d chunks, want 2", len(results))
	}
	// Both surviving chunks must come from the same (last) writer.
	if results[0].ID[:3] != results[1].ID[:3] {
		t.Fatalf("search returned chunks from different writers: %s, %s", results[0].ID, results[1].ID)
	}
}

// TestDefensiveCopies checks that mutating values returned by the memory store
// never changes stored state.
func TestDefensiveCopies(t *testing.T) {
	st := memory.New()
	ctx := ctxbg()
	base := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	user := &domain.User{ID: "u1", Email: "u1@example.test", Name: "U1", CreatedAt: base}
	space := &domain.Space{ID: "s1", Name: "S1", Kind: domain.SpaceKindPersonal, Plan: domain.PlanFree, CreatedBy: user.ID, CreatedAt: base}
	if err := st.CreateUserWithSpace(ctx, user, space, &domain.Membership{SpaceID: space.ID, UserID: user.ID, Role: domain.RoleOwner, CreatedAt: base}); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	doc := &domain.Document{ID: "d1", SpaceID: space.ID, Title: "D", ContentMD: "md", ContentJSON: json.RawMessage(`{"a":1}`), Version: 1, CreatedBy: user.ID, UpdatedBy: user.ID, CreatedAt: base, UpdatedAt: base}
	if err := st.CreateDocumentWithVersion(ctx, doc, &domain.DocumentVersion{DocumentID: doc.ID, Version: 1, Title: "D", ContentMD: "md", ContentJSON: json.RawMessage(`{"a":1}`), CreatedBy: user.ID, CreatedAt: base}); err != nil {
		t.Fatalf("create doc: %v", err)
	}
	run := &domain.Run{ID: "r1", SpaceID: space.ID, UserID: user.ID, Kind: domain.RunKindCompose, Status: domain.RunRunning, InputSnapshot: json.RawMessage(`{"in":1}`), Trace: []domain.TraceSpan{{Name: "x", Attributes: map[string]any{"k": 1}}}, CreatedAt: base}
	if err := st.CreateRun(ctx, run); err != nil {
		t.Fatalf("create run: %v", err)
	}
	if err := st.CreateAuditLog(ctx, &domain.AuditLog{ID: "a1", SpaceID: space.ID, UserID: user.ID, Action: "x", Metadata: map[string]any{"n": 1}, CreatedAt: base}); err != nil {
		t.Fatalf("create audit: %v", err)
	}

	// Mutate everything returned.
	gotUser, _ := st.GetUserByID(ctx, user.ID)
	gotUser.Name = "MUTATED"
	gotDoc, _ := st.GetDocument(ctx, space.ID, doc.ID)
	gotDoc.Title = "MUTATED"
	gotDoc.ContentJSON[0] = 'X'
	gotVer, _ := st.GetDocumentVersion(ctx, doc.ID, 1)
	gotVer.ContentMD = "MUTATED"
	gotVer.ContentJSON[0] = 'Y'
	gotRun, _ := st.GetRun(ctx, space.ID, run.ID)
	gotRun.Status = "MUTATED"
	gotRun.InputSnapshot[0] = 'Z'
	gotRun.Trace[0].Name = "MUTATED"
	gotRun.Trace[0].Attributes["k"] = 99
	logs, _, _ := st.ListAuditLogs(ctx, space.ID, 10, 0)
	if len(logs) != 1 {
		t.Fatalf("audit logs len = %d", len(logs))
	}
	logs[0].Metadata["n"] = 99

	// Re-read: nothing changed.
	user2, _ := st.GetUserByID(ctx, user.ID)
	if user2.Name != "U1" {
		t.Fatalf("user mutated through returned pointer: %q", user2.Name)
	}
	doc2, _ := st.GetDocument(ctx, space.ID, doc.ID)
	if doc2.Title != "D" || string(doc2.ContentJSON) != `{"a":1}` {
		t.Fatalf("document mutated through returned value: %q %s", doc2.Title, doc2.ContentJSON)
	}
	ver2, _ := st.GetDocumentVersion(ctx, doc.ID, 1)
	if ver2.ContentMD != "md" || string(ver2.ContentJSON) != `{"a":1}` {
		t.Fatalf("version mutated through returned value: %q %s", ver2.ContentMD, ver2.ContentJSON)
	}
	run2, _ := st.GetRun(ctx, space.ID, run.ID)
	if run2.Status != domain.RunRunning || string(run2.InputSnapshot) != `{"in":1}` || run2.Trace[0].Name != "x" || run2.Trace[0].Attributes["k"] != float64(1) {
		t.Fatalf("run mutated through returned value: %+v", run2)
	}
	logs2, _, _ := st.ListAuditLogs(ctx, space.ID, 10, 0)
	if logs2[0].Metadata["n"] != float64(1) {
		t.Fatalf("audit metadata mutated through returned map: %#v", logs2[0].Metadata)
	}
}
