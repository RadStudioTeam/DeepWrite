package testutil

import (
	"testing"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo"
)

func testKnowledgeBases(t *testing.T, newStore func(*testing.T) repo.Store) {
	st := newStore(t)
	w := bootstrap(t, st, "kb", at(0))
	other := bootstrap(t, st, "kb-other", at(0))

	// --- KB create / get / list / counts ------------------------------------
	kb1 := createKB(t, st, w.space.ID, w.user.ID, "KB One", at(10))
	kb2 := createKB(t, st, w.space.ID, w.user.ID, "KB Two", at(20))

	gotKB, err := st.GetKnowledgeBase(ctx(), w.space.ID, kb1.ID)
	must(t, err)
	if gotKB.Name != "KB One" || gotKB.Description != "KB One description" || gotKB.CreatedBy != w.user.ID ||
		!gotKB.CreatedAt.Equal(at(10)) || !gotKB.UpdatedAt.Equal(at(10)) || gotKB.SourceCount != 0 || gotKB.ChunkCount != 0 {
		t.Fatalf("GetKnowledgeBase mismatch: %+v", gotKB)
	}
	_, err = st.GetKnowledgeBase(ctx(), other.space.ID, kb1.ID)
	mustErr(t, err, domain.ErrNotFound)
	_, err = st.GetKnowledgeBase(ctx(), w.space.ID, uid())
	mustErr(t, err, domain.ErrNotFound)

	kbs, err := st.ListKnowledgeBases(ctx(), w.space.ID)
	must(t, err)
	if len(kbs) != 2 || kbs[0].ID != kb2.ID || kbs[1].ID != kb1.ID {
		t.Fatalf("ListKnowledgeBases order: %+v", kbs)
	}
	if kbs[0].SourceCount != 0 || kbs[0].ChunkCount != 0 {
		t.Fatalf("fresh KB counts not zero: %+v", kbs[0])
	}
	kbsOther, err := st.ListKnowledgeBases(ctx(), other.space.ID)
	must(t, err)
	if kbsOther == nil || len(kbsOther) != 0 {
		t.Fatalf("other space KBs = %#v, want empty non-nil", kbsOther)
	}
	n, err := st.CountKnowledgeBases(ctx(), w.space.ID)
	must(t, err)
	if n != 2 {
		t.Fatalf("CountKnowledgeBases = %d, want 2", n)
	}
	n, err = st.CountKnowledgeBases(ctx(), other.space.ID)
	must(t, err)
	if n != 0 {
		t.Fatalf("CountKnowledgeBases(other) = %d, want 0", n)
	}

	// Create errors: duplicate id, missing space, unknown creator.
	mustErr(t, st.CreateKnowledgeBase(ctx(), &domain.KnowledgeBase{ID: kb1.ID, SpaceID: w.space.ID, Name: "Dup", CreatedAt: at(0), UpdatedAt: at(0)}), domain.ErrConflict)
	mustErr(t, st.CreateKnowledgeBase(ctx(), &domain.KnowledgeBase{ID: uid(), SpaceID: uid(), Name: "Ghost", CreatedAt: at(0), UpdatedAt: at(0)}), domain.ErrNotFound)
	mustErr(t, st.CreateKnowledgeBase(ctx(), &domain.KnowledgeBase{ID: uid(), SpaceID: w.space.ID, Name: "Ghost", CreatedBy: uid(), CreatedAt: at(0), UpdatedAt: at(0)}), domain.ErrNotFound)

	// Update: name/description/updated_at change; CreatedBy/CreatedAt immutable.
	updKB := *gotKB
	updKB.Name = "KB One Renamed"
	updKB.Description = "new description"
	updKB.UpdatedAt = at(30)
	updKB.CreatedBy = "hacker-" + uid()
	updKB.CreatedAt = at(999)
	must(t, st.UpdateKnowledgeBase(ctx(), &updKB))
	gotKB, err = st.GetKnowledgeBase(ctx(), w.space.ID, kb1.ID)
	must(t, err)
	if gotKB.Name != "KB One Renamed" || gotKB.Description != "new description" || !gotKB.UpdatedAt.Equal(at(30)) ||
		gotKB.CreatedBy != w.user.ID || !gotKB.CreatedAt.Equal(at(10)) {
		t.Fatalf("UpdateKnowledgeBase result: %+v", gotKB)
	}
	wrongKB := *gotKB
	wrongKB.SpaceID = other.space.ID
	wrongKB.Name = "hijack"
	mustErr(t, st.UpdateKnowledgeBase(ctx(), &wrongKB), domain.ErrNotFound)
	mustErr(t, st.UpdateKnowledgeBase(ctx(), &domain.KnowledgeBase{ID: uid(), SpaceID: w.space.ID, Name: "Missing"}), domain.ErrNotFound)

	// --- sources: create, scope, list, status filter, update ----------------
	src1 := createSource(t, st, w.space.ID, kb1.ID, "Source One", "", at(0))
	if src1.Status != domain.SourcePending {
		t.Fatalf("empty source status not defaulted to pending: %q", src1.Status)
	}
	gotS, err := st.GetSource(ctx(), w.space.ID, src1.ID)
	must(t, err)
	if gotS.KBID != kb1.ID || gotS.SpaceID != w.space.ID || gotS.Type != domain.SourceTypeNote ||
		gotS.Title != "Source One" || gotS.URI != "note://Source One" || gotS.Status != domain.SourcePending ||
		gotS.Error != "" || gotS.MimeType != "text/markdown" || gotS.SizeBytes != 42 || gotS.ChunkCount != 0 ||
		!gotS.CreatedAt.Equal(at(0)) || !gotS.UpdatedAt.Equal(at(0)) {
		t.Fatalf("GetSource mismatch: %+v", gotS)
	}
	_, err = st.GetSource(ctx(), other.space.ID, src1.ID)
	mustErr(t, err, domain.ErrNotFound)
	_, err = st.GetSource(ctx(), w.space.ID, uid())
	mustErr(t, err, domain.ErrNotFound)

	src2 := createSource(t, st, w.space.ID, kb1.ID, "Source Two", domain.SourceProcessing, at(5))

	// CreateSource errors: duplicate id, KB in another space, unknown KB,
	// invalid type/status.
	dupSrc := *src1
	dupSrc.CreatedAt = at(1)
	dupSrc.UpdatedAt = at(1)
	mustErr(t, st.CreateSource(ctx(), &dupSrc), domain.ErrConflict)
	mustErr(t, st.CreateSource(ctx(), &domain.Source{ID: uid(), KBID: kb1.ID, SpaceID: other.space.ID, Type: domain.SourceTypeNote, Title: "x", Status: domain.SourcePending, CreatedAt: at(0), UpdatedAt: at(0)}), domain.ErrNotFound)
	mustErr(t, st.CreateSource(ctx(), &domain.Source{ID: uid(), KBID: uid(), SpaceID: w.space.ID, Type: domain.SourceTypeNote, Title: "x", Status: domain.SourcePending, CreatedAt: at(0), UpdatedAt: at(0)}), domain.ErrNotFound)
	mustErr(t, st.CreateSource(ctx(), &domain.Source{ID: uid(), KBID: kb1.ID, SpaceID: w.space.ID, Type: "video", Title: "x", Status: domain.SourcePending, CreatedAt: at(0), UpdatedAt: at(0)}), domain.ErrConflict)
	mustErr(t, st.CreateSource(ctx(), &domain.Source{ID: uid(), KBID: kb1.ID, SpaceID: w.space.ID, Type: domain.SourceTypeNote, Title: "x", Status: "weird", CreatedAt: at(0), UpdatedAt: at(0)}), domain.ErrConflict)

	sources, err := st.ListSources(ctx(), kb1.ID)
	must(t, err)
	if len(sources) != 2 || sources[0].ID != src2.ID || sources[1].ID != src1.ID {
		t.Fatalf("ListSources order: %+v", sources)
	}
	n, err = st.CountSources(ctx(), kb1.ID)
	must(t, err)
	if n != 2 {
		t.Fatalf("CountSources = %d, want 2", n)
	}
	n, err = st.CountSources(ctx(), kb2.ID)
	must(t, err)
	if n != 0 {
		t.Fatalf("CountSources(kb2) = %d, want 0", n)
	}
	emptySources, err := st.ListSources(ctx(), uid())
	must(t, err)
	if emptySources == nil || len(emptySources) != 0 {
		t.Fatalf("ListSources(unknown) = %#v, want empty non-nil", emptySources)
	}

	// Update source: worker state transitions + metadata, then clear the error.
	updSrc := *gotS
	updSrc.Title = "Source One v2"
	updSrc.URI = "https://example.test/source-one"
	updSrc.Status = domain.SourceProcessing
	updSrc.Error = "first failure"
	updSrc.MimeType = "text/plain"
	updSrc.SizeBytes = 100
	updSrc.ChunkCount = 2
	updSrc.UpdatedAt = at(8)
	must(t, st.UpdateSource(ctx(), &updSrc))
	gotUpd, err := st.GetSource(ctx(), w.space.ID, src1.ID)
	must(t, err)
	if gotUpd.Title != "Source One v2" || gotUpd.URI != "https://example.test/source-one" || gotUpd.Status != domain.SourceProcessing ||
		gotUpd.Error != "first failure" || gotUpd.MimeType != "text/plain" || gotUpd.SizeBytes != 100 ||
		gotUpd.ChunkCount != 2 || !gotUpd.UpdatedAt.Equal(at(8)) ||
		gotUpd.KBID != kb1.ID || gotUpd.Type != domain.SourceTypeNote || !gotUpd.CreatedAt.Equal(at(0)) {
		t.Fatalf("UpdateSource result: %+v", gotUpd)
	}
	// Error can be cleared explicitly.
	updSrc.Status = domain.SourcePending
	updSrc.Error = ""
	updSrc.UpdatedAt = at(9)
	must(t, st.UpdateSource(ctx(), &updSrc))
	gotUpd, err = st.GetSource(ctx(), w.space.ID, src1.ID)
	must(t, err)
	if gotUpd.Error != "" || gotUpd.Status != domain.SourcePending {
		t.Fatalf("UpdateSource did not clear error/status: %+v", gotUpd)
	}
	// Wrong space / missing / invalid status.
	wrongSrc := *gotUpd
	wrongSrc.SpaceID = other.space.ID
	mustErr(t, st.UpdateSource(ctx(), &wrongSrc), domain.ErrNotFound)
	mustErr(t, st.UpdateSource(ctx(), &domain.Source{ID: uid(), SpaceID: w.space.ID, Status: domain.SourcePending}), domain.ErrNotFound)
	badStatusSrc := *gotUpd
	badStatusSrc.Status = "weird"
	mustErr(t, st.UpdateSource(ctx(), &badStatusSrc), domain.ErrConflict)

	// ListSourcesByStatus: filtering, oldest-first order, limit, empty statuses.
	setSrc := func(src *domain.Source, status string, updatedAt int) {
		c := *src
		c.Status = status
		c.UpdatedAt = at(updatedAt)
		must(t, st.UpdateSource(ctx(), &c))
	}
	setSrc(src1, domain.SourcePending, 10)    // created at(0)
	setSrc(src2, domain.SourceProcessing, 11) // created at(5)
	byPending, err := st.ListSourcesByStatus(ctx(), []string{domain.SourcePending}, 10)
	must(t, err)
	if len(byPending) != 1 || byPending[0].ID != src1.ID {
		t.Fatalf("ListSourcesByStatus(pending): %+v", byPending)
	}
	byBoth, err := st.ListSourcesByStatus(ctx(), []string{domain.SourcePending, domain.SourceProcessing}, 10)
	must(t, err)
	if len(byBoth) != 2 || byBoth[0].ID != src1.ID || byBoth[1].ID != src2.ID {
		t.Fatalf("ListSourcesByStatus(pending|processing) oldest-first wrong: %+v", byBoth)
	}
	byBothLimited, err := st.ListSourcesByStatus(ctx(), []string{domain.SourcePending, domain.SourceProcessing}, 1)
	must(t, err)
	if len(byBothLimited) != 1 || byBothLimited[0].ID != src1.ID {
		t.Fatalf("ListSourcesByStatus limit 1: %+v", byBothLimited)
	}
	allByStatus, err := st.ListSourcesByStatus(ctx(), nil, 0)
	must(t, err)
	if len(allByStatus) != 2 || allByStatus[0].ID != src1.ID || allByStatus[1].ID != src2.ID {
		t.Fatalf("ListSourcesByStatus(no filter, no limit): %+v", allByStatus)
	}
	byFailed, err := st.ListSourcesByStatus(ctx(), []string{domain.SourceFailed}, 10)
	must(t, err)
	if byFailed == nil || len(byFailed) != 0 {
		t.Fatalf("ListSourcesByStatus(failed) = %#v, want empty non-nil", byFailed)
	}

	// --- ReplaceSourceChunks: atomic replacement, counts, KB touch ----------
	cs := createKB(t, st, w.space.ID, w.user.ID, "Chunk KB", at(50))
	chunkSrc := createSource(t, st, w.space.ID, cs.ID, "Chunk Source", domain.SourceReady, at(50))
	before, err := st.GetKnowledgeBase(ctx(), w.space.ID, cs.ID)
	must(t, err)
	if before.ChunkCount != 0 || before.SourceCount != 1 {
		t.Fatalf("fresh chunk KB counts: %+v", before)
	}
	chunkA := domain.Chunk{ID: "ck-a-" + uid(), Ordinal: 0, Content: "chunk alpha", TokenCount: 3, Embedding: []float32{1, 0, 0}}
	chunkB := domain.Chunk{ID: "ck-b-" + uid(), Ordinal: 1, Content: "chunk beta", TokenCount: 4, Embedding: []float32{0.6, 0.8, 0}}
	must(t, st.ReplaceSourceChunks(ctx(), w.space.ID, cs.ID, chunkSrc.ID, []domain.Chunk{chunkA, chunkB}))
	after, err := st.GetKnowledgeBase(ctx(), w.space.ID, cs.ID)
	must(t, err)
	if after.ChunkCount != 2 || after.SourceCount != 1 {
		t.Fatalf("KB counts after ReplaceSourceChunks: %+v", after)
	}
	if !after.UpdatedAt.After(before.UpdatedAt) {
		t.Fatalf("KB updated_at not touched: before=%v after=%v", before.UpdatedAt, after.UpdatedAt)
	}
	searchHit, err := st.SearchChunks(ctx(), w.space.ID, []string{cs.ID}, []float32{1, 0, 0}, 10)
	must(t, err)
	if len(searchHit) != 2 || searchHit[0].ID != chunkA.ID || searchHit[1].ID != chunkB.ID {
		t.Fatalf("chunks after first replace: %v", chunkIDsOf(searchHit))
	}
	if searchHit[0].SourceTitle != "Chunk Source" || searchHit[0].KBID != cs.ID || searchHit[0].SourceID != chunkSrc.ID {
		t.Fatalf("search join fields wrong: %+v", searchHit[0])
	}

	// Replace entirely: old chunks disappear, KB is touched again.
	chunkC := domain.Chunk{ID: "ck-c-" + uid(), Ordinal: 0, Content: "chunk gamma", TokenCount: 5, Embedding: []float32{0.8, 0.6, 0}}
	afterFirst, err := st.GetKnowledgeBase(ctx(), w.space.ID, cs.ID)
	must(t, err)
	must(t, st.ReplaceSourceChunks(ctx(), w.space.ID, cs.ID, chunkSrc.ID, []domain.Chunk{chunkC}))
	after2, err := st.GetKnowledgeBase(ctx(), w.space.ID, cs.ID)
	must(t, err)
	if after2.ChunkCount != 1 {
		t.Fatalf("KB ChunkCount after replacement = %d, want 1", after2.ChunkCount)
	}
	if !after2.UpdatedAt.After(afterFirst.UpdatedAt) {
		t.Fatalf("KB updated_at not touched on second replace: %v -> %v", afterFirst.UpdatedAt, after2.UpdatedAt)
	}
	searchHit, err = st.SearchChunks(ctx(), w.space.ID, []string{cs.ID}, []float32{1, 0, 0}, 10)
	must(t, err)
	if len(searchHit) != 1 || searchHit[0].ID != chunkC.ID || searchHit[0].Content != "chunk gamma" {
		t.Fatalf("old chunks survived replacement: %v", chunkIDsOf(searchHit))
	}

	// Failed replacements are atomic: old chunks remain.
	mustErr(t, st.ReplaceSourceChunks(ctx(), other.space.ID, cs.ID, chunkSrc.ID, []domain.Chunk{chunkA}), domain.ErrNotFound)
	mustErr(t, st.ReplaceSourceChunks(ctx(), w.space.ID, kb2.ID, chunkSrc.ID, []domain.Chunk{chunkA}), domain.ErrNotFound)
	mustErr(t, st.ReplaceSourceChunks(ctx(), w.space.ID, cs.ID, uid(), []domain.Chunk{chunkA}), domain.ErrNotFound)
	dupID := "ck-dup-" + uid()
	mustErr(t, st.ReplaceSourceChunks(ctx(), w.space.ID, cs.ID, chunkSrc.ID, []domain.Chunk{
		{ID: dupID, Ordinal: 0, Content: "dup one", Embedding: []float32{1, 0, 0}},
		{ID: dupID, Ordinal: 1, Content: "dup two", Embedding: []float32{1, 0, 0}},
	}), domain.ErrConflict)

	// A chunk id owned by a different source is rejected too.
	otherSrc := createSource(t, st, w.space.ID, cs.ID, "Other Chunk Source", domain.SourceReady, at(51))
	foreignID := "ck-foreign-" + uid()
	must(t, st.ReplaceSourceChunks(ctx(), w.space.ID, cs.ID, otherSrc.ID, []domain.Chunk{
		{ID: foreignID, Ordinal: 0, Content: "foreign", Embedding: []float32{1, 0, 0}},
	}))
	mustErr(t, st.ReplaceSourceChunks(ctx(), w.space.ID, cs.ID, chunkSrc.ID, []domain.Chunk{
		{ID: foreignID, Ordinal: 0, Content: "steal", Embedding: []float32{1, 0, 0}},
	}), domain.ErrConflict)

	// Still exactly the single committed chunk for chunkSrc.
	searchHit, err = st.SearchChunks(ctx(), w.space.ID, []string{cs.ID}, []float32{1, 0, 0}, 10)
	must(t, err)
	if len(searchHit) != 2 {
		t.Fatalf("after failed replacements expected 2 chunks (gamma + foreign), got %v", chunkIDsOf(searchHit))
	}
	foundGamma := false
	for _, c := range searchHit {
		if c.ID == chunkC.ID && c.Content == "chunk gamma" {
			foundGamma = true
		}
	}
	if !foundGamma {
		t.Fatalf("failed replacements removed the committed chunk: %v", chunkIDsOf(searchHit))
	}

	// Forced scope fields and generated ids.
	must(t, st.ReplaceSourceChunks(ctx(), w.space.ID, cs.ID, chunkSrc.ID, []domain.Chunk{
		{ID: "", Ordinal: 0, Content: "generated id chunk", TokenCount: 1, Embedding: []float32{0.5, 0.5, 0.5}},
	}))
	searchHit, err = st.SearchChunks(ctx(), w.space.ID, []string{cs.ID}, []float32{0.5, 0.5, 0.5}, 10)
	must(t, err)
	var generated *domain.Chunk
	for i := range searchHit {
		if searchHit[i].Content == "generated id chunk" {
			generated = &searchHit[i]
		}
	}
	if generated == nil || generated.ID == "" {
		t.Fatalf("generated chunk id missing: %v", chunkIDsOf(searchHit))
	}
	if generated.SourceID != chunkSrc.ID || generated.KBID != cs.ID || generated.SpaceID != w.space.ID {
		t.Fatalf("chunk scope fields wrong: %+v", *generated)
	}

	// An empty list clears the source's chunks.
	must(t, st.ReplaceSourceChunks(ctx(), w.space.ID, cs.ID, chunkSrc.ID, nil))
	cleared, err := st.GetKnowledgeBase(ctx(), w.space.ID, cs.ID)
	must(t, err)
	if cleared.ChunkCount != 1 { // only otherSrc's foreign chunk remains
		t.Fatalf("ChunkCount after clearing chunkSrc = %d, want 1", cleared.ChunkCount)
	}

	// DeleteSource: cascades chunks, scoped, not found afterwards.
	must(t, st.DeleteSource(ctx(), w.space.ID, otherSrc.ID))
	mustErr(t, st.DeleteSource(ctx(), other.space.ID, otherSrc.ID), domain.ErrNotFound)
	must(t, st.DeleteSource(ctx(), w.space.ID, chunkSrc.ID))
	gotCleared, err := st.GetKnowledgeBase(ctx(), w.space.ID, cs.ID)
	must(t, err)
	if gotCleared.ChunkCount != 0 || gotCleared.SourceCount != 0 {
		t.Fatalf("KB counts after deleting sources: %+v", gotCleared)
	}
	searchHit, err = st.SearchChunks(ctx(), w.space.ID, []string{cs.ID}, []float32{1, 0, 0}, 10)
	must(t, err)
	if len(searchHit) != 0 {
		t.Fatalf("chunks survived DeleteSource: %v", chunkIDsOf(searchHit))
	}
	_, err = st.GetSource(ctx(), w.space.ID, chunkSrc.ID)
	mustErr(t, err, domain.ErrNotFound)
	mustErr(t, st.DeleteSource(ctx(), w.space.ID, chunkSrc.ID), domain.ErrNotFound)

	// DeleteKnowledgeBase: scoped, cascades sources/chunks.
	delKB := createKB(t, st, w.space.ID, w.user.ID, "Delete Me", at(60))
	delSrc := createSource(t, st, w.space.ID, delKB.ID, "Delete Source", domain.SourceReady, at(60))
	must(t, st.ReplaceSourceChunks(ctx(), w.space.ID, delKB.ID, delSrc.ID, []domain.Chunk{
		{ID: "ck-del-" + uid(), Ordinal: 0, Content: "doomed", Embedding: []float32{1, 0, 0}},
	}))
	mustErr(t, st.DeleteKnowledgeBase(ctx(), other.space.ID, delKB.ID), domain.ErrNotFound)
	// still present after failed scoped delete
	gotDel, err := st.GetKnowledgeBase(ctx(), w.space.ID, delKB.ID)
	must(t, err)
	if gotDel.ChunkCount != 1 || gotDel.SourceCount != 1 {
		t.Fatalf("KB counts before delete: %+v", gotDel)
	}
	must(t, st.DeleteKnowledgeBase(ctx(), w.space.ID, delKB.ID))
	_, err = st.GetKnowledgeBase(ctx(), w.space.ID, delKB.ID)
	mustErr(t, err, domain.ErrNotFound)
	_, err = st.GetSource(ctx(), w.space.ID, delSrc.ID)
	mustErr(t, err, domain.ErrNotFound)
	hit, err := st.SearchChunks(ctx(), w.space.ID, []string{delKB.ID}, []float32{1, 0, 0}, 10)
	must(t, err)
	if len(hit) != 0 {
		t.Fatalf("chunks survived DeleteKnowledgeBase: %v", chunkIDsOf(hit))
	}
	mustErr(t, st.DeleteKnowledgeBase(ctx(), w.space.ID, delKB.ID), domain.ErrNotFound)
}

