package aiapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/extract"
	"deepwrite/api/internal/httpapi"
)

const (
	maxDocumentContentBytes = 2 << 20 // API.md: content ≤ 2 MB
	maxDocumentJSONBytes    = 2 << 20
	maxDocumentBodyBytes    = 8 << 20
	maxVersionLabelRunes    = 120
)

// registerDocumentRoutes mounts /documents.
func (m *Module) registerDocumentRoutes(auth *gin.RouterGroup) {
	g := auth.Group("/documents")
	g.GET("", m.listDocuments)
	g.POST("", m.createDocument)
	g.GET("/:id", m.getDocument)
	g.PATCH("/:id", m.updateDocument)
	g.DELETE("/:id", m.deleteDocument)
	g.GET("/:id/versions", m.listDocumentVersions)
	g.GET("/:id/versions/:version", m.getDocumentVersion)
	g.GET("/:id/export", m.exportDocument)
}

type createDocumentRequest struct {
	Title       *string         `json:"title"`
	ContentMD   *string         `json:"content_md"`
	ContentTex  *string         `json:"content_tex"`
	ContentJSON json.RawMessage `json:"content_json"`
}

type updateDocumentRequest struct {
	Title        *string         `json:"title"`
	ContentMD    *string         `json:"content_md"`
	ContentTex   *string         `json:"content_tex"`
	ContentJSON  json.RawMessage `json:"content_json"`
	VersionLabel *string         `json:"version_label"`
}

// withDerivedLatex fills content_tex for legacy Markdown documents that predate
// the LaTeX editor, so clients can always treat content_tex as the editable
// source. The derivation is read-only; the next content save persists it.
func withDerivedLatex(doc *domain.Document) *domain.Document {
	if doc == nil || strings.TrimSpace(doc.ContentTex) != "" || strings.TrimSpace(doc.ContentMD) == "" {
		return doc
	}
	out := *doc
	out.ContentTex = extract.LatexFromMarkdown(doc.ContentMD)
	return &out
}

func versionWithDerivedLatex(v *domain.DocumentVersion) *domain.DocumentVersion {
	if v == nil || strings.TrimSpace(v.ContentTex) != "" || strings.TrimSpace(v.ContentMD) == "" {
		return v
	}
	out := *v
	out.ContentTex = extract.LatexFromMarkdown(v.ContentMD)
	return &out
}

// listDocuments handles GET /documents?q=&limit=&offset=.
func (m *Module) listDocuments(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	limit, offset := httpapi.Pagination(c)
	q := strings.TrimSpace(c.Query("q"))
	if len([]rune(q)) > 200 {
		q = string([]rune(q)[:200])
	}
	items, total, err := m.store.ListDocuments(c.Request.Context(), auth.SpaceID, q, limit, offset)
	if err != nil {
		httpapi.WriteError(c, err)
		return
	}
	if items == nil {
		items = []domain.DocumentSummary{}
	}
	httpapi.JSON(c, http.StatusOK, httpapi.List{Items: items, Total: total, Limit: limit, Offset: offset})
}

