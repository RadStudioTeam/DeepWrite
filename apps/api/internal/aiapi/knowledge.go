package aiapi

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/extract"
	"deepwrite/api/internal/httpapi"
	"deepwrite/api/internal/infra/queue"
	"deepwrite/api/internal/providers"
	"deepwrite/api/internal/providers/search"
)

const (
	maxKBNameRunes        = 80
	maxKBDescriptionRunes = 500
	maxNoteContentRunes   = 2_000_000
	maxSourceTitleRunes   = 160
	maxSourceURLBytes     = 4096
	maxRetrieveQueryRunes = 8000
	defaultRetrieveTopK   = 6
	maxRetrieveTopK       = 20
	defaultMaxUploadBytes = 20 << 20
)

// sourceMIME maps an allowed upload extension to its canonical MIME type.
var sourceMIME = map[string]string{
	".txt":      "text/plain",
	".md":       "text/markdown",
	".markdown": "text/markdown",
	".csv":      "text/csv",
	".html":     "text/html",
	".htm":      "text/html",
	".pdf":      "application/pdf",
	".docx":     "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
}

// uploadExtensions is the allowed file-type allow-list (API.md).
var uploadExtensions = []string{".txt", ".md", ".markdown", ".pdf", ".docx", ".html", ".htm", ".csv"}

// registerKnowledgeRoutes mounts /knowledge-bases.
func (m *Module) registerKnowledgeRoutes(auth *gin.RouterGroup) {
	g := auth.Group("/knowledge-bases")
	g.GET("", m.listKBs)
	g.POST("", m.createKB)
	g.GET("/:id", m.getKB)
	g.PATCH("/:id", m.updateKB)
	g.DELETE("/:id", m.deleteKB)
	g.POST("/:id/retrieve", m.retrieveKB)
	g.POST("/:id/sources/file", m.uploadSourceFile)
	g.POST("/:id/sources/text", m.createTextSource)
	g.POST("/:id/sources/url", m.createURLSource)
	g.GET("/:id/sources/:source_id", m.getSource)
	g.POST("/:id/sources/:source_id/retry", m.retrySource)
	g.DELETE("/:id/sources/:source_id", m.deleteSource)
}

type kbCreateRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type kbUpdateRequest struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
}

type textSourceRequest struct {
	Title   *string `json:"title"`
	Content string  `json:"content"`
}

type urlSourceRequest struct {
	URL   string  `json:"url"`
	Title *string `json:"title"`
}

type retrieveRequest struct {
	Query string `json:"query"`
	TopK  *int   `json:"top_k"`
}

// kbDetail is the GET /knowledge-bases/:id payload: the KB plus its sources.
type kbDetail struct {
	domain.KnowledgeBase
	Sources []domain.Source `json:"sources"`
}

func (m *Module) validateKBName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", fieldError("name", "请输入知识库名称")
	}
	if utf8.RuneCountInString(name) > maxKBNameRunes {
		return "", fieldError("name", "知识库名称不能超过 80 个字符")
	}
	return name, nil
}

func validateDescription(raw string) (string, error) {
	desc := strings.TrimSpace(raw)
	if utf8.RuneCountInString(desc) > maxKBDescriptionRunes {
		return "", fieldError("description", "描述不能超过 500 个字符")
	}
	return desc, nil
}

// listKBs handles GET /knowledge-bases.
func (m *Module) listKBs(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	items, err := m.store.ListKnowledgeBases(c.Request.Context(), auth.SpaceID)
	if err != nil {
		httpapi.WriteError(c, err)
		return
	}
	if items == nil {
		items = []domain.KnowledgeBase{}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if !items[i].UpdatedAt.Equal(items[j].UpdatedAt) {
			return items[i].UpdatedAt.After(items[j].UpdatedAt)
		}
		if !items[i].CreatedAt.Equal(items[j].CreatedAt) {
			return items[i].CreatedAt.After(items[j].CreatedAt)
		}
		return items[i].ID < items[j].ID
	})
	httpapi.JSON(c, http.StatusOK, httpapi.List{Items: items, Total: len(items), Limit: len(items), Offset: 0})
}

