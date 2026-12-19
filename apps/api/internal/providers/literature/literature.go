// Package literature implements the scholarly metadata provider port using
// the public Crossref and Semantic Scholar REST APIs. Both endpoints are fixed
// vendor hosts (never user-supplied URLs); requests carry bounded timeouts,
// response size caps and ctx cancellation.
package literature

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"deepwrite/api/internal/providers"
)

const (
	defaultCrossrefBaseURL = "https://api.crossref.org"
	defaultS2BaseURL       = "https://api.semanticscholar.org/graph/v1"
	defaultTimeout         = 12 * time.Second
	maxBodyBytes           = 4 << 20
)

// Options configures the literature metadata client.
type Options struct {
	Timeout                time.Duration
	Mailto                 string
	SemanticScholarAPIKey  string
	UserAgent              string
	CrossrefBaseURL        string
	SemanticScholarBaseURL string
	HTTPClient             *http.Client
}

// Client aggregates Crossref and Semantic Scholar metadata.
type Client struct {
	timeout     time.Duration
	mailto      string
	s2Key       string
	userAgent   string
	crossrefURL string
	s2URL       string
	http        *http.Client
}

// New builds the literature metadata provider.
func New(opts Options) *Client {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	ua := strings.TrimSpace(opts.UserAgent)
	if ua == "" {
		ua = "DeepWrite/1.0"
		if opts.Mailto != "" {
			ua += " (mailto:" + opts.Mailto + ")"
		}
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{}
	}
	return &Client{
		timeout:     timeout,
		mailto:      strings.TrimSpace(opts.Mailto),
		s2Key:       strings.TrimSpace(opts.SemanticScholarAPIKey),
		userAgent:   ua,
		crossrefURL: strings.TrimRight(defaultIfEmpty(opts.CrossrefBaseURL, defaultCrossrefBaseURL), "/"),
		s2URL:       strings.TrimRight(defaultIfEmpty(opts.SemanticScholarBaseURL, defaultS2BaseURL), "/"),
		http:        client,
	}
}