func chunkIDsOf(chunks []domain.Chunk) []string {
	out := make([]string, 0, len(chunks))
	for _, c := range chunks {
		out = append(out, c.ID)
	}
	return out
}

func testSearchChunks(t *testing.T, newStore func(*testing.T) repo.Store) {
	st := newStore(t)
	w := bootstrap(t, st, "search", at(0))
	other := bootstrap(t, st, "search-other", at(0))

	kb1 := createKB(t, st, w.space.ID, w.user.ID, "Search KB1", at(0))
	kb2 := createKB(t, st, w.space.ID, w.user.ID, "Search KB2", at(1))
	srcA := createSource(t, st, w.space.ID, kb1.ID, "Source A", domain.SourceReady, at(0))
	srcB := createSource(t, st, w.space.ID, kb2.ID, "Source B", domain.SourceReady, at(0))
	srcFailed := createSource(t, st, w.space.ID, kb1.ID, "Source Failed", domain.SourceFailed, at(0))
	srcPending := createSource(t, st, w.space.ID, kb2.ID, "Source Pending", domain.SourcePending, at(0))
	okb := createKB(t, st, other.space.ID, other.user.ID, "Other KB", at(0))
	srcOther := createSource(t, st, other.space.ID, okb.ID, "Source Other", domain.SourceReady, at(0))

	// Dim-3 chunk vectors for query [1,0,0]:
	//   s1-a   [1,0,0]     score 1
	//   s1-z   [1,0,0]     score 1 (ties with s1-a; id tie-break puts s1-a first)
	//   s2-d   [0.8,0.6,0] score 0.8
	//   s1-b   [0.6,0.8,0] score 0.6
	//   s2-b   [0.6,0.8,0] score 0.6 (ties with s1-b; "s1-b" < "s2-b")
	//   s1-neg [-1,0,0]    score -1
	// Excluded: s1-zero [0,0,0] (zero vector), s1-dim2 [1,0] (wrong dims),
	// failed/pending sources, other space, and dim-2 chunks for a dim-3 query.
	must(t, st.ReplaceSourceChunks(ctx(), w.space.ID, kb1.ID, srcA.ID, []domain.Chunk{
		{ID: "s1-a", Ordinal: 0, Content: "a one", TokenCount: 11, Embedding: []float32{1, 0, 0}},
		{ID: "s1-z", Ordinal: 1, Content: "a tie", TokenCount: 12, Embedding: []float32{1, 0, 0}},
		{ID: "s1-b", Ordinal: 2, Content: "a two", TokenCount: 13, Embedding: []float32{0.6, 0.8, 0}},
		{ID: "s1-neg", Ordinal: 3, Content: "a opposite", TokenCount: 14, Embedding: []float32{-1, 0, 0}},
		{ID: "s1-zero", Ordinal: 4, Content: "a zero", TokenCount: 15, Embedding: []float32{0, 0, 0}},
		{ID: "s1-dim2", Ordinal: 5, Content: "a dim2", TokenCount: 16, Embedding: []float32{1, 0}},
	}))
	must(t, st.ReplaceSourceChunks(ctx(), w.space.ID, kb2.ID, srcB.ID, []domain.Chunk{
		{ID: "s2-d", Ordinal: 0, Content: "b high", TokenCount: 21, Embedding: []float32{0.8, 0.6, 0}},
		{ID: "s2-b", Ordinal: 1, Content: "b tie", TokenCount: 22, Embedding: []float32{0.6, 0.8, 0}},
	}))
	must(t, st.ReplaceSourceChunks(ctx(), w.space.ID, kb1.ID, srcFailed.ID, []domain.Chunk{
		{ID: "sf-1", Ordinal: 0, Content: "failed", Embedding: []float32{1, 0, 0}},
	}))
	must(t, st.ReplaceSourceChunks(ctx(), w.space.ID, kb2.ID, srcPending.ID, []domain.Chunk{
		{ID: "sp-1", Ordinal: 0, Content: "pending", Embedding: []float32{1, 0, 0}},
	}))
	must(t, st.ReplaceSourceChunks(ctx(), other.space.ID, okb.ID, srcOther.ID, []domain.Chunk{
		{ID: "so-1", Ordinal: 0, Content: "other space", Embedding: []float32{1, 0, 0}},
	}))

	got, err := st.SearchChunks(ctx(), w.space.ID, nil, []float32{1, 0, 0}, 20)
	must(t, err)
	wantIDs := []string{"s1-a", "s1-z", "s2-d", "s1-b", "s2-b", "s1-neg"}
	wantScores := []float64{1, 1, 0.8, 0.6, 0.6, -1}
	if len(got) != len(wantIDs) {
		t.Fatalf("search results = %v, want %v", chunkIDsOf(got), wantIDs)
	}
	for i, id := range wantIDs {
		c := got[i]
		if c.ID != id {
			t.Fatalf("result %d id = %q, want %q (all: %v)", i, c.ID, id, chunkIDsOf(got))
		}
		if diff := c.Score - wantScores[i]; diff > scoreTolerance || diff < -scoreTolerance {
			t.Fatalf("result %d score = %v, want ~%v", i, c.Score, wantScores[i])
		}
		if c.Embedding != nil {
			t.Fatalf("result %d returned an embedding", i)
		}
		if c.Ordinal < 0 || c.Content == "" || c.TokenCount == 0 {
			t.Fatalf("result %d missing content fields: %+v", i, c)
		}
		if c.SourceTitle == "" || c.SourceType != domain.SourceTypeNote || c.SourceURI == "" {
			t.Fatalf("result %d source fields not joined: %+v", i, c)
		}
		if c.SpaceID != w.space.ID || c.KBID == "" || c.SourceID == "" {
			t.Fatalf("result %d scope fields wrong: %+v", i, c)
		}
	}
	if got[0].SourceTitle != "Source A" || got[0].SourceURI != "note://Source A" || got[0].KBID != kb1.ID || got[0].SourceID != srcA.ID || got[0].TokenCount != 11 || got[0].Ordinal != 0 {
		t.Fatalf("first result fields wrong: %+v", got[0])
	}
	if got[2].SourceTitle != "Source B" || got[2].KBID != kb2.ID || got[2].SourceID != srcB.ID || got[2].Ordinal != 0 || got[2].TokenCount != 21 {
		t.Fatalf("Source B result fields wrong: %+v", got[2])
	}

	// KB filters.
	kb1Got, err := st.SearchChunks(ctx(), w.space.ID, []string{kb1.ID}, []float32{1, 0, 0}, 20)
	must(t, err)
	wantKB1 := []string{"s1-a", "s1-z", "s1-b", "s1-neg"}
	if len(kb1Got) != len(wantKB1) || chunkIDsOf(kb1Got)[0] != "s1-a" || chunkIDsOf(kb1Got)[3] != "s1-neg" {
		t.Fatalf("kb1 filter = %v, want %v", chunkIDsOf(kb1Got), wantKB1)
	}
	kb2Got, err := st.SearchChunks(ctx(), w.space.ID, []string{kb2.ID}, []float32{1, 0, 0}, 20)
	must(t, err)
	if len(kb2Got) != 2 || kb2Got[0].ID != "s2-d" || kb2Got[1].ID != "s2-b" {
		t.Fatalf("kb2 filter = %v", chunkIDsOf(kb2Got))
	}
	bothGot, err := st.SearchChunks(ctx(), w.space.ID, []string{kb1.ID, kb2.ID}, []float32{1, 0, 0}, 20)
	must(t, err)
	if len(bothGot) != len(wantIDs) {
		t.Fatalf("kb1+kb2 filter = %v", chunkIDsOf(bothGot))
	}
	unknownKB, err := st.SearchChunks(ctx(), w.space.ID, []string{uid()}, []float32{1, 0, 0}, 20)
	must(t, err)
	if unknownKB == nil || len(unknownKB) != 0 {
		t.Fatalf("unknown kb filter = %#v", unknownKB)
	}
	// A foreign KB id is still restricted to the caller's space.
	foreignKB, err := st.SearchChunks(ctx(), w.space.ID, []string{okb.ID}, []float32{1, 0, 0}, 20)
	must(t, err)
	if len(foreignKB) != 0 {
		t.Fatalf("foreign KB leaked chunks: %v", chunkIDsOf(foreignKB))
	}

	// Limit, empty limit, zero query, dimension mismatch.
	limited, err := st.SearchChunks(ctx(), w.space.ID, nil, []float32{1, 0, 0}, 3)
	must(t, err)
	if len(limited) != 3 || limited[0].ID != "s1-a" || limited[1].ID != "s1-z" || limited[2].ID != "s2-d" {
		t.Fatalf("limit 3 = %v", chunkIDsOf(limited))
	}
	zeroLimit, err := st.SearchChunks(ctx(), w.space.ID, nil, []float32{1, 0, 0}, 0)
	must(t, err)
	if zeroLimit == nil || len(zeroLimit) != 0 {
		t.Fatalf("limit 0 = %#v, want empty non-nil", zeroLimit)
	}
	zeroQuery, err := st.SearchChunks(ctx(), w.space.ID, nil, []float32{0, 0, 0}, 20)
	must(t, err)
	if len(zeroQuery) != 0 {
		t.Fatalf("zero query returned %v", chunkIDsOf(zeroQuery))
	}
	dim4, err := st.SearchChunks(ctx(), w.space.ID, nil, []float32{1, 0, 0, 0}, 20)
	must(t, err)
	if len(dim4) != 0 {
		t.Fatalf("dim-4 query returned %v", chunkIDsOf(dim4))
	}
	emptyQuery, err := st.SearchChunks(ctx(), w.space.ID, nil, nil, 20)
	must(t, err)
	if len(emptyQuery) != 0 {
		t.Fatalf("empty query returned %v", chunkIDsOf(emptyQuery))
	}
	// A dim-2 query matches only the dim-2 chunk.
	dim2, err := st.SearchChunks(ctx(), w.space.ID, nil, []float32{1, 0}, 20)
	must(t, err)
	if len(dim2) != 1 || dim2[0].ID != "s1-dim2" {
		t.Fatalf("dim-2 query = %v, want [s1-dim2]", chunkIDsOf(dim2))
	}

	// Ready-source filter is dynamic: marking srcA failed removes its chunks
	// (including its dim-2 chunk) immediately.
	failedA := *srcA
	failedA.Status = domain.SourceFailed
	failedA.UpdatedAt = at(5)
	must(t, st.UpdateSource(ctx(), &failedA))
	afterFail, err := st.SearchChunks(ctx(), w.space.ID, nil, []float32{1, 0, 0}, 20)
	must(t, err)
	if len(afterFail) != 2 || afterFail[0].ID != "s2-d" || afterFail[1].ID != "s2-b" {
		t.Fatalf("after failing Source A: %v", chunkIDsOf(afterFail))
	}
	readyAgain := *srcA
	readyAgain.Status = domain.SourceReady
	readyAgain.UpdatedAt = at(6)
	must(t, st.UpdateSource(ctx(), &readyAgain))
	back, err := st.SearchChunks(ctx(), w.space.ID, nil, []float32{1, 0, 0}, 20)
	must(t, err)
	if len(back) != len(wantIDs) {
		t.Fatalf("after restoring Source A: %v", chunkIDsOf(back))
	}
	// Other space's search is independent.
	otherGot, err := st.SearchChunks(ctx(), other.space.ID, nil, []float32{1, 0, 0}, 20)
	must(t, err)
	if len(otherGot) != 1 || otherGot[0].ID != "so-1" || otherGot[0].SourceTitle != "Source Other" {
		t.Fatalf("other space search = %v", chunkIDsOf(otherGot))
	}
}