// createKB handles POST /knowledge-bases.
func (m *Module) createKB(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	var req kbCreateRequest
	if !httpapi.DecodeJSON(c, &req) {
		return
	}
	name, err := m.validateKBName(req.Name)
	if err != nil {
		m.writeServiceError(c, err)
		return
	}
	desc, err := validateDescription(req.Description)
	if err != nil {
		m.writeServiceError(c, err)
		return
	}
	ctx := c.Request.Context()
	count, err := m.store.CountKnowledgeBases(ctx, auth.SpaceID)
	if err != nil {
		httpapi.WriteError(c, err)
		return
	}
	if m.cfg.Quota.MaxKnowledgeBases > 0 && count >= m.cfg.Quota.MaxKnowledgeBases {
		httpapi.WriteError(c, httpapi.QuotaExceeded("知识库数量已达上限，请删除不需要的知识库后再试"))
		return
	}
	now := nowUTC()
	kb := &domain.KnowledgeBase{
		ID:          uuid.NewString(),
		SpaceID:     auth.SpaceID,
		Name:        name,
		Description: desc,
		CreatedBy:   auth.UserID,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := m.store.CreateKnowledgeBase(ctx, kb); err != nil {
		httpapi.WriteError(c, err)
		return
	}
	m.rag.Invalidate(ctx, auth.SpaceID)
	m.audit(c, auth, "kb.create", "knowledge_base", kb.ID, map[string]any{"name": kb.Name})
	httpapi.JSON(c, http.StatusCreated, kb)
}

// loadKB fetches a KB owned by the active space, writing a 404 if missing.
func (m *Module) loadKB(c *gin.Context, auth httpapi.AuthInfo, kbID string) (*domain.KnowledgeBase, bool) {
	kb, err := m.store.GetKnowledgeBase(c.Request.Context(), auth.SpaceID, kbID)
	if err != nil {
		httpapi.WriteError(c, err)
		return nil, false
	}
	return kb, true
}

// getKB handles GET /knowledge-bases/:id (KB + sources newest first).
func (m *Module) getKB(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	kb, ok := m.loadKB(c, auth, c.Param("id"))
	if !ok {
		return
	}
	sources, err := m.store.ListSources(ctx, kb.ID)
	if err != nil {
		httpapi.WriteError(c, err)
		return
	}
	if sources == nil {
		sources = []domain.Source{}
	}
	sort.SliceStable(sources, func(i, j int) bool {
		if !sources[i].CreatedAt.Equal(sources[j].CreatedAt) {
			return sources[i].CreatedAt.After(sources[j].CreatedAt)
		}
		return sources[i].ID < sources[j].ID
	})
	httpapi.JSON(c, http.StatusOK, kbDetail{KnowledgeBase: *kb, Sources: sources})
}

// updateKB handles PATCH /knowledge-bases/:id.
func (m *Module) updateKB(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	var req kbUpdateRequest
	if !httpapi.DecodeJSON(c, &req) {
		return
	}
	ctx := c.Request.Context()
	kb, ok := m.loadKB(c, auth, c.Param("id"))
	if !ok {
		return
	}
	if req.Name == nil && req.Description == nil {
		httpapi.JSON(c, http.StatusOK, kb)
		return
	}
	if req.Name != nil {
		name, err := m.validateKBName(*req.Name)
		if err != nil {
			m.writeServiceError(c, err)
			return
		}
		kb.Name = name
	}
	if req.Description != nil {
		desc, err := validateDescription(*req.Description)
		if err != nil {
			m.writeServiceError(c, err)
			return
		}
		kb.Description = desc
	}
	kb.UpdatedAt = nowUTC()
	if err := m.store.UpdateKnowledgeBase(ctx, kb); err != nil {
		httpapi.WriteError(c, err)
		return
	}
	m.rag.Invalidate(ctx, auth.SpaceID)
	if fresh, err := m.store.GetKnowledgeBase(ctx, auth.SpaceID, kb.ID); err == nil {
		kb = fresh
	}
	m.audit(c, auth, "kb.update", "knowledge_base", kb.ID, map[string]any{"name": kb.Name})
	httpapi.JSON(c, http.StatusOK, kb)
}

// deleteKB handles DELETE /knowledge-bases/:id: cascade KB/sources/chunks and
// remove stored files best-effort.
func (m *Module) deleteKB(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	kb, ok := m.loadKB(c, auth, c.Param("id"))
	if !ok {
		return
	}
	sources, _ := m.store.ListSources(ctx, kb.ID)
	if err := m.store.DeleteKnowledgeBase(ctx, auth.SpaceID, kb.ID); err != nil {
		httpapi.WriteError(c, err)
		return
	}
	for _, src := range sources {
		if key := sourceStorageKey(src); key != "" {
			m.deleteStoredObject(key)
		}
	}
	m.rag.Invalidate(ctx, auth.SpaceID)
	m.audit(c, auth, "kb.delete", "knowledge_base", kb.ID, map[string]any{"name": kb.Name})
	httpapi.NoContent(c)
}

// sourceStorageKey returns the storage key backing a source, or "" when the
// source has no stored object (URL sources).
func sourceStorageKey(src domain.Source) string {
	switch src.Type {
	case domain.SourceTypeFile:
		return src.URI
	case domain.SourceTypeNote:
		return noteStorageKey(src.SpaceID, src.ID)
	default:
		return ""
	}
}

// noteStorageKey is the deterministic storage key for a note source's text.
// Source.URI stays empty for notes (domain contract); the content is persisted
// under this key so ingestion survives a restart.
func noteStorageKey(spaceID, sourceID string) string {
	return "sources/" + spaceID + "/" + sourceID + ".txt"
}

// deleteStoredObject removes a stored object best-effort.
func (m *Module) deleteStoredObject(key string) {
	if key == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := m.storage.Delete(ctx, key); err != nil {
		m.logger.Warn("storage delete failed", "error", err)
	}
}

// retrieveKB handles POST /knowledge-bases/:id/retrieve.
func (m *Module) retrieveKB(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	var req retrieveRequest
	if !httpapi.DecodeJSON(c, &req) {
		return
	}
	query := strings.TrimSpace(req.Query)
	if query == "" {
		badRequest(c, "query", "请输入检索内容")
		return
	}
	if utf8.RuneCountInString(query) > maxRetrieveQueryRunes {
		badRequest(c, "query", "检索内容不能超过 8000 个字符")
		return
	}
	topK := defaultRetrieveTopK
	if req.TopK != nil && *req.TopK != 0 {
		if *req.TopK < 1 || *req.TopK > maxRetrieveTopK {
			badRequest(c, "top_k", "top_k 需在 1–20 之间")
			return
		}
		topK = *req.TopK
	}
	ctx := c.Request.Context()
	if _, ok := m.loadKB(c, auth, c.Param("id")); !ok {
		return
	}
	start := time.Now()
	chunks, cacheHit, err := m.rag.Retrieve(ctx, auth.SpaceID, []string{c.Param("id")}, query, topK, topK)
	if err != nil {
		m.writeRetrievalError(c, err)
		return
	}
	if chunks == nil {
		chunks = []domain.RetrievedChunk{}
	}
	httpapi.JSON(c, http.StatusOK, gin.H{
		"chunks":     chunks,
		"latency_ms": time.Since(start).Milliseconds(),
		"cache_hit":  cacheHit,
	})
}

// writeRetrievalError maps retrieval failures to the HTTP envelope. Provider
// outages become 502 provider_unavailable before any stream starts.
func (m *Module) writeRetrievalError(c *gin.Context, err error) {
	var pe *providers.Error
	if errors.As(err, &pe) || errors.Is(err, providers.ErrUnavailable) {
		httpapi.WriteError(c, &httpapi.APIError{Status: http.StatusBadGateway, Code: "provider_unavailable", Message: "知识库检索服务暂时不可用，请稍后重试"})
		return
	}
	httpapi.WriteError(c, err)
}

// --- source creation ---------------------------------------------------------

// nextSourceQuota checks the per-KB source quota. It writes 402 and returns
// false when the quota is exhausted.
func (m *Module) checkSourceQuota(c *gin.Context, kbID string) bool {
	count, err := m.store.CountSources(c.Request.Context(), kbID)
	if err != nil {
		httpapi.WriteError(c, err)
		return false
	}
	if m.cfg.Quota.MaxSourcesPerKB > 0 && count >= m.cfg.Quota.MaxSourcesPerKB {
		httpapi.WriteError(c, httpapi.QuotaExceeded(fmt.Sprintf("每个知识库最多 %d 个来源，请先删除不需要的来源", m.cfg.Quota.MaxSourcesPerKB)))
		return false
	}
	return true
}

// enqueueIngest submits the ingestion job; on failure it marks the source
// failed (best effort) and returns the error for the handler to map.
func (m *Module) enqueueIngest(ctx context.Context, src *domain.Source) error {
	job := queue.Job{Type: queue.JobIngestSource, SpaceID: src.SpaceID, KBID: src.KBID, SourceID: src.ID}
	if err := m.queue.Enqueue(ctx, job); err != nil {
		fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if cur, gerr := m.store.GetSource(fctx, src.SpaceID, src.ID); gerr == nil {
			cur.Status = domain.SourceFailed
			cur.Error = "任务队列暂时不可用，请稍后重试"
			cur.UpdatedAt = nowUTC()
			_ = m.store.UpdateSource(fctx, cur)
		}
		return err
	}
	return nil
}

// uploadSourceFile handles POST /knowledge-bases/:id/sources/file
// (multipart/form-data, field "file").
func (m *Module) uploadSourceFile(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	kb, ok := m.loadKB(c, auth, c.Param("id"))
	if !ok {
		return
	}
	if !m.checkSourceQuota(c, kb.ID) {
		return
	}

	limit := m.cfg.Quota.MaxUploadBytes
	if limit <= 0 {
		limit = defaultMaxUploadBytes
	}
	// Cap the request slightly above the file limit to allow multipart
	// overhead; the exact file size is checked again below.
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit+(1<<20))
	fh, err := c.FormFile("file")
	if err != nil {
		var maxErr *http.MaxBytesError
		switch {
		case errors.As(err, &maxErr):
			httpapi.WriteError(c, &httpapi.APIError{Status: http.StatusRequestEntityTooLarge, Code: "file_too_large", Message: "文件超过大小上限，请压缩或拆分后重试"})
		case errors.Is(err, http.ErrMissingFile), errors.Is(err, http.ErrNotMultipart), strings.Contains(err.Error(), "no such file"):
			badRequest(c, "file", "请选择要上传的文件（multipart/form-data 的 file 字段）")
		case strings.Contains(strings.ToLower(err.Error()), "too large"):
			httpapi.WriteError(c, &httpapi.APIError{Status: http.StatusRequestEntityTooLarge, Code: "file_too_large", Message: "文件超过大小上限，请压缩或拆分后重试"})
		default:
			badRequest(c, "file", "上传请求无效，请重试")
		}
		return
	}
	if c.Request.MultipartForm != nil {
		defer c.Request.MultipartForm.RemoveAll()
	}
	if fh.Size > limit {
		httpapi.WriteError(c, &httpapi.APIError{Status: http.StatusRequestEntityTooLarge, Code: "file_too_large", Message: "文件超过大小上限，请压缩或拆分后重试"})
		return
	}
	if fh.Size <= 0 {
		badRequest(c, "file", "文件内容为空")
		return
	}

	ext := strings.ToLower(filepath.Ext(fh.Filename))
	mimeType, allowed := sourceMIME[ext]
	if !allowed {
		httpapi.WriteError(c, &httpapi.APIError{Status: http.StatusUnsupportedMediaType, Code: "unsupported_media_type", Message: "不支持的文件类型，仅支持 .txt .md .markdown .pdf .docx .html .htm .csv"})
		return
	}

	data, err := readMultipartFile(fh, limit)
	if err != nil {
		if errors.Is(err, errUploadTooLarge) {
			httpapi.WriteError(c, &httpapi.APIError{Status: http.StatusRequestEntityTooLarge, Code: "file_too_large", Message: "文件超过大小上限，请压缩或拆分后重试"})
			return
		}
		httpapi.WriteError(c, httpapi.Internal(err))
		return
	}
	if err := validateUploadContent(ext, data); err != nil {
		m.writeUploadValidationError(c, err)
		return
	}

	title := titleFromFilename(fh.Filename)
	srcID := uuid.NewString()
	key := fmt.Sprintf("sources/%s/%s%s", auth.SpaceID, srcID, ext)
	if err := m.storage.Put(ctx, key, bytes.NewReader(data), int64(len(data)), mimeType); err != nil {
		m.logger.Warn("storage put failed", "error", err)
		httpapi.WriteError(c, httpapi.Internal(err))
		return
	}
	now := nowUTC()
	src := &domain.Source{
		ID:        srcID,
		KBID:      kb.ID,
		SpaceID:   auth.SpaceID,
		Type:      domain.SourceTypeFile,
		Title:     title,
		URI:       key,
		Status:    domain.SourcePending,
		MimeType:  mimeType,
		SizeBytes: int64(len(data)),
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := m.store.CreateSource(ctx, src); err != nil {
		m.deleteStoredObject(key)
		httpapi.WriteError(c, err)
		return
	}
	m.rag.Invalidate(ctx, auth.SpaceID)
	if err := m.enqueueIngest(ctx, src); err != nil {
		httpapi.WriteError(c, &httpapi.APIError{Status: http.StatusServiceUnavailable, Code: "provider_unavailable", Message: "任务队列暂时不可用，请稍后重试", RetryAfter: 5})
		return
	}
	m.audit(c, auth, "source.create", "source", src.ID, map[string]any{"kb_id": kb.ID, "type": src.Type, "title": src.Title})
	httpapi.JSON(c, http.StatusAccepted, src)
}

var errUploadTooLarge = errors.New("upload too large")

// readMultipartFile reads a bounded file from a multipart header.
func readMultipartFile(fh *multipart.FileHeader, limit int64) ([]byte, error) {
	f, err := fh.Open()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errUploadTooLarge
	}
	return data, nil
}

