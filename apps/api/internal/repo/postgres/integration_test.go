package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo"
	"deepwrite/api/internal/repo/testutil"
)

// These are real PostgreSQL integration tests. They are skipped unless
// TEST_DATABASE_URL is set, e.g.
//
//	TEST_DATABASE_URL='postgres://deepwrite:deepwrite@127.0.0.1:5432/deepwrite?sslmode=disable' \
//	  go test -race ./internal/repo/...
//
// The tests run the embedded migrations and TRUNCATE every application table
// before each shared-suite subtest, so point TEST_DATABASE_URL at a database
// that contains no data you care about (the local dev DB is fine; it is
// disposable).
func testDatabaseURL(t *testing.T) string {
	t.Helper()
	url := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping PostgreSQL integration tests")
	}
	return url
}

// appTables lists every table created by the migrations (schema_migrations is
// intentionally excluded and never truncated).
var appTables = []string{
	"audit_logs", "billing_usage", "runs", "messages", "conversations",
	"reference_items", "embeddings", "chunks", "kb_sources", "knowledge_bases",
	"document_versions", "documents", "sessions", "memberships", "spaces", "users",
}

func truncateAll(t *testing.T, ctx context.Context, st *Store) {
	t.Helper()
	// One TRUNCATE statement for all tables (CASCADE handles FK order).
	if _, err := st.pool.Exec(ctx, "TRUNCATE TABLE "+strings.Join(appTables, ", ")+" RESTART IDENTITY CASCADE"); err != nil {
		t.Fatalf("truncate tables: %v", err)
	}
}

func newTestStore(t *testing.T, ctx context.Context) *Store {
	t.Helper()
	url := testDatabaseURL(t)
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	st, err := Open(ctx, url)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return st
}

// TestPostgresStoreSuite runs the shared Store behaviour suite against real
// PostgreSQL (the same suite the memory store runs).
func TestPostgresStoreSuite(t *testing.T) {
	ctx := context.Background()
	url := testDatabaseURL(t)
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	st, err := Open(ctx, url)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()
	if err := st.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	testutil.Suite(t, func(t *testing.T) repo.Store {
		truncateAll(t, ctx, st)
		return st
	})
}

// TestMigrateIdempotent checks that Migrate can run repeatedly and that
// schema_migrations records one version + checksum per embedded migration.
func TestMigrateIdempotent(t *testing.T) {
	ctx := context.Background()
	url := testDatabaseURL(t)
	for i := 0; i < 3; i++ {
		if err := Migrate(ctx, url); err != nil {
			t.Fatalf("Migrate run %d: %v", i+1, err)
		}
	}
	st, err := Open(ctx, url)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()
	var versions int
	var badChecksums int
	if err := st.pool.QueryRow(ctx,
		`SELECT count(*), count(*) FILTER (WHERE checksum !~ '^[0-9a-f]{64}$') FROM schema_migrations`).
		Scan(&versions, &badChecksums); err != nil {
		t.Fatalf("read schema_migrations: %v", err)
	}
	if versions == 0 {
		t.Fatal("expected at least one applied migration")
	}
	if badChecksums != 0 {
		t.Fatalf("schema_migrations has %d malformed checksums", badChecksums)
	}
}

// TestMigrateConcurrent checks that several processes (here goroutines with
// separate connections) can race Migrate without double-applying.
func TestMigrateConcurrent(t *testing.T) {
	ctx := context.Background()
	url := testDatabaseURL(t)
	// Ensure the DB is migrated first so the concurrent callers are all no-ops
	// except possibly one. (A schema that already has 0001 applied is the
	// realistic startup case.)
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("initial Migrate: %v", err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- Migrate(ctx, url)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Migrate: %v", err)
		}
	}
}

