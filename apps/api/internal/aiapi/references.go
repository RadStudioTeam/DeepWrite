package aiapi

import (
	"errors"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/httpapi"
	refsvc "deepwrite/api/internal/service/references"
	"deepwrite/api/internal/service/writing"
)

const (
	maxReferenceKeyRunes   = 64
	maxReferenceTitleRunes = 1000
	maxReferenceNoteRunes  = 2000
	maxReferenceAuthors    = 100
	maxReferenceAuthorRune = 200
	maxImportBytes         = 2 << 20
	maxReferenceQueryRunes = 200
	maxComposeRefHints     = 60
)

// registerReferenceRoutes mounts /references.
func (m *Module) registerReferenceRoutes(auth *gin.RouterGroup) {
	g := auth.Group("/references")
	g.GET("", m.listReferences)
	g.POST("", m.createReference)
	// Static routes must be registered before /:id so they are not shadowed.
	g.GET("/export", m.exportReferences)
	g.POST("/import", m.importReferences)
	g.GET("/lookup", m.lookupReferenceDOI)
	g.GET("/fetch", m.fetchReferences)
	g.POST("/fetch/import", m.importFetchedReferences)
	g.GET("/:id", m.getReference)
	g.PATCH("/:id", m.updateReference)
	g.DELETE("/:id", m.deleteReference)
}

// referenceInput is the shared create/update payload (update treats omitted
// fields as unchanged via referencePatch).
type referenceInput struct {
	Key            string                   `json:"key"`
	Type           string                   `json:"type"`
	Title          string                   `json:"title"`
	Authors        []domain.ReferenceAuthor `json:"authors"`
	Editors        []domain.ReferenceAuthor `json:"editors"`
	Year           string                   `json:"year"`
	ContainerTitle string                   `json:"container_title"`
	Publisher      string                   `json:"publisher"`
	PublisherPlace string                   `json:"publisher_place"`
	Institution    string                   `json:"institution"`
	Volume         string                   `json:"volume"`
	Issue          string                   `json:"issue"`
	Pages          string                   `json:"pages"`
	Edition        string                   `json:"edition"`
	DOI            string                   `json:"doi"`
	URL            string                   `json:"url"`
	ISBN           string                   `json:"isbn"`
	Note           string                   `json:"note"`
}

type referencePatch struct {
	Key            *string                   `json:"key"`
	Type           *string                   `json:"type"`
	Title          *string                   `json:"title"`
	Authors        *[]domain.ReferenceAuthor `json:"authors"`
	Editors        *[]domain.ReferenceAuthor `json:"editors"`
	Year           *string                   `json:"year"`
	ContainerTitle *string                   `json:"container_title"`
	Publisher      *string                   `json:"publisher"`
	PublisherPlace *string                   `json:"publisher_place"`
	Institution    *string                   `json:"institution"`
	Volume         *string                   `json:"volume"`
	Issue          *string                   `json:"issue"`
	Pages          *string                   `json:"pages"`
	Edition        *string                   `json:"edition"`
	DOI            *string                   `json:"doi"`
	URL            *string                   `json:"url"`
	ISBN           *string                   `json:"isbn"`
	Note           *string                   `json:"note"`
}

var referenceKeyBadRunes = ",{}\\%#$&^~"

func validateReferenceKey(raw string) (string, error) {
	key := strings.TrimSpace(raw)
	if key == "" {
		return "", fieldError("key", "引用键不能为空")
	}
	if utf8.RuneCountInString(key) > maxReferenceKeyRunes {
		return "", fieldError("key", "引用键不能超过 64 个字符")
	}
	for _, r := range key {
		if unicode.IsSpace(r) || unicode.IsControl(r) || strings.ContainsRune(referenceKeyBadRunes, r) {
			return "", fieldError("key", "引用键不能包含空格或 , { } \\ % # $ & ^ ~")
		}
	}
	return key, nil
}