// validateUploadContent checks extension + magic/text heuristics. It returns a
// 415 APIError for wrong types and a 400 validationError for empty content.
func validateUploadContent(ext string, data []byte) error {
	if len(data) == 0 {
		return fieldError("file", "文件内容为空")
	}
	unsupported := func() error {
		return &httpapi.APIError{Status: http.StatusUnsupportedMediaType, Code: "unsupported_media_type", Message: "文件内容与扩展名不匹配，或不是受支持的文本/文档格式"}
	}
	switch ext {
	case ".pdf":
		if !bytes.HasPrefix(data, []byte("%PDF-")) {
			return unsupported()
		}
		return nil
	case ".docx":
		if !bytes.HasPrefix(data, []byte("PK\x03\x04")) {
			return unsupported()
		}
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return unsupported()
		}
		found := false
		for _, f := range zr.File {
			if f.Name == "word/document.xml" {
				found = true
				break
			}
		}
		if !found {
			return unsupported()
		}
		return nil
	case ".txt", ".md", ".markdown", ".csv", ".html", ".htm":
		text, err := extract.PlainText(data)
		if err != nil {
			// NUL bytes or undecodable bytes: binary content with a text extension.
			return unsupported()
		}
		if strings.TrimSpace(text) == "" {
			return fieldError("file", "文件内容为空")
		}
		return nil
	default:
		return unsupported()
	}
}