// TestSearchPgvector exercises pgvector end to end on PostgreSQL: cosine
// ordering, score = 1 - cosine distance, dimension filtering, ready-source
// filtering, zero-vector exclusion, KB filtering, limit, and that embeddings
// are not returned.
func TestSearchPgvector(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t, ctx)
	defer st.Close()
	truncateAll(t, ctx, st)

	base := time.Date(2026, 2, 1, 9, 0, 0, 0, time.UTC)
	user := &domain.User{ID: "pg-user-1", Email: "pg-user-1@example.test", Name: "PG", CreatedAt: base}
	space := &domain.Space{ID: "pg-space-1", Name: "PG Space", Kind: domain.SpaceKindPersonal, Plan: domain.PlanFree, CreatedBy: user.ID, CreatedAt: base}
	mem := &domain.Membership{SpaceID: space.ID, UserID: user.ID, Role: domain.RoleOwner, CreatedAt: base}
	if err := st.CreateUserWithSpace(ctx, user, space, mem); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	kb1 := &domain.KnowledgeBase{ID: "pg-kb-1", SpaceID: space.ID, Name: "KB1", CreatedBy: user.ID, CreatedAt: base, UpdatedAt: base}
	kb2 := &domain.KnowledgeBase{ID: "pg-kb-2", SpaceID: space.ID, Name: "KB2", CreatedBy: user.ID, CreatedAt: base.Add(time.Second), UpdatedAt: base.Add(time.Second)}
	for _, kb := range []*domain.KnowledgeBase{kb1, kb2} {
		if err := st.CreateKnowledgeBase(ctx, kb); err != nil {
			t.Fatalf("create kb: %v", err)
		}
	}
	src1 := &domain.Source{ID: "pg-src-1", KBID: kb1.ID, SpaceID: space.ID, Type: domain.SourceTypeNote, Title: "Source One", URI: "notes://one", Status: domain.SourcePending, CreatedAt: base, UpdatedAt: base}
	src2 := &domain.Source{ID: "pg-src-2", KBID: kb2.ID, SpaceID: space.ID, Type: domain.SourceTypeURL, Title: "Source Two", URI: "https://example.test/two", Status: domain.SourceReady, CreatedAt: base, UpdatedAt: base}
	for _, src := range []*domain.Source{src1, src2} {
		if err := st.CreateSource(ctx, src); err != nil {
			t.Fatalf("create source: %v", err)
		}
	}
	// Chunks in src1: dim 3; src1 is pending so none should be searchable yet.
	src1Chunks := []domain.Chunk{
		{ID: "pg-c-a", Ordinal: 0, Content: "alpha", TokenCount: 2, Embedding: []float32{1, 0, 0}},
		{ID: "pg-c-b", Ordinal: 1, Content: "beta", TokenCount: 2, Embedding: []float32{0.6, 0.8, 0}},
		{ID: "pg-c-neg", Ordinal: 2, Content: "opposite", TokenCount: 2, Embedding: []float32{-1, 0, 0}},
		{ID: "pg-c-dim2", Ordinal: 3, Content: "dim2", TokenCount: 2, Embedding: []float32{1, 0}},
		{ID: "pg-c-zero", Ordinal: 4, Content: "zero", TokenCount: 2, Embedding: []float32{0, 0, 0}},
	}
	if err := st.ReplaceSourceChunks(ctx, space.ID, kb1.ID, src1.ID, src1Chunks); err != nil {
		t.Fatalf("replace chunks src1: %v", err)
	}
	// src2 ready with one equivalent vector.
	if err := st.ReplaceSourceChunks(ctx, space.ID, kb2.ID, src2.ID, []domain.Chunk{
		{ID: "pg-c-d", Ordinal: 0, Content: "delta", TokenCount: 2, Embedding: []float32{0.8, 0.6, 0}},
	}); err != nil {
		t.Fatalf("replace chunks src2: %v", err)
	}
	// Mark src1 ready.
	src1.Status = domain.SourceReady
	if err := st.UpdateSource(ctx, src1); err != nil {
		t.Fatalf("update source: %v", err)
	}

	got, err := st.SearchChunks(ctx, space.ID, nil, []float32{1, 0, 0}, 10)
	if err != nil {
		t.Fatalf("SearchChunks: %v", err)
	}
	// Expect a(1.0), d(0.8), b(0.6), neg(-1.0); dim2 and zero excluded.
	wantIDs := []string{"pg-c-a", "pg-c-d", "pg-c-b", "pg-c-neg"}
	wantScores := []float64{1, 0.8, 0.6, -1}
	if len(got) != len(wantIDs) {
		t.Fatalf("got %d chunks (%v), want %d", len(got), chunkIDs(got), len(wantIDs))
	}
	for i := range wantIDs {
		if got[i].ID != wantIDs[i] {
			t.Fatalf("result %d id = %q, want %q (all: %v)", i, got[i].ID, wantIDs[i], chunkIDs(got))
		}
		if diff := got[i].Score - wantScores[i]; diff > 1e-4 || diff < -1e-4 {
			t.Fatalf("result %d score = %v, want ~%v", i, got[i].Score, wantScores[i])
		}
		if got[i].Embedding != nil {
			t.Fatalf("result %d leaked embedding", i)
		}
		if got[i].SpaceID != space.ID || got[i].KBID == "" || got[i].SourceID == "" {
			t.Fatalf("result %d missing scope fields: %+v", i, got[i])
		}
	}
	if got[0].SourceTitle != "Source One" || got[0].SourceType != domain.SourceTypeNote || got[0].SourceURI != "notes://one" {
		t.Fatalf("source fields not populated: %+v", got[0])
	}

	// KB filter.
	onlyKB2, err := st.SearchChunks(ctx, space.ID, []string{kb2.ID}, []float32{1, 0, 0}, 10)
	if err != nil {
		t.Fatalf("SearchChunks kb2: %v", err)
	}
	if len(onlyKB2) != 1 || onlyKB2[0].ID != "pg-c-d" {
		t.Fatalf("kb2 filter got %v", chunkIDs(onlyKB2))
	}
	onlyKB1, err := st.SearchChunks(ctx, space.ID, []string{kb1.ID}, []float32{1, 0, 0}, 10)
	if err != nil {
		t.Fatalf("SearchChunks kb1: %v", err)
	}
	if len(onlyKB1) != 3 || onlyKB1[0].ID != "pg-c-a" {
		t.Fatalf("kb1 filter got %v", chunkIDs(onlyKB1))
	}

	// Dimension mismatch => nothing.
	if dimGot, err := st.SearchChunks(ctx, space.ID, nil, []float32{1, 0, 0, 0}, 10); err != nil || len(dimGot) != 0 {
		t.Fatalf("dimension mismatch: got %v, err %v", chunkIDs(dimGot), err)
	}
	// Limit.
	limited, err := st.SearchChunks(ctx, space.ID, nil, []float32{1, 0, 0}, 2)
	if err != nil || len(limited) != 2 || limited[0].ID != "pg-c-a" || limited[1].ID != "pg-c-d" {
		t.Fatalf("limit: got %v, err %v", chunkIDs(limited), err)
	}
	if zero, err := st.SearchChunks(ctx, space.ID, nil, []float32{1, 0, 0}, 0); err != nil || len(zero) != 0 {
		t.Fatalf("limit 0: got %v, err %v", chunkIDs(zero), err)
	}
	// Ready-source filter: flip src1 to failed, its chunks disappear.
	src1.Status = domain.SourceFailed
	if err := st.UpdateSource(ctx, src1); err != nil {
		t.Fatalf("update source failed: %v", err)
	}
	afterFail, err := st.SearchChunks(ctx, space.ID, nil, []float32{1, 0, 0}, 10)
	if err != nil || len(afterFail) != 1 || afterFail[0].ID != "pg-c-d" {
		t.Fatalf("ready-source filter: got %v, err %v", chunkIDs(afterFail), err)
	}
}

