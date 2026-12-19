package testutil

import (
	"strings"
	"testing"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo"
)

func testDocuments(t *testing.T, newStore func(*testing.T) repo.Store) {
	st := newStore(t)
	w := bootstrap(t, st, "docs", at(0))
	other := bootstrap(t, st, "docs-other", at(0))

	// --- create with first version snapshot ---------------------------------
	contentMD := "# Title\n\nHello **world** with [link](https://example.test/x)."
	doc := &domain.Document{
		ID: uid(), SpaceID: w.space.ID, Title: "alpha paper", ContentMD: contentMD,
		ContentJSON: rawJSON(`{"root":{"type":"doc","children":[{"type":"p","n":1}]}}`),
		WordCount:   5, Version: 1, CreatedBy: w.user.ID, UpdatedBy: w.user.ID,
		CreatedAt: at(0), UpdatedAt: at(0),
	}
	ver := &domain.DocumentVersion{
		DocumentID: doc.ID, Version: 1, Title: doc.Title, ContentMD: contentMD,
		ContentJSON: rawJSON(`{"root":{"type":"doc"}}`), WordCount: 5, Label: "initial",
		CreatedBy: w.user.ID, CreatedAt: at(0),
	}
	must(t, st.CreateDocumentWithVersion(ctx(), doc, ver))

	got, err := st.GetDocument(ctx(), w.space.ID, doc.ID)
	must(t, err)
	if got.Title != doc.Title || got.ContentMD != contentMD || got.WordCount != 5 || got.Version != 1 ||
		got.CreatedBy != w.user.ID || got.UpdatedBy != w.user.ID ||
		!got.CreatedAt.Equal(at(0)) || !got.UpdatedAt.Equal(at(0)) {
		t.Fatalf("GetDocument mismatch: %+v", got)
	}
	mustJSONEqual(t, got.ContentJSON, doc.ContentJSON, "document content_json")
	mustJSONEqual(t, got.ContentJSON, rawJSON(`{"root":{"type":"doc","children":[{"type":"p","n":1}]}}`), "document content_json exact")

	gotVer, err := st.GetDocumentVersion(ctx(), doc.ID, 1)
	must(t, err)
	if gotVer.DocumentID != doc.ID || gotVer.Version != 1 || gotVer.ContentMD != contentMD ||
		gotVer.Label != "initial" || gotVer.Title != doc.Title || gotVer.WordCount != 5 ||
		gotVer.CreatedBy != w.user.ID || !gotVer.CreatedAt.Equal(at(0)) {
		t.Fatalf("GetDocumentVersion mismatch: %+v", gotVer)
	}
	mustJSONEqual(t, gotVer.ContentJSON, rawJSON(`{"root":{"type":"doc"}}`), "version content_json")
	_, err = st.GetDocumentVersion(ctx(), doc.ID, 2)
	mustErr(t, err, domain.ErrNotFound)
	_, err = st.GetDocumentVersion(ctx(), uid(), 1)
	mustErr(t, err, domain.ErrNotFound)

	// Scoping: another space cannot read the document.
	_, err = st.GetDocument(ctx(), other.space.ID, doc.ID)
	mustErr(t, err, domain.ErrNotFound)
	_, err = st.GetDocument(ctx(), w.space.ID, uid())
	mustErr(t, err, domain.ErrNotFound)

	// Duplicate id conflicts; version/document id mismatch is rejected; a
	// missing space is not found.
	dup := *doc
	dup.Title = "dup"
	mustErr(t, st.CreateDocumentWithVersion(ctx(), &dup, &domain.DocumentVersion{DocumentID: dup.ID, Version: 1, Title: "dup", CreatedAt: at(0)}), domain.ErrConflict)
	mustFail(t, st.CreateDocumentWithVersion(ctx(),
		&domain.Document{ID: uid(), SpaceID: w.space.ID, Title: "x", Version: 1, CreatedAt: at(0), UpdatedAt: at(0)},
		&domain.DocumentVersion{DocumentID: uid(), Version: 1, Title: "x", CreatedAt: at(0)}), "version document id mismatch")
	mustErr(t, st.CreateDocumentWithVersion(ctx(),
		&domain.Document{ID: uid(), SpaceID: uid(), Title: "x", Version: 1, CreatedAt: at(0), UpdatedAt: at(0)},
		&domain.DocumentVersion{Version: 1, Title: "x", CreatedAt: at(0)}), domain.ErrNotFound)

	// --- list summary / excerpt for the single document ---------------------
	list, total, err := st.ListDocuments(ctx(), w.space.ID, "", 10, 0)
	must(t, err)
	if total != 1 || len(list) != 1 {
		t.Fatalf("ListDocuments = %d items (total %d), want 1/1", len(list), total)
	}
	sum := list[0]
	if sum.ID != doc.ID || sum.Title != "alpha paper" || sum.WordCount != 5 || sum.Version != 1 ||
		sum.CreatedBy != w.user.ID || !sum.UpdatedAt.Equal(at(0)) || !sum.CreatedAt.Equal(at(0)) {
		t.Fatalf("DocumentSummary mismatch: %+v", sum)
	}
	if sum.Excerpt != "Title Hello world with link." {
		t.Fatalf("excerpt = %q, want plain-ish %q", sum.Excerpt, "Title Hello world with link.")
	}

	// --- title-only update: no version bump, no snapshot, immutable fields ---
	d2 := *got
	d2.Title = "beta paper"
	d2.UpdatedAt = at(10)
	d2.CreatedBy = "hacker-" + uid()
	d2.CreatedAt = at(999)
	must(t, st.UpdateDocument(ctx(), &d2, nil))
	got2, err := st.GetDocument(ctx(), w.space.ID, doc.ID)
	must(t, err)
	if got2.Title != "beta paper" || got2.Version != 1 || got2.ContentMD != contentMD ||
		!got2.UpdatedAt.Equal(at(10)) || !got2.CreatedAt.Equal(at(0)) || got2.CreatedBy != w.user.ID || got2.UpdatedBy != w.user.ID {
		t.Fatalf("title-only update result: %+v", got2)
	}
	_, total, err = st.ListDocumentVersions(ctx(), doc.ID, 10, 0)
	must(t, err)
	if total != 1 {
		t.Fatalf("title-only update created a snapshot: total=%d", total)
	}

	// --- content update with version 2 snapshot ------------------------------
	d3 := *got2
	d3.ContentMD = "New **content** for alpha paper"
	d3.WordCount = 7
	d3.Version = 2
	d3.UpdatedAt = at(20)
	d3.UpdatedBy = w.user.ID
	v2 := &domain.DocumentVersion{
		DocumentID: doc.ID, Version: 2, Title: d3.Title, ContentMD: d3.ContentMD,
		WordCount: 7, Label: "edit", CreatedBy: w.user.ID, CreatedAt: at(20),
	}
	must(t, st.UpdateDocument(ctx(), &d3, v2))
	got3, err := st.GetDocument(ctx(), w.space.ID, doc.ID)
	must(t, err)
	if got3.Version != 2 || got3.ContentMD != "New **content** for alpha paper" || got3.WordCount != 7 ||
		got3.Title != "beta paper" || got3.CreatedBy != w.user.ID || !got3.CreatedAt.Equal(at(0)) || !got3.UpdatedAt.Equal(at(20)) {
		t.Fatalf("content update result: %+v", got3)
	}
	mustJSONEqual(t, got3.ContentJSON, doc.ContentJSON, "content_json preserved across update")

	versions, total, err := st.ListDocumentVersions(ctx(), doc.ID, 10, 0)
	must(t, err)
	if total != 2 || len(versions) != 2 {
		t.Fatalf("versions after content update: total=%d len=%d", total, len(versions))
	}
	if versions[0].Version != 2 || versions[0].Label != "edit" || versions[0].Title != "beta paper" || versions[0].CreatedBy != w.user.ID || !versions[0].CreatedAt.Equal(at(20)) {
		t.Fatalf("newest version summary wrong: %+v", versions[0])
	}
	if versions[1].Version != 1 || versions[1].Title != "alpha paper" || versions[1].Label != "initial" {
		t.Fatalf("older version summary wrong: %+v", versions[1])
	}
	gotV2, err := st.GetDocumentVersion(ctx(), doc.ID, 2)
	must(t, err)
	if gotV2.ContentMD != "New **content** for alpha paper" || gotV2.WordCount != 7 || gotV2.Label != "edit" || !gotV2.CreatedAt.Equal(at(20)) {
		t.Fatalf("version 2 snapshot: %+v", gotV2)
	}
	gotV1, err := st.GetDocumentVersion(ctx(), doc.ID, 1)
	must(t, err)
	if gotV1.ContentMD != contentMD || gotV1.Title != "alpha paper" {
		t.Fatalf("version 1 snapshot was modified: %+v", gotV1)
	}

	// Version list pagination: newest first.
	page, total, err := st.ListDocumentVersions(ctx(), doc.ID, 1, 0)
	must(t, err)
	if total != 2 || len(page) != 1 || page[0].Version != 2 {
		t.Fatalf("version page 1: total=%d page=%+v", total, page)
	}
	page, _, err = st.ListDocumentVersions(ctx(), doc.ID, 1, 1)
	must(t, err)
	if len(page) != 1 || page[0].Version != 1 {
		t.Fatalf("version page 2: %+v", page)
	}
	emptyPage, total, err := st.ListDocumentVersions(ctx(), doc.ID, 5, 10)
	must(t, err)
	if total != 2 || len(emptyPage) != 0 || emptyPage == nil {
		t.Fatalf("version page beyond end: total=%d page=%#v", total, emptyPage)
	}

	// --- optimistic concurrency: stale content update conflicts and changes nothing
	stale := *got3
	stale.Title = "stale title"
	stale.ContentMD = "stale content"
	stale.Version = 2 // current is already 2; a content update must be 3
	stale.UpdatedAt = at(30)
	staleVer := &domain.DocumentVersion{DocumentID: doc.ID, Version: 2, Title: "stale", ContentMD: "stale", CreatedBy: w.user.ID, CreatedAt: at(30)}
	mustErr(t, st.UpdateDocument(ctx(), &stale, staleVer), domain.ErrConflict)
	afterStale, err := st.GetDocument(ctx(), w.space.ID, doc.ID)
	must(t, err)
	if afterStale.Title != "beta paper" || afterStale.ContentMD != "New **content** for alpha paper" ||
		afterStale.Version != 2 || !afterStale.UpdatedAt.Equal(at(20)) {
		t.Fatalf("conflicting update leaked into the document: %+v", afterStale)
	}
	_, total, err = st.ListDocumentVersions(ctx(), doc.ID, 10, 0)
	must(t, err)
	if total != 2 {
		t.Fatalf("conflicting update created a snapshot: total=%d", total)
	}

	// Snapshot version must equal the new document version.
	mismatch := *afterStale
	mismatch.ContentMD = "mismatch content"
	mismatch.Version = 3
	mismatch.UpdatedAt = at(31)
	mismatchVer := &domain.DocumentVersion{DocumentID: doc.ID, Version: 2, Title: "mismatch", ContentMD: "mismatch", CreatedBy: w.user.ID, CreatedAt: at(31)}
	mustErr(t, st.UpdateDocument(ctx(), &mismatch, mismatchVer), domain.ErrConflict)
	afterMismatch, err := st.GetDocument(ctx(), w.space.ID, doc.ID)
	must(t, err)
	if afterMismatch.ContentMD != "New **content** for alpha paper" || afterMismatch.Version != 2 {
		t.Fatalf("snapshot-version mismatch leaked: %+v", afterMismatch)
	}

	// Title-only update must not regress the version (stale read => conflict).
	staleTitle := *afterStale
	staleTitle.Title = "should not apply"
	staleTitle.Version = 1
	staleTitle.UpdatedAt = at(32)
	mustErr(t, st.UpdateDocument(ctx(), &staleTitle, nil), domain.ErrConflict)
	afterStaleTitle, err := st.GetDocument(ctx(), w.space.ID, doc.ID)
	must(t, err)
	if afterStaleTitle.Title != "beta paper" || afterStaleTitle.Version != 2 {
		t.Fatalf("stale title-only update leaked: %+v", afterStaleTitle)
	}

	// Version 0 on a content update means "current+1" and is written back.
	auto := *afterMismatch
	auto.ContentMD = "auto versioned content"
	auto.WordCount = 9
	auto.Version = 0
	auto.UpdatedAt = at(40)
	autoVer := &domain.DocumentVersion{DocumentID: doc.ID, Version: 0, Title: auto.Title, ContentMD: auto.ContentMD, WordCount: 9, CreatedBy: w.user.ID, CreatedAt: at(40)}
	must(t, st.UpdateDocument(ctx(), &auto, autoVer))
	if auto.Version != 3 {
		t.Fatalf("auto version not reflected on the caller struct: %d", auto.Version)
	}
	gotAuto, err := st.GetDocument(ctx(), w.space.ID, doc.ID)
	must(t, err)
	if gotAuto.Version != 3 || gotAuto.ContentMD != "auto versioned content" || gotAuto.WordCount != 9 || !gotAuto.UpdatedAt.Equal(at(40)) {
		t.Fatalf("auto-version update result: %+v", gotAuto)
	}
	gotV3, err := st.GetDocumentVersion(ctx(), doc.ID, 3)
	must(t, err)
	if gotV3.ContentMD != "auto versioned content" || gotV3.Version != 3 || gotV3.CreatedBy != w.user.ID {
		t.Fatalf("version 3 snapshot: %+v", gotV3)
	}
	versions, total, err = st.ListDocumentVersions(ctx(), doc.ID, 10, 0)
	must(t, err)
	if total != 3 || versions[0].Version != 3 || versions[1].Version != 2 || versions[2].Version != 1 {
		t.Fatalf("version ordering after 3 versions: total=%d %+v", total, versions)
	}

	// Wrong space and missing documents are not found; mismatched version
	// document ids are rejected.
	wrong := *gotAuto
	wrong.SpaceID = other.space.ID
	wrong.Title = "hijack"
	mustErr(t, st.UpdateDocument(ctx(), &wrong, nil), domain.ErrNotFound)
	missingDoc := *gotAuto
	missingDoc.ID = uid()
	mustErr(t, st.UpdateDocument(ctx(), &missingDoc, nil), domain.ErrNotFound)
	badDoc := *gotAuto
	badDoc.Version = 4
	mustFail(t, st.UpdateDocument(ctx(), &badDoc, &domain.DocumentVersion{DocumentID: uid(), Version: 4, Title: "x"}), "version document id mismatch")
	// The failed attempts left the document untouched.
	finalDoc, err := st.GetDocument(ctx(), w.space.ID, doc.ID)
	must(t, err)
	if finalDoc.Version != 3 || finalDoc.Title != "beta paper" || finalDoc.ContentMD != "auto versioned content" {
		t.Fatalf("failed updates changed the document: %+v", finalDoc)
	}

	// --- LaTeX canonical content: create, summary, search, version, update ----
	lwTex := bootstrap(t, st, "docs-tex", at(0))
	texDoc := &domain.Document{
		ID: uid(), SpaceID: lwTex.space.ID, Title: "LaTeX 论文",
		ContentTex: `\section{方法}` + "\n" + `我们提出\textbf{新方法}并报告 95\% 的结果。`,
		WordCount:  13, Version: 1, CreatedBy: lwTex.user.ID, UpdatedBy: lwTex.user.ID,
		CreatedAt: at(0), UpdatedAt: at(5),
	}
	texVer := &domain.DocumentVersion{
		DocumentID: texDoc.ID, Version: 1, Title: texDoc.Title,
		ContentTex: texDoc.ContentTex, WordCount: texDoc.WordCount, CreatedBy: lwTex.user.ID, CreatedAt: at(0),
	}
	must(t, st.CreateDocumentWithVersion(ctx(), texDoc, texVer))
	gotTex, err := st.GetDocument(ctx(), lwTex.space.ID, texDoc.ID)
	must(t, err)
	if gotTex.ContentTex != texDoc.ContentTex || gotTex.ContentMD != "" {
		t.Fatalf("LaTeX document round-trip: %+v", gotTex)
	}
	gotTexVer, err := st.GetDocumentVersion(ctx(), texDoc.ID, 1)
	must(t, err)
	if gotTexVer.ContentTex != texDoc.ContentTex {
		t.Fatalf("LaTeX version snapshot: %+v", gotTexVer)
	}
	texList, total, err := st.ListDocuments(ctx(), lwTex.space.ID, "", 10, 0)
	must(t, err)
	if total != 1 || len(texList) != 1 {
		t.Fatalf("LaTeX list: total=%d len=%d", total, len(texList))
	}
	// Excerpt comes from the LaTeX plain projection (no markup).
	if got := texList[0].Excerpt; !strings.Contains(got, "方法") || !strings.Contains(got, "新方法") || strings.Contains(got, `\textbf`) || strings.Contains(got, `\section`) {
		t.Fatalf("LaTeX excerpt = %q", got)
	}
	// Search matches LaTeX content too.
	found, total, err := st.ListDocuments(ctx(), lwTex.space.ID, "新方法", 10, 0)
	must(t, err)
	if total != 1 || len(found) != 1 || found[0].ID != texDoc.ID {
		t.Fatalf("search over content_tex: total=%d found=%+v", total, found)
	}
	// Content update switches canonical LaTeX and snapshots it.
	texNext := *gotTex
	texNext.ContentTex = `\section{结果}` + "\n" + `准确率提升。`
	texNext.WordCount = 7
	texNext.Version = 2
	texNext.UpdatedAt = at(9)
	must(t, st.UpdateDocument(ctx(), &texNext, &domain.DocumentVersion{
		DocumentID: texDoc.ID, Version: 2, Title: texNext.Title, ContentTex: texNext.ContentTex,
		WordCount: 7, CreatedBy: lwTex.user.ID, CreatedAt: at(9),
	}))
	gotTex2, err := st.GetDocument(ctx(), lwTex.space.ID, texDoc.ID)
	must(t, err)
	if gotTex2.ContentTex != texNext.ContentTex || gotTex2.ContentMD != "" || gotTex2.Version != 2 || gotTex2.WordCount != 7 {
		t.Fatalf("LaTeX update result: %+v", gotTex2)
	}
	gotTexV2, err := st.GetDocumentVersion(ctx(), texDoc.ID, 2)
	must(t, err)
	if gotTexV2.ContentTex != texNext.ContentTex || gotTexV2.WordCount != 7 {
		t.Fatalf("LaTeX version 2: %+v", gotTexV2)
	}

	// --- listing: ordering, search, pagination, excerpt truncation ----------
	lw := bootstrap(t, st, "docs-list", at(0))
	dA := createDoc(t, st, lw.space.ID, lw.user.ID, "Alpha Notes", "First document with 100% coverage", at(0), at(5))
	dB := createDoc(t, st, lw.space.ID, lw.user.ID, "Beta Draft", "Second document with ALPHA inside", at(0), at(10))
	dC := createDoc(t, st, lw.space.ID, lw.user.ID, "Gamma", "Third document", at(0), at(15))
	dD := createDoc(t, st, lw.space.ID, lw.user.ID, "alpha lowercase", "fourth document", at(0), at(20))
	longText := "# Heading\n\n" + strings.Repeat("word ", 80)
	dE := createDoc(t, st, lw.space.ID, lw.user.ID, "Long One", longText, at(0), at(25))

	all, total, err := st.ListDocuments(ctx(), lw.space.ID, "", 10, 0)
	must(t, err)
	if total != 5 || len(all) != 5 {
		t.Fatalf("list all: total=%d len=%d", total, len(all))
	}
	wantOrder := []string{dE.ID, dD.ID, dC.ID, dB.ID, dA.ID}
	for i, id := range wantOrder {
		if all[i].ID != id {
			t.Fatalf("updated_at ordering wrong at %d: got %s want %s", i, all[i].ID, id)
		}
	}
	if all[0].Excerpt == "" || !strings.HasSuffix(all[0].Excerpt, "…") {
		t.Fatalf("long excerpt not truncated with ellipsis: %q", all[0].Excerpt)
	}
	if n := runeLen(all[0].Excerpt); n != 160 {
		t.Fatalf("long excerpt length = %d runes, want 160", n)
	}
	containsAll(t, all[0].Excerpt, "Heading", "word")
	containsNone(t, all[0].Excerpt, "#", "\n")

	// Search is a case-insensitive literal substring over title and content.
	qAlpha, total, err := st.ListDocuments(ctx(), lw.space.ID, "ALPHA", 10, 0)
	must(t, err)
	if total != 3 || len(qAlpha) != 3 {
		t.Fatalf("q=ALPHA: total=%d len=%d", total, len(qAlpha))
	}
	if qAlpha[0].ID != dD.ID || qAlpha[1].ID != dB.ID || qAlpha[2].ID != dA.ID {
		t.Fatalf("q=ALPHA order: got %v", idsOfDocs(qAlpha))
	}
	qPercent, total, err := st.ListDocuments(ctx(), lw.space.ID, "100%", 10, 0)
	must(t, err)
	if total != 1 || len(qPercent) != 1 || qPercent[0].ID != dA.ID {
		t.Fatalf("q=100%% should match literally: total=%d ids=%v", total, idsOfDocs(qPercent))
	}
	qCase, total, err := st.ListDocuments(ctx(), lw.space.ID, "gAmMa", 10, 0)
	must(t, err)
	if total != 1 || qCase[0].ID != dC.ID {
		t.Fatalf("q=gAmMa: total=%d ids=%v", total, idsOfDocs(qCase))
	}
	qNone, total, err := st.ListDocuments(ctx(), lw.space.ID, "zzz-no-match", 10, 0)
	must(t, err)
	if total != 0 || len(qNone) != 0 || qNone == nil {
		t.Fatalf("q no match: total=%d slice=%#v", total, qNone)
	}
	// Other spaces are not visible.
	none, total, err := st.ListDocuments(ctx(), other.space.ID, "", 10, 0)
	must(t, err)
	if total != 0 || len(none) != 0 || none == nil {
		t.Fatalf("other space docs: total=%d slice=%#v", total, none)
	}

	// Pagination.
	page1, total, err := st.ListDocuments(ctx(), lw.space.ID, "", 2, 0)
	must(t, err)
	if total != 5 || len(page1) != 2 || page1[0].ID != dE.ID || page1[1].ID != dD.ID {
		t.Fatalf("page1: total=%d ids=%v", total, idsOfDocs(page1))
	}
	page2, total, err := st.ListDocuments(ctx(), lw.space.ID, "", 2, 2)
	must(t, err)
	if total != 5 || len(page2) != 2 || page2[0].ID != dC.ID || page2[1].ID != dB.ID {
		t.Fatalf("page2: total=%d ids=%v", total, idsOfDocs(page2))
	}
	page3, total, err := st.ListDocuments(ctx(), lw.space.ID, "", 2, 4)
	must(t, err)
	if total != 5 || len(page3) != 1 || page3[0].ID != dA.ID {
		t.Fatalf("page3: total=%d ids=%v", total, idsOfDocs(page3))
	}
	pageEnd, total, err := st.ListDocuments(ctx(), lw.space.ID, "", 2, 50)
	must(t, err)
	if total != 5 || len(pageEnd) != 0 || pageEnd == nil {
		t.Fatalf("pageEnd: total=%d slice=%#v", total, pageEnd)
	}
	allByZeroLimit, total, err := st.ListDocuments(ctx(), lw.space.ID, "", 0, 0)
	must(t, err)
	if total != 5 || len(allByZeroLimit) != 5 {
		t.Fatalf("limit<=0 should mean no limit: total=%d len=%d", total, len(allByZeroLimit))
	}
	count, err := st.CountDocuments(ctx(), lw.space.ID)
	must(t, err)
	if count != 5 {
		t.Fatalf("CountDocuments = %d, want 5", count)
	}
	countOther, err := st.CountDocuments(ctx(), other.space.ID)
	must(t, err)
	if countOther != 0 {
		t.Fatalf("CountDocuments(other) = %d, want 0", countOther)
	}

	// --- delete: scoped, cascades versions, clears runs.document_id ---------
	dw := bootstrap(t, st, "docs-del", at(0))
	delDoc := createDoc(t, st, dw.space.ID, dw.user.ID, "To Delete", "delete me", at(0), at(0))
	keepDoc := createDoc(t, st, dw.space.ID, dw.user.ID, "To Keep", "keep me", at(0), at(1))
	run := &domain.Run{ID: uid(), SpaceID: dw.space.ID, UserID: dw.user.ID, Kind: domain.RunKindCompose, Status: domain.RunRunning, DocumentID: delDoc.ID, CreatedAt: at(0)}
	must(t, st.CreateRun(ctx(), run))

	mustErr(t, st.DeleteDocument(ctx(), other.space.ID, delDoc.ID), domain.ErrNotFound)
	// still there after the failed attempt
	_, err = st.GetDocument(ctx(), dw.space.ID, delDoc.ID)
	must(t, err)
	must(t, st.DeleteDocument(ctx(), dw.space.ID, delDoc.ID))
	_, err = st.GetDocument(ctx(), dw.space.ID, delDoc.ID)
	mustErr(t, err, domain.ErrNotFound)
	_, err = st.GetDocumentVersion(ctx(), delDoc.ID, 1)
	mustErr(t, err, domain.ErrNotFound)
	_, total, err = st.ListDocumentVersions(ctx(), delDoc.ID, 10, 0)
	must(t, err)
	if total != 0 {
		t.Fatalf("versions survived document delete: total=%d", total)
	}
	gotRun, err := st.GetRun(ctx(), dw.space.ID, run.ID)
	must(t, err)
	if gotRun.DocumentID != "" {
		t.Fatalf("run.document_id = %q after document delete, want empty", gotRun.DocumentID)
	}
	// The sibling document is untouched.
	_, err = st.GetDocument(ctx(), dw.space.ID, keepDoc.ID)
	must(t, err)
	mustErr(t, st.DeleteDocument(ctx(), dw.space.ID, delDoc.ID), domain.ErrNotFound)
	mustErr(t, st.DeleteDocument(ctx(), dw.space.ID, uid()), domain.ErrNotFound)
}

func idsOfDocs(docs []domain.DocumentSummary) []string {
	out := make([]string, 0, len(docs))
	for _, d := range docs {
		out = append(out, d.ID)
	}
	return out
}