// writeUploadValidationError maps validateUploadContent errors to responses.
func (m *Module) writeUploadValidationError(c *gin.Context, err error) {
	var apiErr *httpapi.APIError
	if errors.As(err, &apiErr) {
		httpapi.WriteError(c, apiErr)
		return
	}
	m.writeServiceError(c, err)
}

// titleFromFilename derives a source title from an uploaded file name: base
// name without extension, sanitized and bounded.
func titleFromFilename(filename string) string {
	name := sanitizeFilename(filename)
	if name == "" {
		return "未命名来源"
	}
	ext := filepath.Ext(name)
	base := strings.TrimSpace(strings.TrimSuffix(name, ext))
	if base == "" {
		base = strings.TrimSpace(name)
	}
	if base == "" {
		base = "未命名来源"
	}
	if utf8.RuneCountInString(base) > maxSourceTitleRunes {
		base = string([]rune(base)[:maxSourceTitleRunes])
	}
	return base
}

// createTextSource handles POST /knowledge-bases/:id/sources/text.
func (m *Module) createTextSource(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	var req textSourceRequest
	if !httpapi.DecodeJSONLimit(c, &req, 8<<20) {
		return
	}
	ctx := c.Request.Context()
	kb, ok := m.loadKB(c, auth, c.Param("id"))
	if !ok {
		return
	}
	if !m.checkSourceQuota(c, kb.ID) {
		return
	}
	if strings.TrimSpace(req.Content) == "" {
		badRequest(c, "content", "笔记内容不能为空")
		return
	}
	if utf8.RuneCountInString(req.Content) > maxNoteContentRunes {
		badRequest(c, "content", "笔记内容不能超过 2,000,000 个字符")
		return
	}
	title := "笔记 · " + m.currentDate()
	if req.Title != nil && strings.TrimSpace(*req.Title) != "" {
		t := strings.TrimSpace(*req.Title)
		if utf8.RuneCountInString(t) > maxSourceTitleRunes {
			badRequest(c, "title", "来源标题不能超过 160 个字符")
			return
		}
		title = t
	}
	srcID := uuid.NewString()
	key := noteStorageKey(auth.SpaceID, srcID)
	data := []byte(req.Content)
	if err := m.storage.Put(ctx, key, bytes.NewReader(data), int64(len(data)), "text/plain"); err != nil {
		m.logger.Warn("storage put failed", "error", err)
		httpapi.WriteError(c, httpapi.Internal(err))
		return
	}
	now := nowUTC()
	src := &domain.Source{
		ID:        srcID,
		KBID:      kb.ID,
		SpaceID:   auth.SpaceID,
		Type:      domain.SourceTypeNote,
		Title:     title,
		URI:       "", // notes carry no URI; content is stored under noteStorageKey
		Status:    domain.SourcePending,
		MimeType:  "text/plain",
		SizeBytes: int64(len(data)),
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := m.store.CreateSource(ctx, src); err != nil {
		m.deleteStoredObject(key)
		httpapi.WriteError(c, err)
		return
	}
	m.rag.Invalidate(ctx, auth.SpaceID)
	if err := m.enqueueIngest(ctx, src); err != nil {
		httpapi.WriteError(c, &httpapi.APIError{Status: http.StatusServiceUnavailable, Code: "provider_unavailable", Message: "任务队列暂时不可用，请稍后重试", RetryAfter: 5})
		return
	}
	m.audit(c, auth, "source.create", "source", src.ID, map[string]any{"kb_id": kb.ID, "type": src.Type, "title": src.Title})
	httpapi.JSON(c, http.StatusAccepted, src)
}

// currentDate formats today's date in the deployment timezone (for default
// note titles).
func (m *Module) currentDate() string {
	tz := m.cfg.App.Timezone
	loc, err := time.LoadLocation(tz)
	if err != nil || loc == nil {
		loc = time.UTC
	}
	return time.Now().In(loc).Format("2006-01-02")
}

// createURLSource handles POST /knowledge-bases/:id/sources/url. The URL is
// validated statically here; the worker fetches it through the SSRF-safe
// fetcher.
func (m *Module) createURLSource(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	var req urlSourceRequest
	if !httpapi.DecodeJSON(c, &req) {
		return
	}
	ctx := c.Request.Context()
	kb, ok := m.loadKB(c, auth, c.Param("id"))
	if !ok {
		return
	}
	if !m.checkSourceQuota(c, kb.ID) {
		return
	}
	rawURL := strings.TrimSpace(req.URL)
	if err := validatePublicSourceURL(rawURL); err != nil {
		badRequest(c, "url", err.Error())
		return
	}
	title := urlFallbackTitle(rawURL)
	if req.Title != nil && strings.TrimSpace(*req.Title) != "" {
		t := strings.TrimSpace(*req.Title)
		if utf8.RuneCountInString(t) > maxSourceTitleRunes {
			badRequest(c, "title", "来源标题不能超过 160 个字符")
			return
		}
		title = t
	}
	now := nowUTC()
	src := &domain.Source{
		ID:        uuid.NewString(),
		KBID:      kb.ID,
		SpaceID:   auth.SpaceID,
		Type:      domain.SourceTypeURL,
		Title:     title,
		URI:       rawURL,
		Status:    domain.SourcePending,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := m.store.CreateSource(ctx, src); err != nil {
		httpapi.WriteError(c, err)
		return
	}
	m.rag.Invalidate(ctx, auth.SpaceID)
	if err := m.enqueueIngest(ctx, src); err != nil {
		httpapi.WriteError(c, &httpapi.APIError{Status: http.StatusServiceUnavailable, Code: "provider_unavailable", Message: "任务队列暂时不可用，请稍后重试", RetryAfter: 5})
		return
	}
	m.audit(c, auth, "source.create", "source", src.ID, map[string]any{"kb_id": kb.ID, "type": src.Type, "title": src.Title})
	httpapi.JSON(c, http.StatusAccepted, src)
}

// validatePublicSourceURL performs the static (non-DNS) URL checks at creation
// time: http/https, a host, no credentials, a bounded length, and a literal
// host that is not private/local. The worker's safe fetcher re-checks DNS and
// every redirect hop.
func validatePublicSourceURL(raw string) error {
	if raw == "" {
		return errors.New("请输入网址")
	}
	if len(raw) > maxSourceURLBytes {
		return errors.New("网址过长")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("网址格式不正确")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("仅支持 http 或 https 网址")
	}
	if u.User != nil {
		return errors.New("网址不能包含用户名或密码")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return errors.New("网址缺少主机名")
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return errors.New("不支持抓取本机或内网地址")
	}
	for _, suffix := range []string{".local", ".internal", ".localdomain", ".home.arpa", ".lan"} {
		if strings.HasSuffix(host, suffix) {
			return errors.New("不支持抓取内网地址")
		}
	}
	if ip, err := netip.ParseAddr(host); err == nil && !search.IsPublicIP(ip) {
		return errors.New("不支持抓取本机或内网地址")
	}
	return nil
}

// urlFallbackTitle is the provisional title for a URL source before the page
// is fetched: the hostname, or the URL itself when it has none.
func urlFallbackTitle(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
		return truncateRunesStr(u.Hostname(), maxSourceTitleRunes)
	}
	return truncateRunesStr(raw, maxSourceTitleRunes)
}

func truncateRunesStr(s string, n int) string {
	if n <= 0 || utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// getSource handles GET /knowledge-bases/:id/sources/:source_id.
func (m *Module) getSource(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	kb, ok := m.loadKB(c, auth, c.Param("id"))
	if !ok {
		return
	}
	src, err := m.store.GetSource(ctx, auth.SpaceID, c.Param("source_id"))
	if err != nil {
		httpapi.WriteError(c, err)
		return
	}
	if src.KBID != kb.ID {
		httpapi.WriteError(c, httpapi.NotFound(""))
		return
	}
	httpapi.JSON(c, http.StatusOK, src)
}

// retrySource handles POST /knowledge-bases/:id/sources/:source_id/retry.
// Ready sources are rejected with 409; failed, stuck-processing and pending
// sources are reset to pending and re-enqueued.
func (m *Module) retrySource(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	kb, ok := m.loadKB(c, auth, c.Param("id"))
	if !ok {
		return
	}
	src, err := m.store.GetSource(ctx, auth.SpaceID, c.Param("source_id"))
	if err != nil {
		httpapi.WriteError(c, err)
		return
	}
	if src.KBID != kb.ID {
		httpapi.WriteError(c, httpapi.NotFound(""))
		return
	}
	if src.Status == domain.SourceReady {
		httpapi.WriteError(c, httpapi.Conflict("conflict", "来源已处理完成，无需重试"))
		return
	}
	src.Status = domain.SourcePending
	src.Error = ""
	src.UpdatedAt = nowUTC()
	if err := m.store.UpdateSource(ctx, src); err != nil {
		httpapi.WriteError(c, err)
		return
	}
	m.rag.Invalidate(ctx, auth.SpaceID)
	if err := m.enqueueIngest(ctx, src); err != nil {
		httpapi.WriteError(c, &httpapi.APIError{Status: http.StatusServiceUnavailable, Code: "provider_unavailable", Message: "任务队列暂时不可用，请稍后重试", RetryAfter: 5})
		return
	}
	httpapi.JSON(c, http.StatusAccepted, src)
}

// deleteSource handles DELETE /knowledge-bases/:id/sources/:source_id.
func (m *Module) deleteSource(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	kb, ok := m.loadKB(c, auth, c.Param("id"))
	if !ok {
		return
	}
	src, err := m.store.GetSource(ctx, auth.SpaceID, c.Param("source_id"))
	if err != nil {
		httpapi.WriteError(c, err)
		return
	}
	if src.KBID != kb.ID {
		httpapi.WriteError(c, httpapi.NotFound(""))
		return
	}
	if err := m.store.DeleteSource(ctx, auth.SpaceID, src.ID); err != nil {
		httpapi.WriteError(c, err)
		return
	}
	if key := sourceStorageKey(*src); key != "" {
		m.deleteStoredObject(key)
	}
	m.rag.Invalidate(ctx, auth.SpaceID)
	m.audit(c, auth, "source.delete", "source", src.ID, map[string]any{"kb_id": kb.ID, "type": src.Type, "title": src.Title})
	httpapi.NoContent(c)
}