func chunkIDs(chunks []domain.Chunk) []string {
	ids := make([]string, 0, len(chunks))
	for _, c := range chunks {
		ids = append(ids, c.ID)
	}
	return ids
}

// TestUpdateDocumentConcurrentWriters checks the optimistic-concurrency rule
// and the unique (document_id, version) constraint against real transactions:
// exactly one of N concurrent content updates wins, the rest return
// domain.ErrConflict, no duplicate version rows exist, and the winning
// document/snapshot state is consistent.
func TestUpdateDocumentConcurrentWriters(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t, ctx)
	defer st.Close()
	truncateAll(t, ctx, st)

	base := time.Date(2026, 2, 1, 9, 0, 0, 0, time.UTC)
	user := &domain.User{ID: "pg-u2", Email: "pg-u2@example.test", Name: "U2", CreatedAt: base}
	space := &domain.Space{ID: "pg-s2", Name: "S2", Kind: domain.SpaceKindPersonal, Plan: domain.PlanFree, CreatedBy: user.ID, CreatedAt: base}
	if err := st.CreateUserWithSpace(ctx, user, space, &domain.Membership{SpaceID: space.ID, UserID: user.ID, Role: domain.RoleOwner, CreatedAt: base}); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	doc := &domain.Document{ID: "pg-doc-1", SpaceID: space.ID, Title: "Doc", ContentMD: "v1", WordCount: 1, Version: 1, CreatedBy: user.ID, UpdatedBy: user.ID, CreatedAt: base, UpdatedAt: base}
	ver := &domain.DocumentVersion{DocumentID: doc.ID, Version: 1, Title: "Doc", ContentMD: "v1", WordCount: 1, CreatedBy: user.ID, CreatedAt: base}
	if err := st.CreateDocumentWithVersion(ctx, doc, ver); err != nil {
		t.Fatalf("create doc: %v", err)
	}

	const writers = 6
	var wg sync.WaitGroup
	results := make(chan error, writers)
	start := make(chan struct{})
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			d := *doc
			d.ContentMD = "v2"
			d.Version = 2
			d.UpdatedAt = base.Add(time.Duration(i+1) * time.Second)
			v := &domain.DocumentVersion{DocumentID: doc.ID, Version: 2, Title: "Doc", ContentMD: "v2", WordCount: 1, CreatedBy: user.ID, CreatedAt: d.UpdatedAt}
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
			t.Fatalf("unexpected concurrent update error: %v", err)
		}
	}
	if okCount != 1 || conflictCount != writers-1 {
		t.Fatalf("concurrent updates: %d succeeded, %d conflicted; want 1 and %d", okCount, conflictCount, writers-1)
	}
	got, err := st.GetDocument(ctx, space.ID, doc.ID)
	if err != nil {
		t.Fatalf("GetDocument: %v", err)
	}
	if got.Version != 2 || got.ContentMD != "v2" {
		t.Fatalf("document after race: version=%d content=%q", got.Version, got.ContentMD)
	}
	versions, total, err := st.ListDocumentVersions(ctx, doc.ID, 50, 0)
	if err != nil {
		t.Fatalf("ListDocumentVersions: %v", err)
	}
	if total != 2 || len(versions) != 2 {
		t.Fatalf("versions after race: total=%d len=%d (%+v)", total, len(versions), versions)
	}
	if versions[0].Version != 2 || versions[1].Version != 1 {
		t.Fatalf("versions not newest first: %+v", versions)
	}
}

