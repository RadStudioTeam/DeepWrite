package aiapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/httpapi"
	"deepwrite/api/internal/providers"
	refsvc "deepwrite/api/internal/service/references"
)

const (
	defaultLiteratureLimit = 20
	maxLiteratureLimit     = 50
	maxLiteratureQuery     = 200
	maxFetchImportItems    = 50
	maxFetchImportBytes    = 512 << 10
)

type literatureFetchResponse struct {
	Items    []providers.LiteraturePaper `json:"items"`
	Total    int                         `json:"total"`
	Provider string                      `json:"provider"`
	Query    string                      `json:"query"`
	Warnings []string                    `json:"warnings,omitempty"`
}

// referenceOnlineIndex tracks what's already in the active space so fetched
// results can be marked and duplicate imports skipped without per-item queries.
type referenceOnlineIndex struct {
	keys       map[string]bool
	dois       map[string]bool
	titleYears map[string]bool
}

func normalizeOnlineText(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func onlineTitleYear(title, year string) string {
	t := normalizeOnlineText(title)
	if t == "" {
		return ""
	}
	return t + "|" + strings.TrimSpace(year)
}

func newReferenceOnlineIndex(refs []domain.Reference) *referenceOnlineIndex {
	idx := &referenceOnlineIndex{
		keys:       make(map[string]bool, len(refs)),
		dois:       make(map[string]bool, len(refs)),
		titleYears: make(map[string]bool, len(refs)),
	}
	for _, ref := range refs {
		idx.mark(ref)
	}
	return idx
}

func (idx *referenceOnlineIndex) mark(ref domain.Reference) {
	if key := strings.ToLower(strings.TrimSpace(ref.Key)); key != "" {
		idx.keys[key] = true
	}
	if doi := strings.ToLower(strings.TrimSpace(ref.DOI)); doi != "" {
		idx.dois[doi] = true
	}
	if ty := onlineTitleYear(ref.Title, ref.Year); ty != "" {
		idx.titleYears[ty] = true
	}
}

func (idx *referenceOnlineIndex) matches(doi, title, year string) bool {
	if d := strings.ToLower(strings.TrimSpace(doi)); d != "" && idx.dois[d] {
		return true
	}
	if ty := onlineTitleYear(title, year); ty != "" && idx.titleYears[ty] {
		return true
	}
	return false
}

func referenceFromLiteraturePaper(p providers.LiteraturePaper) domain.Reference {
	authors := make([]domain.ReferenceAuthor, 0, len(p.Authors))
	for _, a := range p.Authors {
		authors = append(authors, domain.ReferenceAuthor{Family: a.Family, Given: a.Given, Literal: a.Literal})
	}
	editors := make([]domain.ReferenceAuthor, 0, len(p.Editors))
	for _, a := range p.Editors {
		editors = append(editors, domain.ReferenceAuthor{Family: a.Family, Given: a.Given, Literal: a.Literal})
	}
	return domain.Reference{
		Key:            strings.TrimSpace(p.Key),
		Type:           p.Type,
		Title:          p.Title,
		Authors:        authors,
		Editors:        editors,
		Year:           p.Year,
		ContainerTitle: p.ContainerTitle,
		Publisher:      p.Publisher,
		PublisherPlace: p.PublisherPlace,
		Institution:    p.Institution,
		Volume:         p.Volume,
		Issue:          p.Issue,
		Pages:          p.Pages,
		Edition:        p.Edition,
		DOI:            p.DOI,
		URL:            p.URL,
		ISBN:           p.ISBN,
		Note:           p.Note,
	}
}

func (m *Module) loadOnlineIndex(c *gin.Context, spaceID string) (*referenceOnlineIndex, bool) {
	refs, _, err := m.store.ListReferences(c.Request.Context(), spaceID, "", 0, 0)
	if err != nil {
		httpapi.WriteError(c, err)
		return nil, false
	}
	return newReferenceOnlineIndex(refs), true
}

// fetchReferences handles GET /references/fetch — keyword search across
// external scholarly metadata providers (Crossref + Semantic Scholar).
func (m *Module) fetchReferences(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	q := strings.TrimSpace(c.Query("q"))
	if q == "" {
		badRequest(c, "q", "请输入检索关键词")
		return
	}
	if utf8.RuneCountInString(q) > maxLiteratureQuery {
		badRequest(c, "q", "检索关键词不能超过 200 个字符")
		return
	}
	provider := strings.ToLower(strings.TrimSpace(c.DefaultQuery("provider", "all")))
	if provider == "" {
		provider = "all"
	}
	switch provider {
	case "all", "crossref", "semanticscholar":
	default:
		badRequest(c, "provider", "provider 仅支持 all、crossref 或 semanticscholar")
		return
	}
	limit := defaultLiteratureLimit
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > maxLiteratureLimit {
		limit = maxLiteratureLimit
	}
	offset := 0
	if raw := strings.TrimSpace(c.Query("offset")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			offset = n
		}
	}
	if m.literature == nil {
		httpapi.WriteError(c, literatureUnavailableError())
		return
	}
	ctx := c.Request.Context()
	res, err := m.literature.Search(ctx, q, provider, limit, offset)
	if err != nil {
		m.logger.Warn("literature fetch failed", "provider", provider, "error", err)
		m.writeLiteratureError(c, err)
		return
	}
	if res == nil {
		res = &providers.LiteratureSearchResult{}
	}
	idx, ok := m.loadOnlineIndex(c, auth.SpaceID)
	if !ok {
		return
	}
	items := make([]providers.LiteraturePaper, 0, len(res.Items))
	for _, paper := range res.Items {
		if paper.Authors == nil {
			paper.Authors = []providers.LiteratureAuthor{}
		}
		if paper.Editors == nil {
			paper.Editors = []providers.LiteratureAuthor{}
		}
		ref := referenceFromLiteraturePaper(paper)
		if strings.TrimSpace(paper.Key) == "" {
			paper.Key = refsvc.UniqueCitationKey(refsvc.SuggestCitationKey(ref), idx.keys)
		}
		paper.InLibrary = idx.matches(paper.DOI, paper.Title, paper.Year)
		items = append(items, paper)
	}
	warnings := res.Warnings
	if warnings == nil {
		warnings = []string{}
	}
	httpapi.JSON(c, http.StatusOK, literatureFetchResponse{
		Items:    items,
		Total:    res.Total,
		Provider: res.Provider,
		Query:    q,
		Warnings: warnings,
	})
}