func trimReferenceText(field, raw string, maxRunes int) (string, error) {
	v := strings.TrimSpace(raw)
	if utf8.RuneCountInString(v) > maxRunes {
		return "", fieldError(field, field+" 过长")
	}
	return v, nil
}

func normalizeReferenceAuthors(field string, list []domain.ReferenceAuthor) ([]domain.ReferenceAuthor, error) {
	if len(list) > maxReferenceAuthors {
		return nil, fieldError(field, "作者数量不能超过 100 位")
	}
	out := make([]domain.ReferenceAuthor, 0, len(list))
	for _, a := range list {
		family := strings.TrimSpace(a.Family)
		given := strings.TrimSpace(a.Given)
		literal := strings.TrimSpace(a.Literal)
		if family == "" && given == "" && literal == "" {
			continue
		}
		// A single free-form name without a family split is treated as family.
		if family == "" && literal == "" {
			family = given
			given = ""
		}
		if utf8.RuneCountInString(family) > maxReferenceAuthorRune || utf8.RuneCountInString(given) > maxReferenceAuthorRune || utf8.RuneCountInString(literal) > maxReferenceAuthorRune {
			return nil, fieldError(field, "作者姓名不能超过 200 个字符")
		}
		out = append(out, domain.ReferenceAuthor{Family: family, Given: given, Literal: literal})
	}
	return out, nil
}

// normalizeReference trims/validates all fields in place.
func normalizeReference(ref *domain.Reference) error {
	key, err := validateReferenceKey(ref.Key)
	if err != nil {
		return err
	}
	ref.Key = key
	ref.Type = strings.ToLower(strings.TrimSpace(ref.Type))
	if ref.Type == "" {
		ref.Type = domain.ReferenceTypeMisc
	}
	if !domain.ValidReferenceType(ref.Type) {
		return fieldError("type", "不支持的文献类型")
	}
	title, err := trimReferenceText("title", ref.Title, maxReferenceTitleRunes)
	if err != nil {
		return err
	}
	if title == "" {
		return fieldError("title", "题名不能为空")
	}
	ref.Title = title
	if ref.Authors, err = normalizeReferenceAuthors("authors", ref.Authors); err != nil {
		return err
	}
	if ref.Editors, err = normalizeReferenceAuthors("editors", ref.Editors); err != nil {
		return err
	}
	type rule struct {
		field string
		ptr   *string
		max   int
	}
	rules := []rule{
		{"year", &ref.Year, 32},
		{"container_title", &ref.ContainerTitle, 500},
		{"publisher", &ref.Publisher, 500},
		{"publisher_place", &ref.PublisherPlace, 300},
		{"institution", &ref.Institution, 500},
		{"volume", &ref.Volume, 64},
		{"issue", &ref.Issue, 64},
		{"pages", &ref.Pages, 128},
		{"edition", &ref.Edition, 64},
		{"doi", &ref.DOI, 256},
		{"url", &ref.URL, 2048},
		{"isbn", &ref.ISBN, 64},
		{"note", &ref.Note, maxReferenceNoteRunes},
	}
	for _, r := range rules {
		v, verr := trimReferenceText(r.field, *r.ptr, r.max)
		if verr != nil {
			return verr
		}
		*r.ptr = v
	}
	return nil
}

func (m *Module) getReferenceOr404(c *gin.Context, spaceID, id string) (*domain.Reference, bool) {
	ref, err := m.store.GetReference(c.Request.Context(), spaceID, id)
	if err != nil {
		httpapi.WriteError(c, err)
		return nil, false
	}
	return ref, true
}

// listReferences handles GET /references.
func (m *Module) listReferences(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	limit, offset := httpapi.Pagination(c)
	q := strings.TrimSpace(c.Query("q"))
	if utf8.RuneCountInString(q) > maxReferenceQueryRunes {
		q = string([]rune(q)[:maxReferenceQueryRunes])
	}
	items, total, err := m.store.ListReferences(c.Request.Context(), auth.SpaceID, q, limit, offset)
	if err != nil {
		httpapi.WriteError(c, err)
		return
	}
	if items == nil {
		items = []domain.Reference{}
	}
	httpapi.JSON(c, http.StatusOK, httpapi.List{Items: items, Total: total, Limit: limit, Offset: offset})
}