// TestCascadeFKs verifies database-level cascades and SET NULLs directly (the
// shared suite checks the observable Store behaviour).
func TestCascadeFKs(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t, ctx)
	defer st.Close()
	truncateAll(t, ctx, st)

	base := time.Date(2026, 2, 1, 9, 0, 0, 0, time.UTC)
	user := &domain.User{ID: "pg-u3", Email: "pg-u3@example.test", Name: "U3", CreatedAt: base}
	space := &domain.Space{ID: "pg-s3", Name: "S3", Kind: domain.SpaceKindPersonal, Plan: domain.PlanFree, CreatedBy: user.ID, CreatedAt: base}
	if err := st.CreateUserWithSpace(ctx, user, space, &domain.Membership{SpaceID: space.ID, UserID: user.ID, Role: domain.RoleOwner, CreatedAt: base}); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	kb := &domain.KnowledgeBase{ID: "pg-kb-3", SpaceID: space.ID, Name: "KB3", CreatedBy: user.ID, CreatedAt: base, UpdatedAt: base}
	if err := st.CreateKnowledgeBase(ctx, kb); err != nil {
		t.Fatalf("create kb: %v", err)
	}
	src := &domain.Source{ID: "pg-src-3", KBID: kb.ID, SpaceID: space.ID, Type: domain.SourceTypeNote, Title: "S", Status: domain.SourceReady, CreatedAt: base, UpdatedAt: base}
	if err := st.CreateSource(ctx, src); err != nil {
		t.Fatalf("create source: %v", err)
	}
	if err := st.ReplaceSourceChunks(ctx, space.ID, kb.ID, src.ID, []domain.Chunk{
		{ID: "pg-c3-1", Ordinal: 0, Content: "x", Embedding: []float32{1, 0}},
		{ID: "pg-c3-2", Ordinal: 1, Content: "y", Embedding: []float32{0, 1}},
	}); err != nil {
		t.Fatalf("replace chunks: %v", err)
	}
	// Delete the source: chunks AND embeddings must vanish at the DB level.
	if err := st.DeleteSource(ctx, space.ID, src.ID); err != nil {
		t.Fatalf("delete source: %v", err)
	}
	assertCount(t, ctx, st, "chunks", 0)
	assertCount(t, ctx, st, "embeddings", 0)
	assertCount(t, ctx, st, "kb_sources", 0)
	// Delete the KB: nothing remains.
	if err := st.DeleteKnowledgeBase(ctx, space.ID, kb.ID); err != nil {
		t.Fatalf("delete kb: %v", err)
	}
	assertCount(t, ctx, st, "knowledge_bases", 0)
	// Documents/versions cascade.
	doc := &domain.Document{ID: "pg-doc-3", SpaceID: space.ID, Title: "D", ContentMD: "c", Version: 1, CreatedBy: user.ID, UpdatedBy: user.ID, CreatedAt: base, UpdatedAt: base}
	if err := st.CreateDocumentWithVersion(ctx, doc, &domain.DocumentVersion{DocumentID: doc.ID, Version: 1, Title: "D", ContentMD: "c", CreatedBy: user.ID, CreatedAt: base}); err != nil {
		t.Fatalf("create doc: %v", err)
	}
	run := &domain.Run{ID: "pg-run-3", SpaceID: space.ID, UserID: user.ID, Kind: domain.RunKindCompose, Status: domain.RunRunning, DocumentID: doc.ID, CreatedAt: base}
	if err := st.CreateRun(ctx, run); err != nil {
		t.Fatalf("create run: %v", err)
	}
	if err := st.DeleteDocument(ctx, space.ID, doc.ID); err != nil {
		t.Fatalf("delete doc: %v", err)
	}
	assertCount(t, ctx, st, "document_versions", 0)
	gotRun, err := st.GetRun(ctx, space.ID, run.ID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if gotRun.DocumentID != "" {
		t.Fatalf("run.document_id = %q after document delete, want empty (ON DELETE SET NULL)", gotRun.DocumentID)
	}
	// Conversation messages cascade.
	conv := &domain.Conversation{ID: "pg-conv-3", SpaceID: space.ID, UserID: user.ID, Title: "C", CreatedAt: base, UpdatedAt: base}
	if err := st.CreateConversation(ctx, conv); err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	if err := st.CreateMessage(ctx, &domain.Message{ID: "pg-msg-3", ConversationID: conv.ID, Role: domain.RoleUser, Content: "hi", CreatedAt: base}); err != nil {
		t.Fatalf("create message: %v", err)
	}
	if err := st.DeleteConversation(ctx, space.ID, conv.ID); err != nil {
		t.Fatalf("delete conversation: %v", err)
	}
	assertCount(t, ctx, st, "messages", 0)
}