// createDocument handles POST /documents.
func (m *Module) createDocument(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	var req createDocumentRequest
	if !httpapi.DecodeJSONLimit(c, &req, maxDocumentBodyBytes) {
		return
	}
	title := "未命名文档"
	if req.Title != nil {
		t, err := validateTitle("title", *req.Title)
		if err != nil {
			m.writeServiceError(c, err)
			return
		}
		title = t
	}
	contentMD := ""
	if req.ContentMD != nil {
		contentMD = *req.ContentMD
	}
	if len(contentMD) > maxDocumentContentBytes {
		badRequest(c, "content_md", "文档内容不能超过 2 MB")
		return
	}
	contentTex := ""
	if req.ContentTex != nil {
		contentTex = *req.ContentTex
	}
	if len(contentTex) > maxDocumentContentBytes {
		badRequest(c, "content_tex", "文档内容不能超过 2 MB")
		return
	}
	contentJSON, err := normalizeContentJSON(req.ContentJSON, maxDocumentJSONBytes)
	if err != nil {
		m.writeServiceError(c, err)
		return
	}

	ctx := c.Request.Context()
	count, err := m.store.CountDocuments(ctx, auth.SpaceID)
	if err != nil {
		httpapi.WriteError(c, err)
		return
	}
	if m.cfg.Quota.MaxDocuments > 0 && count >= m.cfg.Quota.MaxDocuments {
		httpapi.WriteError(c, httpapi.QuotaExceeded("文档数量已达上限，请删除不需要的文档后再试"))
		return
	}

	now := nowUTC()
	doc := &domain.Document{
		ID:          uuid.NewString(),
		SpaceID:     auth.SpaceID,
		Title:       title,
		ContentMD:   contentMD,
		ContentTex:  contentTex,
		ContentJSON: contentJSON,
		WordCount:   extract.DocumentWordCount(contentTex, contentMD),
		Version:     1,
		CreatedBy:   auth.UserID,
		UpdatedBy:   auth.UserID,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	version := &domain.DocumentVersion{
		DocumentID:  doc.ID,
		Version:     1,
		Title:       doc.Title,
		ContentMD:   doc.ContentMD,
		ContentTex:  doc.ContentTex,
		ContentJSON: doc.ContentJSON,
		WordCount:   doc.WordCount,
		Label:       "",
		CreatedBy:   auth.UserID,
		CreatedAt:   now,
	}
	if err := m.store.CreateDocumentWithVersion(ctx, doc, version); err != nil {
		httpapi.WriteError(c, err)
		return
	}
	m.audit(c, auth, "document.create", "document", doc.ID, map[string]any{"title": doc.Title, "version": doc.Version})
	httpapi.JSON(c, http.StatusCreated, withDerivedLatex(doc))
}

// getDocument handles GET /documents/:id.
func (m *Module) getDocument(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	doc, err := m.store.GetDocument(c.Request.Context(), auth.SpaceID, c.Param("id"))
	if err != nil {
		httpapi.WriteError(c, err)
		return
	}
	httpapi.JSON(c, http.StatusOK, withDerivedLatex(doc))
}

// updateDocument handles PATCH /documents/:id. Content updates increment the
// version and store a snapshot atomically; title-only/JSON-only updates keep
// the version. Concurrent content updates race on the next version and one
// gets 409 conflict.
func (m *Module) updateDocument(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	var req updateDocumentRequest
	if !httpapi.DecodeJSONLimit(c, &req, maxDocumentBodyBytes) {
		return
	}

	// Validate supplied fields up front (before taking the per-document lock).
	var (
		newTitle      *string
		newContent    *string
		newContentTex *string
		newJSON       json.RawMessage
		jsonTouched   bool
		label         string
	)
	if req.Title != nil {
		t, err := validateTitle("title", *req.Title)
		if err != nil {
			m.writeServiceError(c, err)
			return
		}
		newTitle = &t
	}
	if req.ContentMD != nil {
		if len(*req.ContentMD) > maxDocumentContentBytes {
			badRequest(c, "content_md", "文档内容不能超过 2 MB")
			return
		}
		newContent = req.ContentMD
	}
	if req.ContentTex != nil {
		if len(*req.ContentTex) > maxDocumentContentBytes {
			badRequest(c, "content_tex", "文档内容不能超过 2 MB")
			return
		}
		newContentTex = req.ContentTex
	}
	if req.ContentJSON != nil {
		cj, err := normalizeContentJSON(req.ContentJSON, maxDocumentJSONBytes)
		if err != nil {
			m.writeServiceError(c, err)
			return
		}
		newJSON = cj
		jsonTouched = true
	}
	if req.VersionLabel != nil {
		label = strings.TrimSpace(*req.VersionLabel)
		if len([]rune(label)) > maxVersionLabelRunes {
			badRequest(c, "version_label", "版本标签不能超过 120 个字符")
			return
		}
	}

	ctx := c.Request.Context()
	unlock := m.docLocks.Lock(c.Param("id"))
	defer unlock()

	old, err := m.store.GetDocument(ctx, auth.SpaceID, c.Param("id"))
	if err != nil {
		httpapi.WriteError(c, err)
		return
	}

	title := old.Title
	if newTitle != nil {
		title = *newTitle
	}
	contentMD := old.ContentMD
	contentTex := old.ContentTex
	if newContent != nil {
		contentMD = *newContent
		if newContentTex == nil && contentMD != old.ContentMD {
			// An older client saved Markdown: it becomes canonical again and
			// the LaTeX projection is retired.
			contentTex = ""
		}
	} else if newContentTex != nil && *newContentTex != old.ContentTex {
		// LaTeX became canonical; drop the stale legacy Markdown projection.
		contentMD = ""
	}
	if newContentTex != nil {
		contentTex = *newContentTex
	}
	contentJSON := old.ContentJSON
	if jsonTouched {
		contentJSON = newJSON
	}
	jsonChanged := !rawJSONEqual(old.ContentJSON, contentJSON)
	contentChanged := contentMD != old.ContentMD || contentTex != old.ContentTex
	titleChanged := title != old.Title
	if !contentChanged && !titleChanged && !jsonChanged {
		httpapi.JSON(c, http.StatusOK, withDerivedLatex(old))
		return
	}

	now := nowUTC()
	doc := *old
	doc.Title = title
	doc.ContentMD = contentMD
	doc.ContentTex = contentTex
	doc.ContentJSON = contentJSON
	doc.WordCount = extract.DocumentWordCount(contentTex, contentMD)
	doc.UpdatedBy = auth.UserID
	doc.UpdatedAt = now

	var snapshot *domain.DocumentVersion
	if contentChanged {
		doc.Version = old.Version + 1
		snapshot = &domain.DocumentVersion{
			DocumentID:  doc.ID,
			Version:     doc.Version,
			Title:       doc.Title,
			ContentMD:   doc.ContentMD,
			ContentTex:  doc.ContentTex,
			ContentJSON: doc.ContentJSON,
			WordCount:   doc.WordCount,
			Label:       label,
			CreatedBy:   auth.UserID,
			CreatedAt:   now,
		}
	} else {
		// Title/JSON-only: keep the version; the store rejects a stale version.
		doc.Version = old.Version
	}

	if err := m.store.UpdateDocument(ctx, &doc, snapshot); err != nil {
		if errors.Is(err, domain.ErrConflict) {
			httpapi.WriteError(c, httpapi.Conflict("conflict", "文档已被其他编辑更新，请刷新后重试"))
			return
		}
		httpapi.WriteError(c, err)
		return
	}
	m.audit(c, auth, "document.update", "document", doc.ID, map[string]any{"title": doc.Title, "version": doc.Version})
	httpapi.JSON(c, http.StatusOK, withDerivedLatex(&doc))
}

// deleteDocument handles DELETE /documents/:id (hard delete; versions cascade).
func (m *Module) deleteDocument(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	doc, err := m.store.GetDocument(ctx, auth.SpaceID, c.Param("id"))
	if err != nil {
		httpapi.WriteError(c, err)
		return
	}
	if err := m.store.DeleteDocument(ctx, auth.SpaceID, doc.ID); err != nil {
		httpapi.WriteError(c, err)
		return
	}
	m.audit(c, auth, "document.delete", "document", doc.ID, map[string]any{"title": doc.Title, "version": doc.Version})
	httpapi.NoContent(c)
}

// listDocumentVersions handles GET /documents/:id/versions.
func (m *Module) listDocumentVersions(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	doc, err := m.store.GetDocument(ctx, auth.SpaceID, c.Param("id"))
	if err != nil {
		httpapi.WriteError(c, err)
		return
	}
	limit, offset := httpapi.Pagination(c)
	items, total, err := m.store.ListDocumentVersions(ctx, doc.ID, limit, offset)
	if err != nil {
		httpapi.WriteError(c, err)
		return
	}
	if items == nil {
		items = []domain.DocumentVersionSummary{}
	}
	httpapi.JSON(c, http.StatusOK, httpapi.List{Items: items, Total: total, Limit: limit, Offset: offset})
}

// getDocumentVersion handles GET /documents/:id/versions/:version.
func (m *Module) getDocumentVersion(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	doc, err := m.store.GetDocument(ctx, auth.SpaceID, c.Param("id"))
	if err != nil {
		httpapi.WriteError(c, err)
		return
	}
	versionNum, err := strconv.Atoi(c.Param("version"))
	if err != nil || versionNum < 1 {
		badRequest(c, "version", "版本号无效")
		return
	}
	version, err := m.store.GetDocumentVersion(ctx, doc.ID, versionNum)
	if err != nil {
		httpapi.WriteError(c, err)
		return
	}
	httpapi.JSON(c, http.StatusOK, versionWithDerivedLatex(version))
}

// exportDocument handles GET /documents/:id/export?format=tex|md|txt.
func (m *Module) exportDocument(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	format := strings.ToLower(strings.TrimSpace(c.Query("format")))
	if format == "" {
		format = "md"
	}
	var (
		content     string
		ext         string
		contentType string
	)
	switch format {
	case "tex":
		ext = "tex"
		contentType = "application/x-tex; charset=utf-8"
	case "md":
		ext = "md"
		contentType = "text/markdown; charset=utf-8"
	case "txt":
		ext = "txt"
		contentType = "text/plain; charset=utf-8"
	default:
		badRequest(c, "format", "导出格式仅支持 tex、md 或 txt")
		return
	}
	doc, err := m.store.GetDocument(c.Request.Context(), auth.SpaceID, c.Param("id"))
	if err != nil {
		httpapi.WriteError(c, err)
		return
	}
	switch format {
	case "tex":
		content = doc.ContentTex
		if strings.TrimSpace(content) == "" && strings.TrimSpace(doc.ContentMD) != "" {
			content = extract.LatexFromMarkdown(doc.ContentMD)
		}
	case "md":
		content = doc.ContentMD
	default:
		content = extract.DocumentPlainText(doc.ContentTex, doc.ContentMD)
	}
	c.Header("Content-Disposition", contentDisposition(doc.Title, ext))
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, contentType, []byte(content))
}

// rawJSONEqual compares two optional JSON values, treating nil and "null" as
// equal.
func rawJSONEqual(a, b json.RawMessage) bool {
	na := bytes.TrimSpace(a)
	nb := bytes.TrimSpace(b)
	if len(na) == 0 {
		na = nil
	}
	if len(nb) == 0 {
		nb = nil
	}
	if len(na) == 0 || len(nb) == 0 {
		return len(na) == 0 && len(nb) == 0
	}
	return bytes.Equal(na, nb)
}

var _ = time.Now