// lookupReferenceDOI handles GET /references/lookup?doi=... — resolves a DOI
// to normalized metadata (Crossref first, Semantic Scholar fallback).
func (m *Module) lookupReferenceDOI(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	doi, err := refsvc.NormalizeDOI(c.Query("doi"))
	if err != nil {
		badRequest(c, "doi", err.Error())
		return
	}
	if m.literature == nil {
		httpapi.WriteError(c, literatureUnavailableError())
		return
	}
	paper, err := m.literature.LookupDOI(c.Request.Context(), doi)
	if err != nil {
		if !errors.Is(err, providers.ErrNotFound) {
			m.logger.Warn("literature doi lookup failed", "error", err)
		}
		m.writeLiteratureError(c, err)
		return
	}
	idx, ok := m.loadOnlineIndex(c, auth.SpaceID)
	if !ok {
		return
	}
	if paper.Authors == nil {
		paper.Authors = []providers.LiteratureAuthor{}
	}
	if paper.Editors == nil {
		paper.Editors = []providers.LiteratureAuthor{}
	}
	ref := referenceFromLiteraturePaper(*paper)
	if strings.TrimSpace(paper.Key) == "" {
		paper.Key = refsvc.UniqueCitationKey(refsvc.SuggestCitationKey(ref), idx.keys)
	}
	paper.InLibrary = idx.matches(paper.DOI, paper.Title, paper.Year)
	httpapi.JSON(c, http.StatusOK, paper)
}

