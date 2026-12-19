package aiapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo"
)

func TestDocumentsCRUDVersioningExport(t *testing.T) {
	env := newTestEnv(t)

	// Create: version 1, server-computed word count, content_json null, audit.
	w := env.request(http.MethodPost, "/api/v1/documents", map[string]any{
		"title":      "论文初稿",
		"content_md": "# 标题\n\n这是正文。Hello world",
	})
	env.expectStatus(w, http.StatusCreated)
	if !strings.Contains(w.Body.String(), `"content_json":null`) {
		t.Fatalf("expected content_json null in response, got %s", w.Body.String())
	}
	var doc domain.Document
	env.data(w, &doc)
	if doc.Version != 1 || doc.Title != "论文初稿" || doc.SpaceID != env.space.ID || doc.CreatedBy != env.user.ID {
		t.Fatalf("unexpected created doc: %+v", doc)
	}
	if doc.WordCount != 8 { // 标题(2) + 这是正文(4) + Hello + world
		t.Fatalf("word_count = %d, want 8", doc.WordCount)
	}
	if len(env.auditActions()) == 0 {
		t.Fatalf("expected document.create audit log")
	}
	if got := env.auditActions()[0]; got.Action != "document.create" || got.Metadata["title"] != "论文初稿" || got.Metadata["version"] != float64(1) {
		t.Fatalf("unexpected create audit: %+v", got)
	}
	if _, leaked := env.auditActions()[0].Metadata["content_md"]; leaked {
		t.Fatalf("audit metadata must not include content")
	}

	// Title-only PATCH: version unchanged, no new snapshot.
	w = env.request(http.MethodPatch, "/api/v1/documents/"+doc.ID, map[string]any{"title": "新标题"})
	env.expectStatus(w, http.StatusOK)
	var patched domain.Document
	env.data(w, &patched)
	if patched.Version != 1 || patched.Title != "新标题" || patched.ContentMD != doc.ContentMD {
		t.Fatalf("title-only patch changed version/content: %+v", patched)
	}

	// Content PATCH: version 2, snapshot stored.
	w = env.request(http.MethodPatch, "/api/v1/documents/"+doc.ID, map[string]any{
		"content_md":    "# 新标题\n\n新的正文。",
		"version_label": "二稿",
	})
	env.expectStatus(w, http.StatusOK)
	var v2 domain.Document
	env.data(w, &v2)
	if v2.Version != 2 || v2.Title != "新标题" || v2.WordCount != 7 { // 新标题(3) + 新的正文(4)
		t.Fatalf("unexpected content patch result: %+v", v2)
	}

	// content_json-only PATCH: version unchanged, JSON persisted and returned.
	w = env.request(http.MethodPatch, "/api/v1/documents/"+doc.ID, map[string]any{
		"content_json": map[string]any{"root": map[string]any{"type": "root"}},
	})
	env.expectStatus(w, http.StatusOK)
	var v2json domain.Document
	env.data(w, &v2json)
	if v2json.Version != 2 {
		t.Fatalf("content_json-only patch bumped version to %d", v2json.Version)
	}
	var cj map[string]any
	if err := json.Unmarshal(v2json.ContentJSON, &cj); err != nil || cj["root"] == nil {
		t.Fatalf("content_json not returned as object: %s (%v)", string(v2json.ContentJSON), err)
	}

	// versions list: newest first, total 2, label on v2.
	w = env.request(http.MethodGet, "/api/v1/documents/"+doc.ID+"/versions", nil)
	env.expectStatus(w, http.StatusOK)
	var versions struct {
		Items  []domain.DocumentVersionSummary `json:"items"`
		Total  int                             `json:"total"`
		Limit  int                             `json:"limit"`
		Offset int                             `json:"offset"`
	}
	env.data(w, &versions)
	if versions.Total != 2 || len(versions.Items) != 2 || versions.Items[0].Version != 2 || versions.Items[0].Label != "二稿" || versions.Items[1].Version != 1 {
		t.Fatalf("unexpected versions: %+v", versions)
	}

	// version 1 detail: original title + content.
	w = env.request(http.MethodGet, "/api/v1/documents/"+doc.ID+"/versions/1", nil)
	env.expectStatus(w, http.StatusOK)
	var v1 domain.DocumentVersion
	env.data(w, &v1)
	if v1.Title != "论文初稿" || v1.ContentMD != doc.ContentMD {
		t.Fatalf("unexpected version 1: %+v", v1)
	}
	// Non-existent version -> 404.
	env.expectStatus(env.request(http.MethodGet, "/api/v1/documents/"+doc.ID+"/versions/9", nil), http.StatusNotFound)

	// Export md: raw markdown with attachment headers.
	w = env.request(http.MethodGet, "/api/v1/documents/"+doc.ID+"/export?format=md", nil)
	env.expectStatus(w, http.StatusOK)
	if w.Body.String() != "# 新标题\n\n新的正文。" {
		t.Fatalf("md export body = %q", w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/markdown") {
		t.Fatalf("md export content-type = %q", ct)
	}
	cd := w.Header().Get("Content-Disposition")
	if !strings.HasPrefix(cd, "attachment;") || !strings.Contains(cd, "filename*=UTF-8''") {
		t.Fatalf("unexpected content-disposition: %q", cd)
	}
	// Export txt: markdown syntax minimally stripped.
	w = env.request(http.MethodGet, "/api/v1/documents/"+doc.ID+"/export?format=txt", nil)
	env.expectStatus(w, http.StatusOK)
	if strings.Contains(w.Body.String(), "#") || !strings.Contains(w.Body.String(), "新标题") {
		t.Fatalf("txt export body = %q", w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("txt export content-type = %q", ct)
	}
	// Bad format.
	env.expectStatus(env.request(http.MethodGet, "/api/v1/documents/"+doc.ID+"/export?format=pdf", nil), http.StatusBadRequest)

	// List: search, pagination, newest-updated first.
	other := env.createDoc("机器学习导论", "机器学习是人工智能的一个分支。")
	w = env.request(http.MethodGet, "/api/v1/documents?q=机器学习", nil)
	env.expectStatus(w, http.StatusOK)
	var list struct {
		Items  []domain.DocumentSummary `json:"items"`
		Total  int                      `json:"total"`
		Limit  int                      `json:"limit"`
		Offset int                      `json:"offset"`
	}
	env.data(w, &list)
	if list.Total != 1 || len(list.Items) != 1 || list.Items[0].ID != other.ID {
		t.Fatalf("search list = %+v", list)
	}
	if !strings.Contains(list.Items[0].Excerpt, "机器学习") {
		t.Fatalf("excerpt missing content: %q", list.Items[0].Excerpt)
	}
	w = env.request(http.MethodGet, "/api/v1/documents?limit=1&offset=0", nil)
	env.expectStatus(w, http.StatusOK)
	var page struct {
		Items  []domain.DocumentSummary `json:"items"`
		Total  int                      `json:"total"`
		Limit  int                      `json:"limit"`
		Offset int                      `json:"offset"`
	}
	env.data(w, &page)
	if page.Total != 2 || len(page.Items) != 1 || page.Limit != 1 || page.Offset != 0 {
		t.Fatalf("paginated list = %+v", page)
	}
	if page.Items[0].ID != other.ID {
		t.Fatalf("newest-updated document should be first, got %s", page.Items[0].ID)
	}

	// Delete: 204, then 404, audit recorded.
	w = env.request(http.MethodDelete, "/api/v1/documents/"+doc.ID, nil)
	env.expectStatus(w, http.StatusNoContent)
	env.expectStatus(env.request(http.MethodGet, "/api/v1/documents/"+doc.ID, nil), http.StatusNotFound)
	env.expectStatus(env.request(http.MethodDelete, "/api/v1/documents/"+doc.ID, nil), http.StatusNotFound)
	var actions []string
	for _, a := range env.auditActions() {
		actions = append(actions, a.Action)
	}
	joined := strings.Join(actions, ",")
	for _, want := range []string{"document.create", "document.update", "document.delete"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("audit actions %q missing %q", joined, want)
		}
	}
}

func TestDocumentValidationQuotaAndIsolation(t *testing.T) {
	env := newTestEnv(t)

	// Invalid titles.
	for _, title := range []string{"", "   ", strings.Repeat("长", 161)} {
		w := env.request(http.MethodPost, "/api/v1/documents", map[string]any{"title": title})
		env.expectStatus(w, http.StatusBadRequest)
		if code, _ := env.errorBody(w); code != "validation_error" {
			t.Fatalf("bad title error code = %q", code)
		}
	}
	// Content too large (> 2 MB).
	w := env.request(http.MethodPost, "/api/v1/documents", map[string]any{"content_md": strings.Repeat("a", (2<<20)+1)})
	env.expectStatus(w, http.StatusBadRequest)
	// Malformed JSON body.
	env.expectStatus(env.request(http.MethodPost, "/api/v1/documents", "not json"), http.StatusBadRequest)
	// Empty body.
	env.expectStatus(env.request(http.MethodPost, "/api/v1/documents", nil), http.StatusBadRequest)

	doc := env.createDoc("配额文档", "正文")
	// content_json null clears; invalid JSON is rejected at decode.
	w = env.request(http.MethodPatch, "/api/v1/documents/"+doc.ID, map[string]any{"content_json": nil})
	env.expectStatus(w, http.StatusOK)

	// Quota: MaxDocuments=1 now blocks a second document with 402.
	env.cfg.Quota.MaxDocuments = 1
	w = env.request(http.MethodPost, "/api/v1/documents", map[string]any{"title": "第二篇"})
	env.expectStatus(w, http.StatusPaymentRequired)
	if code, _ := env.errorBody(w); code != "quota_exceeded" {
		t.Fatalf("quota error code = %q", code)
	}

	// Cross-space isolation: an outsider sees 404 for the doc and cannot list it.
	outsider := env.addOutsider("outsider@example.com")
	env.expectStatus(env.requestAs(outsider, http.MethodGet, "/api/v1/documents/"+doc.ID, nil), http.StatusNotFound)
	env.expectStatus(env.requestAs(outsider, http.MethodPatch, "/api/v1/documents/"+doc.ID, map[string]any{"title": "偷改"}), http.StatusNotFound)
	env.expectStatus(env.requestAs(outsider, http.MethodDelete, "/api/v1/documents/"+doc.ID, nil), http.StatusNotFound)
	w = env.requestAs(outsider, http.MethodGet, "/api/v1/documents", nil)
	env.expectStatus(w, http.StatusOK)
	var list struct {
		Items []domain.DocumentSummary `json:"items"`
		Total int                      `json:"total"`
	}
	env.data(w, &list)
	if list.Total != 0 {
		t.Fatalf("outsider sees %d documents", list.Total)
	}
}

// conflictStore injects one optimistic-concurrency conflict on UpdateDocument.
type conflictStore struct {
	repo.Store
	docID string
	once  sync.Once
}

func (s *conflictStore) UpdateDocument(ctx context.Context, doc *domain.Document, version *domain.DocumentVersion) error {
	inject := false
	s.once.Do(func() { inject = true })
	if inject && doc.ID == s.docID {
		return domain.ErrConflict
	}
	return s.Store.UpdateDocument(ctx, doc, version)
}

func TestDocumentLatexContentAndExport(t *testing.T) {
	env := newTestEnv(t)

	// Create a LaTeX-native document: content_tex is canonical and word count
	// comes from the LaTeX plain projection.
	tex1 := `\section{引言}` + "\n" + `本文提出\textbf{新方法}，准确率为 95\%。`
	w := env.request(http.MethodPost, "/api/v1/documents", map[string]any{
		"title":       "LaTeX 论文",
		"content_tex": tex1,
	})
	env.expectStatus(w, http.StatusCreated)
	var doc domain.Document
	env.data(w, &doc)
	if doc.ContentTex != tex1 || doc.ContentMD != "" {
		t.Fatalf("unexpected LaTeX create: %+v", doc)
	}
	// WordCount counts Han chars and Latin/number runs: 引言(2)+本文提出(4)+新方法(3)+准确率为(4)+95(1)=14.
	if doc.WordCount != 14 {
		t.Fatalf("word_count = %d, want 14", doc.WordCount)
	}

	// PATCH content_tex creates version 2 with the snapshot carrying content_tex.
	tex2 := `\section{方法}` + "\n" + `实验设置如下。`
	w = env.request(http.MethodPatch, "/api/v1/documents/"+doc.ID, map[string]any{
		"content_tex":   tex2,
		"version_label": "LaTeX 二稿",
	})
	env.expectStatus(w, http.StatusOK)
	var v2 domain.Document
	env.data(w, &v2)
	if v2.Version != 2 || v2.ContentTex != tex2 || v2.ContentMD != "" || v2.WordCount != 8 { // 方法(2)+实验设置如下(6)
		t.Fatalf("unexpected LaTeX patch: %+v", v2)
	}
	w = env.request(http.MethodGet, "/api/v1/documents/"+doc.ID+"/versions/1", nil)
	env.expectStatus(w, http.StatusOK)
	var ver1 domain.DocumentVersion
	env.data(w, &ver1)
	if ver1.ContentTex != tex1 || ver1.ContentMD != "" {
		t.Fatalf("version 1 snapshot = %+v", ver1)
	}

	// Export tex returns the LaTeX source with .tex headers.
	w = env.request(http.MethodGet, "/api/v1/documents/"+doc.ID+"/export?format=tex", nil)
	env.expectStatus(w, http.StatusOK)
	if w.Body.String() != tex2 {
		t.Fatalf("tex export body = %q", w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/x-tex") {
		t.Fatalf("tex export content-type = %q", ct)
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.Contains(cd, ".tex") {
		t.Fatalf("tex export disposition = %q", cd)
	}
	// Export txt strips LaTeX markup.
	w = env.request(http.MethodGet, "/api/v1/documents/"+doc.ID+"/export?format=txt", nil)
	env.expectStatus(w, http.StatusOK)
	if body := w.Body.String(); strings.Contains(body, `\section`) || !strings.Contains(body, "方法") || !strings.Contains(body, "实验设置如下") {
		t.Fatalf("txt export body = %q", body)
	}

	// Legacy Markdown document: GET derives an editable content_tex view and
	// export=tex converts it, while md export still returns the Markdown.
	legacy := env.createDoc("旧版文档", "# 标题\n\n旧的**正文**。")
	w = env.request(http.MethodGet, "/api/v1/documents/"+legacy.ID, nil)
	env.expectStatus(w, http.StatusOK)
	var gotLegacy domain.Document
	env.data(w, &gotLegacy)
	if gotLegacy.ContentMD != "# 标题\n\n旧的**正文**。" || !strings.Contains(gotLegacy.ContentTex, `\section{标题}`) || !strings.Contains(gotLegacy.ContentTex, `\textbf{正文}`) {
		t.Fatalf("legacy derived view: md=%q tex=%q", gotLegacy.ContentMD, gotLegacy.ContentTex)
	}
	w = env.request(http.MethodGet, "/api/v1/documents/"+legacy.ID+"/export?format=tex", nil)
	env.expectStatus(w, http.StatusOK)
	if body := w.Body.String(); !strings.Contains(body, `\section{标题}`) || !strings.Contains(body, `\textbf{正文}`) {
		t.Fatalf("legacy tex export body = %q", body)
	}
	w = env.request(http.MethodGet, "/api/v1/documents/"+legacy.ID+"/export?format=md", nil)
	env.expectStatus(w, http.StatusOK)
	if w.Body.String() != "# 标题\n\n旧的**正文**。" {
		t.Fatalf("legacy md export body = %q", w.Body.String())
	}

	// Saving LaTeX content on a legacy document persists content_tex and drops
	// the stale Markdown projection.
	w = env.request(http.MethodPatch, "/api/v1/documents/"+legacy.ID, map[string]any{
		"content_tex": `\section{新标题}` + "\n" + `新的正文。`,
	})
	env.expectStatus(w, http.StatusOK)
	var migrated domain.Document
	env.data(w, &migrated)
	if migrated.ContentMD != "" || !strings.Contains(migrated.ContentTex, `\section{新标题}`) || migrated.Version != 2 {
		t.Fatalf("legacy migration result: %+v", migrated)
	}

	// An older client saving Markdown retires the stored LaTeX source so the
	// Markdown update stays canonical; the response shows the derived LaTeX view.
	w = env.request(http.MethodPatch, "/api/v1/documents/"+doc.ID, map[string]any{"content_md": "旧客户端写入"})
	env.expectStatus(w, http.StatusOK)
	var mdAgain domain.Document
	env.data(w, &mdAgain)
	if mdAgain.ContentMD != "旧客户端写入" || mdAgain.ContentTex != "旧客户端写入" || mdAgain.Version != 3 {
		t.Fatalf("markdown fallback result: %+v", mdAgain)
	}
	w = env.request(http.MethodGet, "/api/v1/documents/"+doc.ID+"/export?format=tex", nil)
	env.expectStatus(w, http.StatusOK)
	if w.Body.String() != "旧客户端写入" {
		t.Fatalf("derived tex export after markdown fallback = %q", w.Body.String())
	}

	// Oversized content_tex is rejected.
	w = env.request(http.MethodPost, "/api/v1/documents", map[string]any{"content_tex": strings.Repeat("a", (2<<20)+1)})
	env.expectStatus(w, http.StatusBadRequest)
}

func TestDocumentVersionConflict409(t *testing.T) {
	env := newTestEnv(t)
	doc := env.createDoc("并发文档", "第一版")
	env.mod.store = &conflictStore{Store: env.store, docID: doc.ID}

	w := env.request(http.MethodPatch, "/api/v1/documents/"+doc.ID, map[string]any{"content_md": "第二版"})
	env.expectStatus(w, http.StatusConflict)
	code, _ := env.errorBody(w)
	if code != "conflict" {
		t.Fatalf("conflict code = %q", code)
	}
	// The stored document is unchanged after the rejected update.
	cur, err := env.store.GetDocument(context.Background(), env.space.ID, doc.ID)
	if err != nil || cur.Version != 1 || cur.ContentMD != "第一版" {
		t.Fatalf("stored doc changed after conflict: %+v err=%v", cur, err)
	}
	// Retrying succeeds and creates version 2.
	w = env.request(http.MethodPatch, "/api/v1/documents/"+doc.ID, map[string]any{"content_md": "第二版"})
	env.expectStatus(w, http.StatusOK)
	var updated domain.Document
	env.data(w, &updated)
	if updated.Version != 2 {
		t.Fatalf("retry version = %d, want 2", updated.Version)
	}
}
