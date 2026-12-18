package aiapi

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"deepwrite/api/internal/config"
	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/infra/queue"
	"deepwrite/api/internal/infra/storage"
	"deepwrite/api/internal/providers"
	"deepwrite/api/internal/providers/embed"
	"deepwrite/api/internal/providers/search"
	"deepwrite/api/internal/repo"
	"deepwrite/api/internal/service/rag"
)

// buildDOCX builds a minimal .docx archive with the given paragraphs.
func buildDOCX(t *testing.T, paragraphs ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatalf("zip create: %v", err)
	}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	for _, p := range paragraphs {
		b.WriteString(`<w:p><w:r><w:t>` + p + `</w:t></w:r></w:p>`)
	}
	b.WriteString(`</w:body></w:document>`)
	if _, err := f.Write([]byte(b.String())); err != nil {
		t.Fatalf("zip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func runSummaries(t *testing.T, env *testEnv, filter repo.RunFilter) []domain.RunSummary {
	t.Helper()
	runs, _, err := env.store.ListRuns(context.Background(), env.space.ID, filter, 100, 0)
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	return runs
}

func TestKnowledgeBaseCRUDAndQuota(t *testing.T) {
	env := newTestEnv(t)

	// Validation.
	env.expectStatus(env.request(http.MethodPost, "/api/v1/knowledge-bases", map[string]any{"name": "  "}), http.StatusBadRequest)
	env.expectStatus(env.request(http.MethodPost, "/api/v1/knowledge-bases", map[string]any{"name": strings.Repeat("长", 81)}), http.StatusBadRequest)
	env.expectStatus(env.request(http.MethodPost, "/api/v1/knowledge-bases", map[string]any{"name": "ok", "description": strings.Repeat("长", 501)}), http.StatusBadRequest)

	w := env.request(http.MethodPost, "/api/v1/knowledge-bases", map[string]any{"name": "文献库", "description": "课程材料"})
	env.expectStatus(w, http.StatusCreated)
	var kb domain.KnowledgeBase
	env.data(w, &kb)
	if kb.Name != "文献库" || kb.Description != "课程材料" || kb.SpaceID != env.space.ID || kb.CreatedBy != env.user.ID || kb.SourceCount != 0 || kb.ChunkCount != 0 {
		t.Fatalf("unexpected created KB: %+v", kb)
	}

	// List.
	w = env.request(http.MethodGet, "/api/v1/knowledge-bases", nil)
	env.expectStatus(w, http.StatusOK)
	var list struct {
		Items []domain.KnowledgeBase `json:"items"`
		Total int                    `json:"total"`
	}
	env.data(w, &list)
	if list.Total != 1 || len(list.Items) != 1 || list.Items[0].ID != kb.ID {
		t.Fatalf("unexpected KB list: %+v", list)
	}

	// Detail includes an empty sources array.
	w = env.request(http.MethodGet, "/api/v1/knowledge-bases/"+kb.ID, nil)
	env.expectStatus(w, http.StatusOK)
	var detail struct {
		ID          string          `json:"id"`
		SourceCount int             `json:"source_count"`
		ChunkCount  int             `json:"chunk_count"`
		Sources     []domain.Source `json:"sources"`
	}
	env.data(w, &detail)
	if detail.ID != kb.ID || detail.Sources == nil || len(detail.Sources) != 0 {
		t.Fatalf("unexpected KB detail: %+v", detail)
	}

	// Patch name/description.
	w = env.request(http.MethodPatch, "/api/v1/knowledge-bases/"+kb.ID, map[string]any{"name": "课程文献库"})
	env.expectStatus(w, http.StatusOK)
	var updated domain.KnowledgeBase
	env.data(w, &updated)
	if updated.Name != "课程文献库" || updated.Description != "课程材料" {
		t.Fatalf("unexpected patched KB: %+v", updated)
	}
	env.expectStatus(env.request(http.MethodPatch, "/api/v1/knowledge-bases/"+kb.ID, map[string]any{"name": ""}), http.StatusBadRequest)
	env.expectStatus(env.request(http.MethodPatch, "/api/v1/knowledge-bases/00000000-0000-0000-0000-000000000000", map[string]any{"name": "x"}), http.StatusNotFound)

	// Quota.
	env.cfg.Quota.MaxKnowledgeBases = 1
	w = env.request(http.MethodPost, "/api/v1/knowledge-bases", map[string]any{"name": "超出配额"})
	env.expectStatus(w, http.StatusPaymentRequired)
	if code, _ := env.errorBody(w); code != "quota_exceeded" {
		t.Fatalf("KB quota code = %q", code)
	}

	// Audit + delete.
	env.cfg.Quota.MaxKnowledgeBases = 5
	env.expectStatus(env.request(http.MethodDelete, "/api/v1/knowledge-bases/"+kb.ID, nil), http.StatusNoContent)
	env.expectStatus(env.request(http.MethodGet, "/api/v1/knowledge-bases/"+kb.ID, nil), http.StatusNotFound)
	env.expectStatus(env.request(http.MethodDelete, "/api/v1/knowledge-bases/"+kb.ID, nil), http.StatusNotFound)
	actions := ""
	for _, a := range env.auditActions() {
		actions += a.Action + ","
	}
	for _, want := range []string{"kb.create", "kb.update", "kb.delete"} {
		if !strings.Contains(actions, want) {
			t.Fatalf("audit actions %q missing %q", actions, want)
		}
	}

	// Cross-space isolation.
	outsider := env.addOutsider("outsider2@example.com")
	kb2 := env.createKB("私有知识库")
	w = env.requestAs(outsider, http.MethodGet, "/api/v1/knowledge-bases/"+kb2.ID, nil)
	env.expectStatus(w, http.StatusNotFound)
	w = env.requestAs(outsider, http.MethodGet, "/api/v1/knowledge-bases", nil)
	env.expectStatus(w, http.StatusOK)
	env.data(w, &list)
	if list.Total != 0 {
		t.Fatalf("outsider sees %d KBs", list.Total)
	}
	// A foreign KB id in retrieve is 404.
	w = env.requestAs(outsider, http.MethodPost, "/api/v1/knowledge-bases/"+kb2.ID+"/retrieve", map[string]any{"query": "x"})
	env.expectStatus(w, http.StatusNotFound)
}

func TestTextIngestionRetrievalAndCaches(t *testing.T) {
	env := newTestEnv(t)
	env.startWorker()
	kb := env.createKB("研究资料")
	note := env.createNoteSource(kb.ID, "注意力机制笔记",
		"注意力机制是 Transformer 模型的核心组件。它通过查询、键和值计算权重，使模型能够关注输入中的相关部分。多头注意力进一步提升了表达能力。")
	if note.Status != domain.SourcePending || note.Type != domain.SourceTypeNote || note.URI != "" {
		t.Fatalf("unexpected created note source: %+v", note)
	}
	ready := env.waitSource(kb.ID, note.ID, 3*time.Second, domain.SourceReady)
	if ready.ChunkCount <= 0 || ready.Error != "" || ready.ChunkCount != ready.ChunkCount {
		t.Fatalf("unexpected ready source: %+v", ready)
	}

	// KB detail: counts and sources.
	w := env.request(http.MethodGet, "/api/v1/knowledge-bases/"+kb.ID, nil)
	env.expectStatus(w, http.StatusOK)
	var detail struct {
		SourceCount int             `json:"source_count"`
		ChunkCount  int             `json:"chunk_count"`
		Sources     []domain.Source `json:"sources"`
	}
	env.data(w, &detail)
	if detail.SourceCount != 1 || detail.ChunkCount != ready.ChunkCount || len(detail.Sources) != 1 || detail.Sources[0].ID != note.ID || detail.Sources[0].Status != domain.SourceReady {
		t.Fatalf("unexpected KB detail after ingest: %+v", detail)
	}

	// Retrieve: chunks + latency + cache_hit false, then true.
	w = env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/retrieve", map[string]any{"query": "注意力机制", "top_k": 3})
	env.expectStatus(w, http.StatusOK)
	var res struct {
		Chunks    []domain.RetrievedChunk `json:"chunks"`
		LatencyMS *int64                  `json:"latency_ms"`
		CacheHit  bool                    `json:"cache_hit"`
	}
	env.data(w, &res)
	if len(res.Chunks) == 0 || res.LatencyMS == nil || res.CacheHit {
		t.Fatalf("unexpected first retrieval: %+v", res)
	}
	ch := res.Chunks[0]
	if ch.ChunkID == "" || ch.SourceID != note.ID || ch.SourceTitle != "注意力机制笔记" || ch.Content == "" || ch.Score <= 0 || ch.Ordinal != 0 || ch.URL != "" {
		t.Fatalf("unexpected retrieved chunk: %+v", ch)
	}
	w = env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/retrieve", map[string]any{"query": "注意力机制", "top_k": 3})
	env.expectStatus(w, http.StatusOK)
	var res2 struct {
		Chunks   []domain.RetrievedChunk `json:"chunks"`
		CacheHit bool                    `json:"cache_hit"`
	}
	env.data(w, &res2)
	if !res2.CacheHit || len(res2.Chunks) != len(res.Chunks) || res2.Chunks[0].ChunkID != ch.ChunkID {
		t.Fatalf("second identical retrieval should hit cache: %+v", res2)
	}

	// Query embedding and RAG caches exist under the documented key shapes.
	q := rag.NormalizeQuery("注意力机制")
	if _, ok, _ := env.cache.Get(context.Background(), rag.QueryEmbeddingKey(env.mod.embed, q)); !ok {
		t.Fatalf("query embedding cache key missing")
	}
	if _, ok, _ := env.cache.Get(context.Background(), rag.RAGCacheKey(env.space.ID, []string{kb.ID}, 3, 3, q)); !ok {
		t.Fatalf("rag cache key missing")
	}

	// A different query misses; a changed top_k misses (different cache key).
	w = env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/retrieve", map[string]any{"query": "多头注意力", "top_k": 3})
	env.expectStatus(w, http.StatusOK)
	env.data(w, &res2)
	if res2.CacheHit {
		t.Fatalf("different query must miss the RAG cache")
	}
	w = env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/retrieve", map[string]any{"query": "注意力机制", "top_k": 2})
	env.expectStatus(w, http.StatusOK)
	env.data(w, &res2)
	if res2.CacheHit {
		t.Fatalf("different top_k must miss the RAG cache")
	}

	// Any KB/source change invalidates the space's RAG cache prefix.
	note2 := env.createNoteSource(kb.ID, "第二份笔记", "机器学习是人工智能的重要分支，强调从数据中学习规律。")
	env.waitSource(kb.ID, note2.ID, 3*time.Second, domain.SourceReady)
	if _, ok, _ := env.cache.Get(context.Background(), rag.RAGCacheKey(env.space.ID, []string{kb.ID}, 3, 3, q)); ok {
		t.Fatalf("RAG cache should be invalidated after a source is added")
	}
	w = env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/retrieve", map[string]any{"query": "注意力机制", "top_k": 3})
	env.expectStatus(w, http.StatusOK)
	env.data(w, &res2)
	if res2.CacheHit {
		t.Fatalf("retrieval after invalidation should be a miss")
	}
	if len(res2.Chunks) == 0 {
		t.Fatalf("retrieval after invalidation returned no chunks")
	}

	// Validation.
	env.expectStatus(env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/retrieve", map[string]any{"query": "  "}), http.StatusBadRequest)
	env.expectStatus(env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/retrieve", map[string]any{"query": "x", "top_k": 21}), http.StatusBadRequest)
	env.expectStatus(env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/retrieve", map[string]any{"query": "x", "top_k": -1}), http.StatusBadRequest)
	env.expectStatus(env.request(http.MethodPost, "/api/v1/knowledge-bases/00000000-0000-0000-0000-000000000000/retrieve", map[string]any{"query": "x"}), http.StatusNotFound)

	// Sources are listed newest first in KB detail.
	w = env.request(http.MethodGet, "/api/v1/knowledge-bases/"+kb.ID, nil)
	env.expectStatus(w, http.StatusOK)
	env.data(w, &detail)
	if len(detail.Sources) != 2 || detail.Sources[0].ID != note2.ID {
		t.Fatalf("sources not newest-first: %+v", detail.Sources)
	}
}

func TestFileUploadIngestionAndValidation(t *testing.T) {
	env := newTestEnv(t)
	env.startWorker()
	kb := env.createKB("资料库")

	// --- text file ---
	content := "机器学习是人工智能的重要分支。它研究如何从数据中学习规律，并用于预测与决策。\n\n深度学习是机器学习的一个方向，依赖多层神经网络。"
	w := env.uploadFile("/api/v1/knowledge-bases/"+kb.ID+"/sources/file", "机器学习笔记.txt", []byte(content))
	env.expectStatus(w, http.StatusAccepted)
	var src domain.Source
	env.data(w, &src)
	if src.Type != domain.SourceTypeFile || src.Title != "机器学习笔记" || src.MimeType != "text/plain" || src.Status != domain.SourcePending || src.SizeBytes != int64(len(content)) {
		t.Fatalf("unexpected uploaded source: %+v", src)
	}
	if wantPrefix := "sources/" + env.space.ID + "/" + src.ID + ".txt"; src.URI != wantPrefix {
		t.Fatalf("storage key = %q, want %q", src.URI, wantPrefix)
	}
	ready := env.waitSource(kb.ID, src.ID, 3*time.Second, domain.SourceReady)
	if ready.ChunkCount <= 0 {
		t.Fatalf("file source produced no chunks: %+v", ready)
	}
	// Stored object exists and is readable.
	rc, err := env.mod.storage.Get(context.Background(), src.URI)
	if err != nil {
		t.Fatalf("stored object missing: %v", err)
	}
	got, _ := io.ReadAll(rc)
	rc.Close()
	if string(got) != content {
		t.Fatalf("stored object content mismatch")
	}
	// Retrieval returns the source.
	w = env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/retrieve", map[string]any{"query": "机器学习与深度学习"})
	env.expectStatus(w, http.StatusOK)
	var res struct {
		Chunks []domain.RetrievedChunk `json:"chunks"`
	}
	env.data(w, &res)
	if len(res.Chunks) == 0 || res.Chunks[0].SourceID != src.ID || res.Chunks[0].SourceTitle != "机器学习笔记" {
		t.Fatalf("retrieval did not return file chunks: %+v", res)
	}

	// --- markdown file, html file, docx ---
	md := env.uploadFile("/api/v1/knowledge-bases/"+kb.ID+"/sources/file", "../../论文提纲.md", []byte("# 提纲\n\n一、研究背景\n二、研究方法"))
	env.expectStatus(md, http.StatusAccepted)
	var mdSrc domain.Source
	env.data(md, &mdSrc)
	if mdSrc.Title != "论文提纲" || mdSrc.MimeType != "text/markdown" || strings.Contains(mdSrc.URI, "..") {
		t.Fatalf("markdown upload not sanitized: %+v", mdSrc)
	}
	env.waitSource(kb.ID, mdSrc.ID, 3*time.Second, domain.SourceReady)

	htmlData := `<!doctype html><html><head><title>高等教育与人工智能</title><style>.x{color:red}</style><script>alert("x")</script></head><body><nav>导航菜单</nav><main><h1>高等教育与人工智能</h1><p>人工智能正在改变高等教育的教学方式。</p><p>教师可以利用智能工具辅助备课与评价。</p></main><footer>页脚</footer></body></html>`
	hr := env.uploadFile("/api/v1/knowledge-bases/"+kb.ID+"/sources/file", "article.html", []byte(htmlData))
	env.expectStatus(hr, http.StatusAccepted)
	var htmlSrc domain.Source
	env.data(hr, &htmlSrc)
	htmlReady := env.waitSource(kb.ID, htmlSrc.ID, 3*time.Second, domain.SourceReady)
	if htmlReady.ChunkCount <= 0 || htmlReady.MimeType != "text/html" {
		t.Fatalf("html ingest failed: %+v", htmlReady)
	}
	w = env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/retrieve", map[string]any{"query": "人工智能改变高等教育"})
	env.expectStatus(w, http.StatusOK)
	env.data(w, &res)
	foundHTML := false
	for _, c := range res.Chunks {
		if c.SourceID == htmlSrc.ID {
			foundHTML = true
			if strings.Contains(c.Content, "alert(") || strings.Contains(c.Content, "导航菜单") || strings.Contains(c.Content, "页脚") {
				t.Fatalf("html extraction leaked script/nav/footer: %q", c.Content)
			}
		}
	}
	if !foundHTML {
		t.Fatalf("html chunks not retrievable: %+v", res.Chunks)
	}

	docx := buildDOCX(t, "人工智能正在深刻影响教育评价方式。", "基于数据的形成性评价越来越受到重视。")
	dr := env.uploadFile("/api/v1/knowledge-bases/"+kb.ID+"/sources/file", "报告.docx", docx)
	env.expectStatus(dr, http.StatusAccepted)
	var docxSrc domain.Source
	env.data(dr, &docxSrc)
	docxReady := env.waitSource(kb.ID, docxSrc.ID, 3*time.Second, domain.SourceReady)
	if docxReady.ChunkCount <= 0 {
		t.Fatalf("docx ingest failed: %+v", docxReady)
	}
	w = env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/retrieve", map[string]any{"query": "教育评价方式"})
	env.expectStatus(w, http.StatusOK)
	env.data(w, &res)
	foundDocx := false
	for _, c := range res.Chunks {
		if c.SourceID == docxSrc.ID && strings.Contains(c.Content, "形成性评价") {
			foundDocx = true
		}
	}
	if !foundDocx {
		t.Fatalf("docx text not retrievable: %+v", res.Chunks)
	}

	// --- rejections ---
	// Unsupported extension -> 415.
	w = env.uploadFile("/api/v1/knowledge-bases/"+kb.ID+"/sources/file", "malware.exe", []byte("MZ..."))
	env.expectStatus(w, http.StatusUnsupportedMediaType)
	if code, _ := env.errorBody(w); code != "unsupported_media_type" {
		t.Fatalf("unsupported ext code = %q", code)
	}
	// Extension/magic mismatch -> 415.
	env.expectStatus(env.uploadFile("/api/v1/knowledge-bases/"+kb.ID+"/sources/file", "fake.pdf", []byte("not a pdf")), http.StatusUnsupportedMediaType)
	env.expectStatus(env.uploadFile("/api/v1/knowledge-bases/"+kb.ID+"/sources/file", "fake.docx", []byte("not a zip")), http.StatusUnsupportedMediaType)
	env.expectStatus(env.uploadFile("/api/v1/knowledge-bases/"+kb.ID+"/sources/file", "binary.txt", []byte{0x00, 0x01, 0x02, 0xff, 0xfe, 0x00}), http.StatusUnsupportedMediaType)
	// Empty text file -> 400.
	env.expectStatus(env.uploadFile("/api/v1/knowledge-bases/"+kb.ID+"/sources/file", "empty.txt", []byte("   \n  ")), http.StatusBadRequest)
	// No file / not multipart -> 400.
	req, _ := http.NewRequest(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/sources/file", strings.NewReader(`{"file":"x"}`))
	req.Header.Set("Content-Type", "application/json")
	w = env.serveRaw(req)
	env.expectStatus(w, http.StatusBadRequest)

	// Source quota is per KB.
	before := len(env.listSources(kb.ID))
	env.cfg.Quota.MaxSourcesPerKB = before
	w = env.uploadFile("/api/v1/knowledge-bases/"+kb.ID+"/sources/file", "over.txt", []byte("内容"))
	env.expectStatus(w, http.StatusPaymentRequired)
	if code, _ := env.errorBody(w); code != "quota_exceeded" {
		t.Fatalf("source quota code = %q", code)
	}
	env.cfg.Quota.MaxSourcesPerKB = 50

	// --- delete source removes chunks and the stored file ---
	w = env.request(http.MethodDelete, "/api/v1/knowledge-bases/"+kb.ID+"/sources/"+src.ID, nil)
	env.expectStatus(w, http.StatusNoContent)
	if _, err := env.mod.storage.Get(context.Background(), src.URI); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("stored file still present after source delete: %v", err)
	}
	env.expectStatus(env.request(http.MethodGet, "/api/v1/knowledge-bases/"+kb.ID+"/sources/"+src.ID, nil), http.StatusNotFound)
	w = env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/retrieve", map[string]any{"query": "机器学习是人工智能的重要分支"})
	env.expectStatus(w, http.StatusOK)
	env.data(w, &res)
	for _, c := range res.Chunks {
		if c.SourceID == src.ID {
			t.Fatalf("chunks of deleted source still retrievable")
		}
	}
	// Retry a ready source -> 409; retry a deleted source -> 404.
	env.expectStatus(env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/sources/"+mdSrc.ID+"/retry", nil), http.StatusConflict)
	env.expectStatus(env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/sources/"+src.ID+"/retry", nil), http.StatusNotFound)

	// Source create/delete audits exist and never include content.
	actions := ""
	for _, a := range env.auditActions() {
		actions += a.Action + ","
	}
	if !strings.Contains(actions, "source.create") || !strings.Contains(actions, "source.delete") {
		t.Fatalf("missing source audits: %s", actions)
	}
	for _, a := range env.auditActions() {
		if a.Action == "source.create" || a.Action == "source.delete" {
			aj, _ := json.Marshal(a.Metadata)
			if strings.Contains(string(aj), "机器学习是人工智能") || strings.Contains(string(aj), "形成性评价") {
				t.Fatalf("audit metadata leaked source content: %s", aj)
			}
		}
	}
}

// serveRaw sends a prepared request through the env router.
func (e *testEnv) serveRaw(req *http.Request) *httptest.ResponseRecorder {
	e.t.Helper()
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

// listSources returns the sources of a KB (newest first as returned by the repo).
func (e *testEnv) listSources(kbID string) []domain.Source {
	e.t.Helper()
	srcs, err := e.store.ListSources(context.Background(), kbID)
	if err != nil {
		e.t.Fatalf("list sources: %v", err)
	}
	return srcs
}

func TestUploadTooLarge(t *testing.T) {
	env := newTestEnv(t, func(c *config.Config) { c.Quota.MaxUploadBytes = 64 })
	env.startWorker()
	kb := env.createKB("小配额")
	w := env.uploadFile("/api/v1/knowledge-bases/"+kb.ID+"/sources/file", "big.txt", []byte(strings.Repeat("a", 200)))
	env.expectStatus(w, http.StatusRequestEntityTooLarge)
	if code, _ := env.errorBody(w); code != "file_too_large" {
		t.Fatalf("upload too large code = %q", code)
	}
	if n := len(env.listSources(kb.ID)); n != 0 {
		t.Fatalf("oversized upload created %d sources", n)
	}
	// A file within the limit still works.
	w = env.uploadFile("/api/v1/knowledge-bases/"+kb.ID+"/sources/file", "small.txt", []byte("短文本内容"))
	env.expectStatus(w, http.StatusAccepted)
	var src domain.Source
	env.data(w, &src)
	env.waitSource(kb.ID, src.ID, 3*time.Second, domain.SourceReady)
}

func TestTextSourceValidationAndKBDelete(t *testing.T) {
	env := newTestEnv(t)
	env.startWorker()
	kb := env.createKB("笔记库")
	env.expectStatus(env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/sources/text", map[string]any{"content": "   "}), http.StatusBadRequest)
	env.expectStatus(env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/sources/text", map[string]any{"content": "x", "title": strings.Repeat("长", 161)}), http.StatusBadRequest)
	env.expectStatus(env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/sources/text", map[string]any{"content": strings.Repeat("长", 2_000_001)}), http.StatusBadRequest)
	env.expectStatus(env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/sources/text", map[string]any{"title": "只有标题没有正文"}), http.StatusBadRequest)

	// Default note title uses the deployment date.
	w := env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/sources/text", map[string]any{"content": "默认标题的笔记内容"})
	env.expectStatus(w, http.StatusAccepted)
	var note domain.Source
	env.data(w, &note)
	loc, _ := time.LoadLocation("Asia/Shanghai")
	if want := "笔记 · " + time.Now().In(loc).Format("2006-01-02"); note.Title != want {
		t.Fatalf("default note title = %q, want %q", note.Title, want)
	}
	env.waitSource(kb.ID, note.ID, 3*time.Second, domain.SourceReady)
	// Note content is stored under the deterministic key although URI stays "".
	rc, err := env.mod.storage.Get(context.Background(), noteStorageKey(env.space.ID, note.ID))
	if err != nil {
		t.Fatalf("note content not stored: %v", err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if string(b) != "默认标题的笔记内容" {
		t.Fatalf("note storage content = %q", b)
	}

	// Deleting the KB removes chunks, sources, files and invalidates the cache.
	w = env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/retrieve", map[string]any{"query": "默认标题"})
	env.expectStatus(w, http.StatusOK)
	w = env.request(http.MethodDelete, "/api/v1/knowledge-bases/"+kb.ID, nil)
	env.expectStatus(w, http.StatusNoContent)
	env.expectStatus(env.request(http.MethodGet, "/api/v1/knowledge-bases/"+kb.ID+"/sources/"+note.ID, nil), http.StatusNotFound)
	if _, err := env.mod.storage.Get(context.Background(), noteStorageKey(env.space.ID, note.ID)); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("note storage object not deleted with KB: %v", err)
	}
	// Retrieval against the deleted KB -> 404.
	env.expectStatus(env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/retrieve", map[string]any{"query": "x"}), http.StatusNotFound)
}

func TestURLSourceIngestionAndValidation(t *testing.T) {
	env := newTestEnv(t)
	env.startWorker()
	env.mod.search = &fakeSearch{page: &providers.FetchedPage{
		Title:       "人工智能与高等教育",
		Text:        "人工智能正在改变高等教育的教学模式。教师可以使用智能工具辅助备课、批改与个性化辅导。学生也能获得更及时的学习反馈。",
		ContentType: "text/html",
		Metadata:    map[string]string{"description": "一篇关于人工智能与高等教育的文章"},
	}}
	kb := env.createKB("网页资料")

	// Static URL validation: private/local/non-http URLs are rejected before 202.
	badURLs := []string{
		"http://127.0.0.1/", "http://10.0.0.5/admin", "http://172.16.0.1/", "http://192.168.1.1/",
		"http://169.254.169.254/latest/meta-data/", "http://100.64.0.1/", "http://0.0.0.0/",
		"http://[::1]/", "http://localhost:8080/", "http://foo.localhost/", "http://service.internal/",
		"file:///etc/passwd", "ftp://example.com/a", "javascript:alert(1)", "gopher://example.com/",
		"", "not a url", "http://user:pass@example.com/",
	}
	for _, u := range badURLs {
		w := env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/sources/url", map[string]any{"url": u})
		if w.Code != http.StatusBadRequest {
			t.Fatalf("url %q: status = %d, want 400; body=%s", u, w.Code, w.Body.String())
		}
		if code, _ := env.errorBody(w); code != "validation_error" {
			t.Fatalf("url %q: code = %q", u, code)
		}
	}
	if n := len(env.listSources(kb.ID)); n != 0 {
		t.Fatalf("rejected URLs created %d sources", n)
	}

	// Valid public URL: 202, fetched in the worker, title/mime updated.
	w := env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/sources/url", map[string]any{"url": "https://example.com/article"})
	env.expectStatus(w, http.StatusAccepted)
	var src domain.Source
	env.data(w, &src)
	if src.Type != domain.SourceTypeURL || src.URI != "https://example.com/article" || src.Title != "example.com" || src.Status != domain.SourcePending {
		t.Fatalf("unexpected url source: %+v", src)
	}
	ready := env.waitSource(kb.ID, src.ID, 3*time.Second, domain.SourceReady)
	if ready.Title != "人工智能与高等教育" || ready.MimeType != "text/html" || ready.ChunkCount <= 0 || ready.SizeBytes <= 0 {
		t.Fatalf("url source not finalized from fetched page: %+v", ready)
	}

	// RAG citation for a URL source carries the URL; web-style citations have
	// source_id/chunk_id empty.
	w = env.request(http.MethodPost, "/api/v1/ai/compose", map[string]any{
		"action": "custom", "instruction": "总结人工智能对高等教育的影响", "kb_ids": []string{kb.ID},
	})
	env.expectStatus(w, http.StatusOK)
	events := parseSSE(t, w.Body.String())
	cits, _ := events[0].Data["citations"].([]any)
	if len(cits) == 0 {
		t.Fatalf("expected RAG citations from URL source")
	}
	firstCit := cits[0].(map[string]any)
	if firstCit["url"] != "https://example.com/article" || firstCit["source_id"] != src.ID || firstCit["chunk_id"] == "" {
		t.Fatalf("url source citation missing url/source fields: %+v", firstCit)
	}

	// Fetch blocked by the SSRF guard in the worker -> source failed with a
	// user-readable message, run failed, and no additional usage is metered.
	usageBefore := env.monthUsageSummary()
	env.mod.search = &fakeSearch{err: &providers.Error{Provider: "mock", Message: "blocked", Err: search.ErrBlockedURL}}
	w = env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/sources/url", map[string]any{"url": "https://blocked.example/page"})
	env.expectStatus(w, http.StatusAccepted)
	var blocked domain.Source
	env.data(w, &blocked)
	failed := env.waitSource(kb.ID, blocked.ID, 3*time.Second, domain.SourceFailed)
	if !strings.Contains(failed.Error, "不允许抓取") || failed.Status != domain.SourceFailed {
		t.Fatalf("unexpected blocked-source error: %+v", failed)
	}
	usageAfter := env.monthUsageSummary()
	if usageAfter.TotalTokens != usageBefore.TotalTokens || usageAfter.Runs != usageBefore.Runs {
		t.Fatalf("blocked URL fetch changed usage: before=%+v after=%+v", usageBefore, usageAfter)
	}

	// Fetch network failure -> generic readable error.
	env.mod.search = &fakeSearch{err: &providers.Error{Provider: "mock", Message: "dial failed", Retryable: true, Err: search.ErrFetchFailed}}
	w = env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/sources/url", map[string]any{"url": "https://unreachable.example/page"})
	env.expectStatus(w, http.StatusAccepted)
	var unreachable domain.Source
	env.data(w, &unreachable)
	failed2 := env.waitSource(kb.ID, unreachable.ID, 3*time.Second, domain.SourceFailed)
	if failed2.Error == "" || failed2.Error == "处理失败，请稍后重试" {
		t.Fatalf("expected a specific fetch failure message, got %q", failed2.Error)
	}
}

func TestIngestionFailureRetryAndRunUsage(t *testing.T) {
	env := newTestEnv(t)
	env.startWorker()
	kb := env.createKB("失败重试")
	env.mod.embed = &failingEmbedder{}

	note := env.createNoteSource(kb.ID, "会失败再重试的笔记", "这段内容第一次向量化会失败，重试后应当成功写入知识片段。")
	failed := env.waitSource(kb.ID, note.ID, 3*time.Second, domain.SourceFailed)
	if failed.Error != "嵌入服务暂时不可用，请稍后重试" || failed.ChunkCount != 0 {
		t.Fatalf("unexpected failed source: %+v", failed)
	}
	// A failed ingest run exists, with no tokens, and no usage was metered.
	runs := runSummaries(t, env, repo.RunFilter{Kind: "ingest"})
	if len(runs) != 1 || runs[0].Status != domain.RunFailed || runs[0].Error == "" || runs[0].TotalTokens != 0 {
		t.Fatalf("unexpected failed ingest run: %+v", runs)
	}
	if sum := env.monthUsageSummary(); sum.TotalTokens != 0 || sum.Runs != 0 {
		t.Fatalf("failed ingestion must not be metered: %+v", sum)
	}
	// Retrieve returns nothing from a failed source.
	w := env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/retrieve", map[string]any{"query": "向量化"})
	env.expectStatus(w, http.StatusOK)
	var res struct {
		Chunks []domain.RetrievedChunk `json:"chunks"`
	}
	env.data(w, &res)
	if len(res.Chunks) != 0 {
		t.Fatalf("failed source chunks should not be retrievable: %+v", res.Chunks)
	}

	// Retry after the embedder recovers.
	env.mod.embed = embed.NewHash("hash-ngram-384", 384)
	w = env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/sources/"+note.ID+"/retry", nil)
	env.expectStatus(w, http.StatusAccepted)
	var retried domain.Source
	env.data(w, &retried)
	if retried.Status != domain.SourcePending || retried.Error != "" {
		t.Fatalf("retry did not reset source: %+v", retried)
	}
	ready := env.waitSource(kb.ID, note.ID, 3*time.Second, domain.SourceReady)
	if ready.ChunkCount <= 0 {
		t.Fatalf("retry did not produce chunks: %+v", ready)
	}
	runs = runSummaries(t, env, repo.RunFilter{Kind: "ingest"})
	if len(runs) != 2 {
		t.Fatalf("expected 2 ingest runs after retry, got %d", len(runs))
	}
	var succeeded *domain.RunSummary
	for i := range runs {
		if runs[i].Status == domain.RunSucceeded {
			succeeded = &runs[i]
		}
	}
	if succeeded == nil || succeeded.TotalTokens <= 0 || succeeded.CostMicros <= 0 || succeeded.Provider != "hash" || succeeded.Model != "hash-ngram-384" {
		t.Fatalf("unexpected succeeded ingest run: %+v", runs)
	}
	// The embedding usage row shares the ingest run id and appears in usage.
	sum := env.monthUsageSummary()
	if sum.TotalTokens != succeeded.TotalTokens || sum.Runs != 1 || sum.CostMicros != succeeded.CostMicros {
		t.Fatalf("usage summary = %+v, want tokens=%d cost=%d runs=1", sum, succeeded.TotalTokens, succeeded.CostMicros)
	}
	// Full ingest run (GET via store) has trace spans + snapshots.
	full, err := env.store.GetRun(context.Background(), env.space.ID, succeeded.ID)
	if err != nil {
		t.Fatalf("get ingest run: %v", err)
	}
	names := map[string]bool{}
	for _, s := range full.Trace {
		names[s.Name] = true
	}
	for _, want := range []string{"extract", "chunk", "embed", "store"} {
		if !names[want] {
			t.Fatalf("ingest run trace missing %q: %+v", want, full.Trace)
		}
	}
	if len(full.InputSnapshot) == 0 || len(full.OutputSnapshot) == 0 || full.TraceID == "" || full.FinishedAt == nil {
		t.Fatalf("ingest run missing snapshots/trace_id/finished_at: %+v", full)
	}
	if full.UserID != "" {
		t.Fatalf("ingest run user_id = %q, want empty", full.UserID)
	}

	// Retry on a ready source -> 409.
	env.expectStatus(env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/sources/"+note.ID+"/retry", nil), http.StatusConflict)
}

func TestIngestionExtractionFailures(t *testing.T) {
	env := newTestEnv(t)
	env.startWorker()
	kb := env.createKB("提取失败")

	// A .docx that is a valid zip but contains no text -> readable failure.
	emptyDocx := buildDOCX(t)
	w := env.uploadFile("/api/v1/knowledge-bases/"+kb.ID+"/sources/file", "空文档.docx", emptyDocx)
	env.expectStatus(w, http.StatusAccepted)
	var docxSrc domain.Source
	env.data(w, &docxSrc)
	failed := env.waitSource(kb.ID, docxSrc.ID, 3*time.Second, domain.SourceFailed)
	if !strings.Contains(failed.Error, "DOCX 中没有可提取的文本") {
		t.Fatalf("unexpected empty-docx error: %q", failed.Error)
	}

	// A .pdf with a valid magic header but corrupted body -> parse failure.
	w = env.uploadFile("/api/v1/knowledge-bases/"+kb.ID+"/sources/file", "损坏.pdf", []byte("%PDF-1.4\nthis is not a real pdf body"))
	env.expectStatus(w, http.StatusAccepted)
	var pdfSrc domain.Source
	env.data(w, &pdfSrc)
	failedPDF := env.waitSource(kb.ID, pdfSrc.ID, 3*time.Second, domain.SourceFailed)
	if failedPDF.Error == "" || failedPDF.Error == "处理失败，请稍后重试" {
		t.Fatalf("expected a specific PDF failure message, got %q", failedPDF.Error)
	}
	// Runs failed with no usage.
	runs := runSummaries(t, env, repo.RunFilter{Kind: "ingest"})
	if len(runs) != 2 {
		t.Fatalf("expected 2 failed ingest runs, got %d", len(runs))
	}
	for _, r := range runs {
		if r.Status != domain.RunFailed || r.TotalTokens != 0 {
			t.Fatalf("unexpected failed run: %+v", r)
		}
	}
	if sum := env.monthUsageSummary(); sum.TotalTokens != 0 || sum.Runs != 0 {
		t.Fatalf("failed extraction was metered: %+v", sum)
	}
}

func TestQueueRecoveryAndDuplicateJobs(t *testing.T) {
	env := newTestEnv(t) // worker intentionally not started yet
	kb := env.createKB("恢复测试")
	now := time.Now().UTC()
	makeSource := func(id, title, status string) *domain.Source {
		key := noteStorageKey(env.space.ID, id)
		content := []byte("这是用于恢复测试的笔记：" + title + "。内容应当被正常切分并写入知识片段。")
		if err := env.mod.storage.Put(context.Background(), key, bytes.NewReader(content), int64(len(content)), "text/plain"); err != nil {
			t.Fatalf("put note content: %v", err)
		}
		src := &domain.Source{ID: id, KBID: kb.ID, SpaceID: env.space.ID, Type: domain.SourceTypeNote, Title: title, Status: status, MimeType: "text/plain", SizeBytes: int64(len(content)), CreatedAt: now, UpdatedAt: now}
		if err := env.store.CreateSource(context.Background(), src); err != nil {
			t.Fatalf("create source: %v", err)
		}
		return src
	}
	pending := makeSource("11111111-1111-1111-1111-111111111111", "待处理笔记", domain.SourcePending)
	stuck := makeSource("22222222-2222-2222-2222-222222222222", "卡住的处理中笔记", domain.SourceProcessing)

	env.startWorker()
	if got := env.waitSource(kb.ID, pending.ID, 4*time.Second, domain.SourceReady); got.ChunkCount <= 0 {
		t.Fatalf("pending source not recovered: %+v", got)
	}
	got := env.waitSource(kb.ID, stuck.ID, 4*time.Second, domain.SourceReady)
	if got.ChunkCount <= 0 {
		t.Fatalf("stuck processing source not recovered: %+v", got)
	}
	if a := env.mod.queue.Len(); a != 0 {
		t.Fatalf("queue should be drained after recovery")
	}

	// Duplicate job for an already-ready source is a no-op (idempotent).
	before, _ := env.store.GetSource(context.Background(), env.space.ID, pending.ID)
	if err := env.mod.handleIngestJob(context.Background(), queueJobFor(pending)); err != nil {
		t.Fatalf("duplicate job returned error: %v", err)
	}
	after, _ := env.store.GetSource(context.Background(), env.space.ID, pending.ID)
	if after.Status != domain.SourceReady || after.ChunkCount != before.ChunkCount || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatalf("duplicate job modified a ready source: before=%+v after=%+v", before, after)
	}
	if runs := runSummaries(t, env, repo.RunFilter{Kind: "ingest"}); len(runs) != 2 {
		t.Fatalf("duplicate job created extra ingest runs: %d", len(runs))
	}
}

func TestEnqueueFailureAfterShutdown(t *testing.T) {
	env := newTestEnv(t)
	env.startWorker()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := env.mod.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	kb := env.createKB("关闭后")
	w := env.request(http.MethodPost, "/api/v1/knowledge-bases/"+kb.ID+"/sources/text", map[string]any{"content": "关闭后创建的笔记"})
	env.expectStatus(w, http.StatusServiceUnavailable)
	if code, _ := env.errorBody(w); code != "provider_unavailable" {
		t.Fatalf("enqueue failure code = %q", code)
	}
	// The source is marked failed with a safe message rather than left pending.
	srcs := env.listSources(kb.ID)
	if len(srcs) != 1 || srcs[0].Status != domain.SourceFailed || !strings.Contains(srcs[0].Error, "任务队列") {
		t.Fatalf("unexpected source after enqueue failure: %+v", srcs)
	}
}

// queueJobFor builds the ingestion job for a source.
func queueJobFor(src *domain.Source) queue.Job {
	return queue.Job{Type: queue.JobIngestSource, SpaceID: src.SpaceID, KBID: src.KBID, SourceID: src.ID}
}