// createReference handles POST /references.
func (m *Module) createReference(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	var req referenceInput
	if !httpapi.DecodeJSON(c, &req) {
		return
	}
	now := nowUTC()
	ref := &domain.Reference{
		ID:             uuid.NewString(),
		SpaceID:        auth.SpaceID,
		Key:            req.Key,
		Type:           req.Type,
		Title:          req.Title,
		Authors:        req.Authors,
		Editors:        req.Editors,
		Year:           req.Year,
		ContainerTitle: req.ContainerTitle,
		Publisher:      req.Publisher,
		PublisherPlace: req.PublisherPlace,
		Institution:    req.Institution,
		Volume:         req.Volume,
		Issue:          req.Issue,
		Pages:          req.Pages,
		Edition:        req.Edition,
		DOI:            req.DOI,
		URL:            req.URL,
		ISBN:           req.ISBN,
		Note:           req.Note,
		CreatedBy:      auth.UserID,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := normalizeReference(ref); err != nil {
		m.writeServiceError(c, err)
		return
	}
	if err := m.store.CreateReference(c.Request.Context(), ref); err != nil {
		m.writeReferenceStoreError(c, err)
		return
	}
	m.audit(c, auth, "reference.create", "reference", ref.ID, map[string]any{"key": ref.Key, "type": ref.Type})
	httpapi.JSON(c, http.StatusCreated, ref)
}

// getReference handles GET /references/:id.
func (m *Module) getReference(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	ref, ok := m.getReferenceOr404(c, auth.SpaceID, strings.TrimSpace(c.Param("id")))
	if !ok {
		return
	}
	httpapi.JSON(c, http.StatusOK, ref)
}

// updateReference handles PATCH /references/:id with partial fields. Omitted
// JSON fields stay unchanged; explicit empty arrays clear authors/editors.
func (m *Module) updateReference(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	ref, ok := m.getReferenceOr404(c, auth.SpaceID, strings.TrimSpace(c.Param("id")))
	if !ok {
		return
	}
	var p referencePatch
	if !httpapi.DecodeJSON(c, &p) {
		return
	}
	if p.Key != nil {
		ref.Key = *p.Key
	}
	if p.Type != nil {
		ref.Type = *p.Type
	}
	if p.Title != nil {
		ref.Title = *p.Title
	}
	if p.Authors != nil {
		ref.Authors = *p.Authors
	}
	if p.Editors != nil {
		ref.Editors = *p.Editors
	}
	if p.Year != nil {
		ref.Year = *p.Year
	}
	if p.ContainerTitle != nil {
		ref.ContainerTitle = *p.ContainerTitle
	}
	if p.Publisher != nil {
		ref.Publisher = *p.Publisher
	}
	if p.PublisherPlace != nil {
		ref.PublisherPlace = *p.PublisherPlace
	}
	if p.Institution != nil {
		ref.Institution = *p.Institution
	}
	if p.Volume != nil {
		ref.Volume = *p.Volume
	}
	if p.Issue != nil {
		ref.Issue = *p.Issue
	}
	if p.Pages != nil {
		ref.Pages = *p.Pages
	}
	if p.Edition != nil {
		ref.Edition = *p.Edition
	}
	if p.DOI != nil {
		ref.DOI = *p.DOI
	}
	if p.URL != nil {
		ref.URL = *p.URL
	}
	if p.ISBN != nil {
		ref.ISBN = *p.ISBN
	}
	if p.Note != nil {
		ref.Note = *p.Note
	}
	if err := normalizeReference(ref); err != nil {
		m.writeServiceError(c, err)
		return
	}
	ref.UpdatedAt = nowUTC()
	if err := m.store.UpdateReference(c.Request.Context(), ref); err != nil {
		m.writeReferenceStoreError(c, err)
		return
	}
	m.audit(c, auth, "reference.update", "reference", ref.ID, map[string]any{"key": ref.Key, "type": ref.Type})
	httpapi.JSON(c, http.StatusOK, ref)
}

// deleteReference handles DELETE /references/:id.
func (m *Module) deleteReference(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	ref, ok := m.getReferenceOr404(c, auth.SpaceID, strings.TrimSpace(c.Param("id")))
	if !ok {
		return
	}
	if err := m.store.DeleteReference(c.Request.Context(), auth.SpaceID, ref.ID); err != nil {
		httpapi.WriteError(c, err)
		return
	}
	m.audit(c, auth, "reference.delete", "reference", ref.ID, map[string]any{"key": ref.Key})
	httpapi.NoContent(c)
}

func (m *Module) writeReferenceStoreError(c *gin.Context, err error) {
	if errors.Is(err, domain.ErrConflict) {
		httpapi.WriteError(c, httpapi.Conflict("reference_key_exists", "引用键已存在，请更换其他键名"))
		return
	}
	httpapi.WriteError(c, err)
}

// importRequest is POST /references/import.
type importRequest struct {
	Format  string `json:"format"`
	Content string `json:"content"`
}

type importResult struct {
	Created int                  `json:"created"`
	Updated int                  `json:"updated"`
	Skipped int                  `json:"skipped"`
	Errors  []refsvc.ImportIssue `json:"errors"`
}

// importReferences handles POST /references/import with BibTeX or CSL-JSON.
// Existing citation keys (case-insensitive) are updated in place; invalid
// entries are skipped and reported.
func (m *Module) importReferences(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	var req importRequest
	if !httpapi.DecodeJSONLimit(c, &req, maxImportBytes+64<<10) {
		return
	}
	if strings.TrimSpace(req.Content) == "" {
		badRequest(c, "content", "请粘贴 BibTeX 或 CSL-JSON 内容")
		return
	}
	if len(req.Content) > maxImportBytes {
		badRequest(c, "content", "导入内容不能超过 2 MB")
		return
	}
	refs, parseIssues, err := refsvc.Parse(req.Content, req.Format)
	if err != nil {
		badRequest(c, "content", err.Error())
		return
	}
	if len(refs) == 0 && len(parseIssues) > 0 {
		badRequest(c, "content", "未能导入任何文献："+parseIssues[0].Message)
		return
	}
	if len(refs) == 0 {
		badRequest(c, "content", "未找到可导入的文献条目")
		return
	}
	ctx := c.Request.Context()
	result := importResult{Errors: append([]refsvc.ImportIssue{}, parseIssues...)}
	now := nowUTC()
	for i := range refs {
		item := refs[i]
		if verr := normalizeReference(&item); verr != nil {
			result.Errors = append(result.Errors, refsvc.ImportIssue{Index: i + 1, Key: item.Key, Message: verr.Error()})
			continue
		}
		existing, gerr := m.store.GetReferenceByKey(ctx, auth.SpaceID, item.Key)
		switch {
		case gerr == nil:
			mergeImportedReference(existing, &item)
			existing.UpdatedAt = now
			if uerr := m.store.UpdateReference(ctx, existing); uerr != nil {
				result.Errors = append(result.Errors, refsvc.ImportIssue{Index: i + 1, Key: item.Key, Message: "更新失败：" + errMessage(uerr)})
				continue
			}
			result.Updated++
		case errors.Is(gerr, domain.ErrNotFound):
			item.ID = uuid.NewString()
			item.SpaceID = auth.SpaceID
			item.CreatedBy = auth.UserID
			item.CreatedAt = now
			item.UpdatedAt = now
			if cerr := m.store.CreateReference(ctx, &item); cerr != nil {
				result.Errors = append(result.Errors, refsvc.ImportIssue{Index: i + 1, Key: item.Key, Message: "创建失败：" + errMessage(cerr)})
				continue
			}
			result.Created++
		default:
			httpapi.WriteError(c, gerr)
			return
		}
	}
	result.Skipped = len(result.Errors)
	if result.Created+result.Updated == 0 {
		httpapi.WriteError(c, httpapi.BadRequest("未能导入任何文献："+result.Errors[0].Message))
		return
	}
	m.audit(c, auth, "reference.import", "reference", "", map[string]any{
		"created": result.Created, "updated": result.Updated, "skipped": result.Skipped,
	})
	httpapi.JSON(c, http.StatusOK, result)
}

func errMessage(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, domain.ErrConflict) {
		return "引用键冲突"
	}
	if errors.Is(err, domain.ErrNotFound) {
		return "资源不存在"
	}
	return "服务暂时不可用"
}