func assertCount(t *testing.T, ctx context.Context, st *Store, table string, want int) {
	t.Helper()
	// Table names come from this test file's constants, never user input.
	var n int
	if err := st.pool.QueryRow(ctx, `SELECT count(*) FROM `+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	if n != want {
		t.Fatalf("count(%s) = %d, want %d", table, n, want)
	}
}

// TestJSONBRoundTrip verifies that jsonb snapshots/metadata survive the
// Postgres round trip (semantically) and that NULL/absent JSON comes back as
// nil, matching the memory store.
func TestJSONBRoundTrip(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t, ctx)
	defer st.Close()
	truncateAll(t, ctx, st)

	base := time.Date(2026, 2, 1, 9, 0, 0, 0, time.UTC)
	user := &domain.User{ID: "pg-u4", Email: "pg-u4@example.test", Name: "U4", CreatedAt: base}
	space := &domain.Space{ID: "pg-s4", Name: "S4", Kind: domain.SpaceKindPersonal, Plan: domain.PlanFree, CreatedBy: user.ID, CreatedAt: base}
	if err := st.CreateUserWithSpace(ctx, user, space, &domain.Membership{SpaceID: space.ID, UserID: user.ID, Role: domain.RoleOwner, CreatedAt: base}); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	doc := &domain.Document{
		ID: "pg-doc-4", SpaceID: space.ID, Title: "JSON", ContentMD: "md", Version: 1,
		ContentJSON: json.RawMessage(`{"root":{"type":"doc","children":[{"type":"p","n":1}]}}`),
		CreatedBy:   user.ID, UpdatedBy: user.ID, CreatedAt: base, UpdatedAt: base,
	}
	if err := st.CreateDocumentWithVersion(ctx, doc, &domain.DocumentVersion{DocumentID: doc.ID, Version: 1, Title: "JSON", ContentMD: "md", CreatedBy: user.ID, CreatedAt: base}); err != nil {
		t.Fatalf("create doc: %v", err)
	}
	gotDoc, err := st.GetDocument(ctx, space.ID, doc.ID)
	if err != nil {
		t.Fatalf("GetDocument: %v", err)
	}
	if !jsonEqual(t, gotDoc.ContentJSON, doc.ContentJSON) {
		t.Fatalf("content_json round trip: got %s want %s", gotDoc.ContentJSON, doc.ContentJSON)
	}
	gotVer, err := st.GetDocumentVersion(ctx, doc.ID, 1)
	if err != nil {
		t.Fatalf("GetDocumentVersion: %v", err)
	}
	if gotVer.ContentJSON != nil {
		t.Fatalf("version content_json = %s, want nil", gotVer.ContentJSON)
	}

	run := &domain.Run{
		ID: "pg-run-4", SpaceID: space.ID, UserID: user.ID, Kind: domain.RunKindChat, Status: domain.RunRunning,
		InputSnapshot: json.RawMessage(`{"messages":[{"role":"user","content":"hello"}]}`), CreatedAt: base,
	}
	if err := st.CreateRun(ctx, run); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	run.Status = domain.RunSucceeded
	run.OutputSnapshot = json.RawMessage(`{"text":"hi","citations":[{"index":1}]}`)
	run.Trace = []domain.TraceSpan{{Name: "retrieval", StartOffsetMS: 0, DurationMS: 12, Attributes: map[string]any{"k": 3}}}
	run.FinishedAt = nil
	if err := st.FinishRun(ctx, run); err != nil {
		t.Fatalf("FinishRun: %v", err)
	}
	gotRun, err := st.GetRun(ctx, space.ID, run.ID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if !jsonEqual(t, gotRun.InputSnapshot, run.InputSnapshot) {
		t.Fatalf("input snapshot round trip: got %s want %s", gotRun.InputSnapshot, run.InputSnapshot)
	}
	if !jsonEqual(t, gotRun.OutputSnapshot, run.OutputSnapshot) {
		t.Fatalf("output snapshot round trip: got %s want %s", gotRun.OutputSnapshot, run.OutputSnapshot)
	}
	if len(gotRun.Trace) != 1 || gotRun.Trace[0].Name != "retrieval" || !jsonEqual(t, mustJSON(gotRun.Trace), mustJSON(run.Trace)) {
		t.Fatalf("trace round trip: got %+v", gotRun.Trace)
	}
	if gotRun.FinishedAt == nil {
		t.Fatal("FinishRun did not fill finished_at")
	}

	audit := &domain.AuditLog{ID: "pg-audit-4", SpaceID: space.ID, UserID: user.ID, Action: "document.create", ResourceType: "document", ResourceID: doc.ID, Metadata: map[string]any{"n": 2, "ok": true}, IP: "127.0.0.1", CreatedAt: base}
	if err := st.CreateAuditLog(ctx, audit); err != nil {
		t.Fatalf("CreateAuditLog: %v", err)
	}
	logs, total, err := st.ListAuditLogs(ctx, space.ID, 10, 0)
	if err != nil || total != 1 || len(logs) != 1 {
		t.Fatalf("ListAuditLogs: logs=%v total=%d err=%v", logs, total, err)
	}
	if !jsonEqual(t, mustJSON(logs[0].Metadata), mustJSON(audit.Metadata)) {
		t.Fatalf("metadata round trip: got %v want %v", logs[0].Metadata, audit.Metadata)
	}
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func jsonEqual(t *testing.T, a, b []byte) bool {
	t.Helper()
	var av, bv any
	if err := json.Unmarshal(a, &av); err != nil {
		return false
	}
	if err := json.Unmarshal(b, &bv); err != nil {
		return false
	}
	ab, _ := json.Marshal(av)
	bb, _ := json.Marshal(bv)
	return string(ab) == string(bb)
}