type fetchImportRequest struct {
	Items []providers.LiteraturePaper `json:"items"`
}

// importFetchedReferences handles POST /references/fetch/import — adds
// selected external metadata to the space library, skipping duplicates by DOI
// or title+year and de-duplicating citation keys.
func (m *Module) importFetchedReferences(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	var req fetchImportRequest
	if !httpapi.DecodeJSONLimit(c, &req, maxFetchImportBytes) {
		return
	}
	if len(req.Items) == 0 {
		badRequest(c, "items", "请选择要导入的文献")
		return
	}
	if len(req.Items) > maxFetchImportItems {
		badRequest(c, "items", "单次最多导入 50 条文献")
		return
	}
	idx, ok := m.loadOnlineIndex(c, auth.SpaceID)
	if !ok {
		return
	}
	result := importResult{Errors: []refsvc.ImportIssue{}}
	now := nowUTC()
	ctx := c.Request.Context()
	for i := range req.Items {
		ref := referenceFromLiteraturePaper(req.Items[i])
		if strings.TrimSpace(ref.Key) == "" {
			ref.Key = refsvc.SuggestCitationKey(ref)
		}
		if verr := normalizeReference(&ref); verr != nil {
			result.Errors = append(result.Errors, refsvc.ImportIssue{Index: i + 1, Key: ref.Key, Message: verr.Error()})
			continue
		}
		if idx.matches(ref.DOI, ref.Title, ref.Year) {
			msg := "文献已在文献库中（相同题名与年份）"
			if strings.TrimSpace(ref.DOI) != "" && idx.dois[strings.ToLower(strings.TrimSpace(ref.DOI))] {
				msg = "文献已在文献库中（相同 DOI）"
			}
			result.Errors = append(result.Errors, refsvc.ImportIssue{Index: i + 1, Key: ref.Key, Message: msg})
			continue
		}
		if idx.keys[strings.ToLower(ref.Key)] {
			ref.Key = refsvc.UniqueCitationKey(ref.Key, idx.keys)
			if _, verr := validateReferenceKey(ref.Key); verr != nil {
				result.Errors = append(result.Errors, refsvc.ImportIssue{Index: i + 1, Key: ref.Key, Message: verr.Error()})
				continue
			}
		}
		ref.ID = uuid.NewString()
		ref.SpaceID = auth.SpaceID
		ref.CreatedBy = auth.UserID
		ref.CreatedAt = now
		ref.UpdatedAt = now
		if cerr := m.store.CreateReference(ctx, &ref); cerr != nil {
			result.Errors = append(result.Errors, refsvc.ImportIssue{Index: i + 1, Key: ref.Key, Message: "创建失败：" + errMessage(cerr)})
			continue
		}
		idx.mark(ref)
		result.Created++
	}
	result.Skipped = len(result.Errors)
	m.audit(c, auth, "reference.fetch_import", "reference", "", map[string]any{
		"created": result.Created, "skipped": result.Skipped,
	})
	httpapi.JSON(c, http.StatusOK, result)
}

func literatureUnavailableError() *httpapi.APIError {
	return httpapi.NewError(http.StatusServiceUnavailable, "literature_unavailable", "文献元数据服务暂不可用，请稍后重试")
}

func (m *Module) writeLiteratureError(c *gin.Context, err error) {
	if errors.Is(err, providers.ErrNotFound) {
		httpapi.WriteError(c, httpapi.NewError(http.StatusNotFound, "reference_not_found", "未找到该 DOI 对应的文献"))
		return
	}
	var pe *providers.Error
	if errors.As(err, &pe) || errors.Is(err, providers.ErrUnavailable) {
		httpapi.WriteError(c, httpapi.NewError(http.StatusBadGateway, "literature_unavailable", "文献元数据服务暂时不可用，请稍后重试"))
		return
	}
	httpapi.WriteError(c, err)
}