func defaultIfEmpty(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func (c *Client) Name() string { return "literature" }

// Search queries one or both providers. With provider "all", results are
// interleaved by rank and deduplicated by DOI (fallback title+year); if one
// provider fails the other's results are returned with a warning.
func (c *Client) Search(ctx context.Context, query, provider string, limit, offset int) (*providers.LiteratureSearchResult, error) {
	if strings.TrimSpace(query) == "" {
		return nil, &providers.Error{Provider: c.Name(), Message: "empty query"}
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "", "all":
		return c.searchAll(ctx, query, limit, offset)
	case "crossref":
		items, total, err := c.crossrefSearch(ctx, query, limit, offset)
		if err != nil {
			return nil, err
		}
		return &providers.LiteratureSearchResult{Items: items, Total: total, Provider: "crossref"}, nil
	case "semanticscholar":
		items, total, err := c.s2Search(ctx, query, limit, offset)
		if err != nil {
			return nil, err
		}
		return &providers.LiteratureSearchResult{Items: items, Total: total, Provider: "semanticscholar"}, nil
	default:
		return nil, &providers.Error{Provider: c.Name(), Message: "unsupported literature provider"}
	}
}

func (c *Client) searchAll(ctx context.Context, query string, limit, offset int) (*providers.LiteratureSearchResult, error) {
	type outcome struct {
		provider string
		items    []providers.LiteraturePaper
		total    int
		err      error
	}
	ch := make(chan outcome, 2)
	go func() {
		items, total, err := c.crossrefSearch(ctx, query, limit, offset)
		ch <- outcome{provider: "crossref", items: items, total: total, err: err}
	}()
	go func() {
		items, total, err := c.s2Search(ctx, query, limit, offset)
		ch <- outcome{provider: "semanticscholar", items: items, total: total, err: err}
	}()
	var cross, s2 outcome
	for i := 0; i < 2; i++ {
		res := <-ch
		if res.provider == "crossref" {
			cross = res
		} else {
			s2 = res
		}
	}
	if cross.err != nil && s2.err != nil {
		if ctx.Err() != nil {
			return nil, cross.err
		}
		return nil, cross.err
	}
	warnings := make([]string, 0, 1)
	if cross.err != nil {
		warnings = append(warnings, "Crossref 暂时不可用，已仅显示 Semantic Scholar 结果")
		cross.items, cross.total = nil, 0
	}
	if s2.err != nil {
		warnings = append(warnings, "Semantic Scholar 暂时不可用，已仅显示 Crossref 结果")
		s2.items, s2.total = nil, 0
	}
	merged := interleavePapers(cross.items, s2.items, limit)
	return &providers.LiteratureSearchResult{
		Items:    merged,
		Total:    cross.total + s2.total,
		Provider: "all",
		Warnings: warnings,
	}, nil
}

func paperDedupKeys(p providers.LiteraturePaper) []string {
	keys := make([]string, 0, 2)
	if doi := strings.ToLower(strings.TrimSpace(p.DOI)); doi != "" {
		keys = append(keys, "doi:"+doi)
	}
	title := normalizeTitle(p.Title)
	if title != "" {
		keys = append(keys, "title:"+title+"|"+strings.TrimSpace(p.Year))
	}
	return keys
}

var nonAlnumRe = regexp.MustCompile(`[^\p{L}\p{N}]+`)

func normalizeTitle(title string) string {
	return strings.ToLower(nonAlnumRe.ReplaceAllString(title, ""))
}

// interleavePapers alternates providers by rank, drops duplicates and merges
// missing fields from later duplicates.
func interleavePapers(a, b []providers.LiteraturePaper, limit int) []providers.LiteraturePaper {
	out := make([]providers.LiteraturePaper, 0, limit)
	indexByKey := make(map[string]int)
	add := func(p providers.LiteraturePaper) bool {
		if len(out) >= limit {
			return false
		}
		keys := paperDedupKeys(p)
		for _, k := range keys {
			if idx, ok := indexByKey[k]; ok {
				out[idx] = mergePaper(out[idx], p)
				return true
			}
		}
		for _, k := range keys {
			indexByKey[k] = len(out)
		}
		out = append(out, p)
		return true
	}
	maxLen := len(a)
	if len(b) > maxLen {
		maxLen = len(b)
	}
	for i := 0; i < maxLen && len(out) < limit; i++ {
		if i < len(a) {
			add(a[i])
		}
		if i < len(b) {
			add(b[i])
		}
	}
	return out
}

func mergePaper(dst, src providers.LiteraturePaper) providers.LiteraturePaper {
	if dst.Abstract == "" {
		dst.Abstract = src.Abstract
	}
	if dst.ContainerTitle == "" {
		dst.ContainerTitle = src.ContainerTitle
	}
	if dst.Volume == "" {
		dst.Volume = src.Volume
	}
	if dst.Issue == "" {
		dst.Issue = src.Issue
	}
	if dst.Pages == "" {
		dst.Pages = src.Pages
	}
	if dst.Publisher == "" {
		dst.Publisher = src.Publisher
	}
	if dst.URL == "" {
		dst.URL = src.URL
	}
	if dst.DOI == "" {
		dst.DOI = src.DOI
	}
	if dst.ISBN == "" {
		dst.ISBN = src.ISBN
	}
	if len(dst.Authors) == 0 {
		dst.Authors = src.Authors
	}
	if dst.Year == "" {
		dst.Year = src.Year
	}
	return dst
}

// LookupDOI resolves a DOI through Crossref, falling back to Semantic Scholar.
func (c *Client) LookupDOI(ctx context.Context, doi string) (*providers.LiteraturePaper, error) {
	doi = strings.TrimSpace(doi)
	if doi == "" {
		return nil, &providers.Error{Provider: c.Name(), Message: "empty doi"}
	}
	paper, crossErr := c.crossrefLookup(ctx, doi)
	if crossErr == nil && paper != nil {
		return paper, nil
	}
	s2Paper, s2Err := c.s2Lookup(ctx, doi)
	if s2Err == nil && s2Paper != nil {
		return s2Paper, nil
	}
	if errors.Is(crossErr, providers.ErrNotFound) && errors.Is(s2Err, providers.ErrNotFound) {
		return nil, &providers.Error{Provider: c.Name(), Message: "doi not found", Err: providers.ErrNotFound}
	}
	// Prefer surfacing an upstream failure over a false "not found" when one
	// provider was unreachable; retrying may resolve the DOI there.
	if crossErr != nil {
		return nil, crossErr
	}
	if s2Err != nil {
		return nil, s2Err
	}
	return nil, &providers.Error{Provider: c.Name(), Message: "doi not found", Err: providers.ErrNotFound}
}

/* ------------------------------ HTTP plumbing ------------------------------ */

func (c *Client) doJSON(ctx context.Context, provider, endpoint string, headers map[string]string, dst any) error {
	reqCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return &providers.Error{Provider: provider, Message: "cannot build request", Err: err}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	for k, v := range headers {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return &providers.Error{Provider: provider, Message: "request cancelled", Err: err}
		}
		return &providers.Error{
			Provider:  provider,
			Message:   "upstream request failed",
			Retryable: true,
			Err:       fmt.Errorf("%w: %v", providers.ErrUnavailable, err),
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return &providers.Error{Provider: provider, StatusCode: http.StatusNotFound, Message: "not found", Err: providers.ErrNotFound}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		retryable := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		pe := &providers.Error{
			Provider:   provider,
			StatusCode: resp.StatusCode,
			Message:    fmt.Sprintf("upstream status %d", resp.StatusCode),
			Retryable:  retryable,
		}
		if retryable {
			pe.Err = providers.ErrUnavailable
		}
		if ra := parseRetryAfter(resp.Header.Get("Retry-After")); ra > 0 {
			pe.RetryAfter = ra
		}
		return pe
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil {
		return &providers.Error{Provider: provider, Message: "upstream read failed", Retryable: true, Err: fmt.Errorf("%w: %v", providers.ErrUnavailable, err)}
	}
	if len(data) > maxBodyBytes {
		return &providers.Error{Provider: provider, Message: "upstream response too large"}
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return &providers.Error{Provider: provider, Message: "invalid JSON from upstream", Err: err}
	}
	return nil
}

func parseRetryAfter(raw string) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(raw); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

/* -------------------------------- Crossref -------------------------------- */

type crossrefWorksResponse struct {
	Message struct {
		TotalResults int            `json:"total-results"`
		Items        []crossrefWork `json:"items"`
	} `json:"message"`
}

type crossrefWorkResponse struct {
	Message crossrefWork `json:"message"`
}

type crossrefDate struct {
	DateParts [][]int `json:"date-parts"`
}

type crossrefPerson struct {
	Given  string `json:"given"`
	Family string `json:"family"`
	Name   string `json:"name"`
}

type crossrefWork struct {
	DOI               string           `json:"DOI"`
	Title             []string         `json:"title"`
	Author            []crossrefPerson `json:"author"`
	Editor            []crossrefPerson `json:"editor"`
	Issued            crossrefDate     `json:"issued"`
	PublishedPrint    crossrefDate     `json:"published-print"`
	PublishedOnline   crossrefDate     `json:"published-online"`
	ContainerTitle    []string         `json:"container-title"`
	Publisher         string           `json:"publisher"`
	PublisherLocation string           `json:"publisher-location"`
	Type              string           `json:"type"`
	Volume            string           `json:"volume"`
	Issue             string           `json:"issue"`
	Page              string           `json:"page"`
	EditionNumber     string           `json:"edition-number"`
	ISBN              any              `json:"ISBN"`
	URL               string           `json:"URL"`
	Abstract          string           `json:"abstract"`
}

func (c *Client) crossrefEndpoint(path string, params url.Values) string {
	if c.mailto != "" {
		params.Set("mailto", c.mailto)
	}
	if enc := params.Encode(); enc != "" {
		return c.crossrefURL + path + "?" + enc
	}
	return c.crossrefURL + path
}

func (c *Client) crossrefSearch(ctx context.Context, query string, limit, offset int) ([]providers.LiteraturePaper, int, error) {
	params := url.Values{}
	params.Set("query", query)
	params.Set("rows", strconv.Itoa(limit))
	params.Set("offset", strconv.Itoa(offset))
	var decoded crossrefWorksResponse
	if err := c.doJSON(ctx, "crossref", c.crossrefEndpoint("/works", params), nil, &decoded); err != nil {
		return nil, 0, err
	}
	items := make([]providers.LiteraturePaper, 0, len(decoded.Message.Items))
	for _, work := range decoded.Message.Items {
		paper, ok := crossrefToPaper(work)
		if !ok {
			continue
		}
		items = append(items, paper)
	}
	return items, decoded.Message.TotalResults, nil
}

func (c *Client) crossrefLookup(ctx context.Context, doi string) (*providers.LiteraturePaper, error) {
	var decoded crossrefWorkResponse
	if err := c.doJSON(ctx, "crossref", c.crossrefEndpoint("/works/"+escapeDOIPath(doi), url.Values{}), nil, &decoded); err != nil {
		return nil, err
	}
	paper, ok := crossrefToPaper(decoded.Message)
	if !ok {
		return nil, &providers.Error{Provider: "crossref", StatusCode: http.StatusNotFound, Message: "incomplete crossref record", Err: providers.ErrNotFound}
	}
	return &paper, nil
}

func escapeDOIPath(doi string) string {
	parts := strings.Split(strings.TrimSpace(doi), "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

func crossrefToPaper(w crossrefWork) (providers.LiteraturePaper, bool) {
	title := collapseSpace(firstNonEmpty(w.Title...))
	if title == "" {
		return providers.LiteraturePaper{}, false
	}
	doi := strings.TrimSpace(w.DOI)
	paper := providers.LiteraturePaper{
		Type:           mapCrossrefType(w.Type),
		Title:          title,
		Authors:        crossrefAuthors(w.Author),
		Editors:        crossrefAuthors(w.Editor),
		Year:           firstYear(w.Issued, w.PublishedPrint, w.PublishedOnline),
		ContainerTitle: collapseSpace(firstNonEmpty(w.ContainerTitle...)),
		Publisher:      strings.TrimSpace(w.Publisher),
		PublisherPlace: strings.TrimSpace(w.PublisherLocation),
		Volume:         strings.TrimSpace(w.Volume),
		Issue:          strings.TrimSpace(w.Issue),
		Pages:          strings.TrimSpace(w.Page),
		Edition:        strings.TrimSpace(w.EditionNumber),
		DOI:            doi,
		URL:            strings.TrimSpace(w.URL),
		ISBN:           firstStringFromAny(w.ISBN),
		Abstract:       cleanAbstract(w.Abstract),
		Source:         "crossref",
		ExternalID:     doi,
	}
	if paper.URL == "" && doi != "" {
		paper.URL = "https://doi.org/" + doi
	}
	return paper, true
}

func mapCrossrefType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "journal-article":
		return "article"
	case "book", "monograph", "edited-book", "reference-book":
		return "book"
	case "proceedings-article":
		return "inproceedings"
	case "book-chapter", "book-section", "book-part":
		return "incollection"
	case "dissertation":
		return "thesis"
	case "report", "standard":
		return "report"
	default:
		return "misc"
	}
}

func crossrefAuthors(people []crossrefPerson) []providers.LiteratureAuthor {
	out := make([]providers.LiteratureAuthor, 0, len(people))
	for _, p := range people {
		family := strings.TrimSpace(p.Family)
		given := strings.TrimSpace(p.Given)
		name := strings.TrimSpace(p.Name)
		if family == "" && given == "" && name == "" {
			continue
		}
		if family == "" && given == "" {
			out = append(out, providers.LiteratureAuthor{Literal: name})
			continue
		}
		if family == "" {
			family = given
			given = ""
		}
		out = append(out, providers.LiteratureAuthor{Family: family, Given: given})
	}
	return out
}

func firstYear(dates ...crossrefDate) string {
	for _, d := range dates {
		for _, part := range d.DateParts {
			if len(part) > 0 && part[0] > 0 {
				return strconv.Itoa(part[0])
			}
		}
	}
	return ""
}

func firstStringFromAny(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case []any:
		for _, item := range t {
			if s := firstStringFromAny(item); s != "" {
				return s
			}
		}
	}
	return ""
}

var htmlTagRe = regexp.MustCompile(`<[^>]*>`)

func cleanAbstract(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = htmlTagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = collapseSpace(s)
	if r := []rune(s); len(r) > 1200 {
		s = string(r[:1200]) + "…"
	}
	return s
}

func collapseSpace(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

/* ----------------------------- Semantic Scholar ----------------------------- */

type s2SearchResponse struct {
	Total int       `json:"total"`
	Data  []s2Paper `json:"data"`
}

type s2Author struct {
	Name string `json:"name"`
}

type s2Journal struct {
	Name   string `json:"name"`
	Volume string `json:"volume"`
	Pages  string `json:"pages"`
}

type s2ExternalIDs struct {
	DOI    string `json:"DOI"`
	ArXiv  string `json:"ArXiv"`
	PubMed string `json:"PubMed"`
}

type s2Paper struct {
	PaperID          string        `json:"paperId"`
	Title            string        `json:"title"`
	Abstract         string        `json:"abstract"`
	Year             int           `json:"year"`
	Authors          []s2Author    `json:"authors"`
	Venue            string        `json:"venue"`
	Journal          *s2Journal    `json:"journal"`
	ExternalIDs      s2ExternalIDs `json:"externalIds"`
	URL              string        `json:"url"`
	PublicationTypes []string      `json:"publicationTypes"`
}

const s2Fields = "paperId,title,abstract,year,authors,venue,journal,externalIds,url,publicationTypes"

func (c *Client) s2Headers() map[string]string {
	if c.s2Key == "" {
		return nil
	}
	return map[string]string{"x-api-key": c.s2Key}
}

func (c *Client) s2Search(ctx context.Context, query string, limit, offset int) ([]providers.LiteraturePaper, int, error) {
	params := url.Values{}
	params.Set("query", query)
	params.Set("limit", strconv.Itoa(limit))
	params.Set("offset", strconv.Itoa(offset))
	params.Set("fields", s2Fields)
	endpoint := c.s2URL + "/paper/search?" + params.Encode()
	var decoded s2SearchResponse
	if err := c.doJSON(ctx, "semanticscholar", endpoint, c.s2Headers(), &decoded); err != nil {
		return nil, 0, err
	}
	items := make([]providers.LiteraturePaper, 0, len(decoded.Data))
	for _, paper := range decoded.Data {
		if converted, ok := s2ToPaper(paper); ok {
			items = append(items, converted)
		}
	}
	return items, decoded.Total, nil
}

func (c *Client) s2Lookup(ctx context.Context, doi string) (*providers.LiteraturePaper, error) {
	endpoint := c.s2URL + "/paper/DOI:" + escapeDOIPath(doi) + "?fields=" + s2Fields
	var decoded s2Paper
	if err := c.doJSON(ctx, "semanticscholar", endpoint, c.s2Headers(), &decoded); err != nil {
		return nil, err
	}
	paper, ok := s2ToPaper(decoded)
	if !ok {
		return nil, &providers.Error{Provider: "semanticscholar", StatusCode: http.StatusNotFound, Message: "incomplete record", Err: providers.ErrNotFound}
	}
	return &paper, nil
}

func s2ToPaper(p s2Paper) (providers.LiteraturePaper, bool) {
	title := collapseSpace(p.Title)
	if title == "" {
		return providers.LiteraturePaper{}, false
	}
	doi := strings.TrimSpace(p.ExternalIDs.DOI)
	container := strings.TrimSpace(p.Venue)
	volume, pages := "", ""
	if p.Journal != nil {
		if strings.TrimSpace(p.Journal.Name) != "" {
			container = strings.TrimSpace(p.Journal.Name)
		}
		volume = strings.TrimSpace(p.Journal.Volume)
		pages = strings.TrimSpace(p.Journal.Pages)
	}
	year := ""
	if p.Year > 0 {
		year = strconv.Itoa(p.Year)
	}
	// Reject implausible years from noisy records.
	if y, err := strconv.Atoi(year); err == nil && (y < 1000 || y > 2100) {
		year = ""
	}
	authors := make([]providers.LiteratureAuthor, 0, len(p.Authors))
	for _, a := range p.Authors {
		if author, ok := parseS2Name(a.Name); ok {
			authors = append(authors, author)
		}
	}
	note := ""
	if p.ExternalIDs.ArXiv != "" {
		note = "arXiv:" + p.ExternalIDs.ArXiv
	}
	if p.ExternalIDs.PubMed != "" {
		if note != "" {
			note += " "
		}
		note += "PMID:" + p.ExternalIDs.PubMed
	}
	u := strings.TrimSpace(p.URL)
	if u == "" && doi != "" {
		u = "https://doi.org/" + doi
	} else if u == "" && p.PaperID != "" {
		u = "https://www.semanticscholar.org/paper/" + p.PaperID
	}
	externalID := p.PaperID
	if externalID == "" {
		externalID = doi
	}
	return providers.LiteraturePaper{
		Type:           mapS2Type(p.PublicationTypes, p.Journal),
		Title:          title,
		Authors:        authors,
		Year:           year,
		ContainerTitle: container,
		Volume:         volume,
		Pages:          pages,
		DOI:            doi,
		URL:            u,
		Note:           note,
		Abstract:       cleanAbstract(p.Abstract),
		Source:         "semanticscholar",
		ExternalID:     externalID,
	}, true
}

func mapS2Type(types []string, journal *s2Journal) string {
	for _, t := range types {
		switch strings.ToLower(strings.ReplaceAll(strings.TrimSpace(t), " ", "")) {
		case "journalarticle", "review", "casereport", "clinicaltrial", "study":
			return "article"
		case "conference", "conferencepaper":
			return "inproceedings"
		case "book":
			return "book"
		case "booksection", "chapter":
			return "incollection"
		}
	}
	if journal != nil && strings.TrimSpace(journal.Name) != "" {
		return "article"
	}
	return "misc"
}

func parseS2Name(raw string) (providers.LiteratureAuthor, bool) {
	name := collapseSpace(raw)
	if name == "" {
		return providers.LiteratureAuthor{}, false
	}
	fields := strings.Fields(name)
	if len(fields) == 1 {
		return providers.LiteratureAuthor{Family: fields[0]}, true
	}
	if containsCJK(name) && !strings.ContainsAny(name, " ") {
		return providers.LiteratureAuthor{Family: name}, true
	}
	return providers.LiteratureAuthor{
		Family: fields[len(fields)-1],
		Given:  strings.Join(fields[:len(fields)-1], " "),
	}, true
}

func containsCJK(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r) {
			return true
		}
	}
	return false
}

var _ providers.Literature = (*Client)(nil)