func mergeImportedReference(dst, src *domain.Reference) {
	// Keep the existing citation key's spelling so documents that already cite
	// it stay stable when an export is re-imported with different casing.
	dst.Type = src.Type
	dst.Title = src.Title
	dst.Authors = src.Authors
	dst.Editors = src.Editors
	dst.Year = src.Year
	dst.ContainerTitle = src.ContainerTitle
	dst.Publisher = src.Publisher
	dst.PublisherPlace = src.PublisherPlace
	dst.Institution = src.Institution
	dst.Volume = src.Volume
	dst.Issue = src.Issue
	dst.Pages = src.Pages
	dst.Edition = src.Edition
	dst.DOI = src.DOI
	dst.URL = src.URL
	dst.ISBN = src.ISBN
	dst.Note = src.Note
}

// exportReferences handles GET /references/export?format=bibtex|csljson.
func (m *Module) exportReferences(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	format := strings.ToLower(strings.TrimSpace(c.Query("format")))
	if format == "" {
		format = "bibtex"
	}
	refs, _, err := m.store.ListReferences(c.Request.Context(), auth.SpaceID, "", 0, 0)
	if err != nil {
		httpapi.WriteError(c, err)
		return
	}
	switch format {
	case "bibtex", "bib":
		c.Header("Content-Disposition", contentDisposition("references", "bib"))
		c.Header("X-Content-Type-Options", "nosniff")
		c.Data(http.StatusOK, "application/x-bibtex; charset=utf-8", []byte(refsvc.ExportBibTeX(refs)))
	case "csljson", "json":
		data, jerr := refsvc.ExportCSLJSON(refs)
		if jerr != nil {
			httpapi.WriteError(c, jerr)
			return
		}
		c.Header("Content-Disposition", contentDisposition("references", "json"))
		c.Header("X-Content-Type-Options", "nosniff")
		c.Data(http.StatusOK, "application/json; charset=utf-8", data)
	default:
		badRequest(c, "format", "导出格式仅支持 bibtex 或 csljson")
	}
}

// referenceHintsForCompose renders a bounded list of reference keys for the
// AI compose prompt so generated LaTeX can use real \cite{key} entries.
func referenceHintsForCompose(refs []domain.Reference) []writing.ReferenceHint {
	out := make([]writing.ReferenceHint, 0, len(refs))
	for _, ref := range refs {
		if len(out) >= maxComposeRefHints {
			break
		}
		out = append(out, writing.ReferenceHint{Key: ref.Key, Summary: referenceHintSummary(ref)})
	}
	return out
}

func referenceHintSummary(ref domain.Reference) string {
	author := ""
	if len(ref.Authors) > 0 {
		a := ref.Authors[0]
		switch {
		case a.Literal != "":
			author = a.Literal
		case a.Given != "":
			author = a.Given + " " + a.Family
		default:
			author = a.Family
		}
		if len(ref.Authors) > 1 {
			author += " 等"
		}
	}
	parts := make([]string, 0, 3)
	if author != "" {
		parts = append(parts, author)
	}
	if ref.Year != "" {
		parts = append(parts, "("+ref.Year+")")
	}
	if ref.Title != "" {
		parts = append(parts, ref.Title)
	}
	return strings.Join(parts, " ")
}
