package aiapi

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/providers"
)

type fakeLiterature struct {
	searchRes    *providers.LiteratureSearchResult
	searchErr    error
	lookupPaper  *providers.LiteraturePaper
	lookupErr    error
	lastQuery    string
	lastProvider string
	lastLimit    int
	lastOffset   int
	lastDOI      string
}

func (f *fakeLiterature) Search(_ context.Context, query, provider string, limit, offset int) (*providers.LiteratureSearchResult, error) {
	f.lastQuery, f.lastProvider, f.lastLimit, f.lastOffset = query, provider, limit, offset
	return f.searchRes, f.searchErr
}

func (f *fakeLiterature) LookupDOI(_ context.Context, doi string) (*providers.LiteraturePaper, error) {
	f.lastDOI = doi
	return f.lookupPaper, f.lookupErr
}

func TestFetchReferencesSearchAndImport(t *testing.T) {
	env := newTestEnv(t)
	// One reference already in the library (same DOI as a search hit).
	existingBody := validReferenceBody("existing2020")
	existingBody["doi"] = "10.1/existing"
	existingBody["title"] = "Old Paper"
	existingBody["year"] = "2020"
	env.expectStatus(env.request(http.MethodPost, "/api/v1/references", existingBody), http.StatusCreated)

	fake := &fakeLiterature{searchRes: &providers.LiteratureSearchResult{
		Provider: "all",
		Total:    25,
		Warnings: []string{"Crossref 暂时不可用，已仅显示 Semantic Scholar 结果"},
		Items: []providers.LiteraturePaper{
			{Type: "article", Title: "Old Paper", Authors: []providers.LiteratureAuthor{{Family: "Old", Given: "Author"}}, Year: "2020", DOI: "10.1/existing", Source: "semanticscholar"},
			{Type: "article", Title: "New Paper", Authors: []providers.LiteratureAuthor{{Family: "Smith", Given: "John"}}, Year: "2024", ContainerTitle: "Journal of Tests", Volume: "12", Issue: "3", Pages: "1--10", DOI: "10.1/new", URL: "https://doi.org/10.1/new", Source: "semanticscholar", Abstract: "ignored on import"},
			{Type: "misc", Title: "No DOI Paper", Authors: []providers.LiteratureAuthor{{Family: "Lee"}}, Year: "2023", Source: "crossref"},
		},
	}}
	env.mod.literature = fake

	w := env.request(http.MethodGet, "/api/v1/references/fetch?q=transformer&provider=all&limit=7&offset=2", nil)
	env.expectStatus(w, http.StatusOK)
	if fake.lastQuery != "transformer" || fake.lastProvider != "all" || fake.lastLimit != 7 || fake.lastOffset != 2 {
		t.Fatalf("fake received query=%q provider=%q limit=%d offset=%d", fake.lastQuery, fake.lastProvider, fake.lastLimit, fake.lastOffset)
	}
	var fetched literatureFetchResponse
	env.data(w, &fetched)
	if len(fetched.Items) != 3 || fetched.Total != 25 || fetched.Provider != "all" || fetched.Query != "transformer" {
		t.Fatalf("fetch response = %+v", fetched)
	}
	if len(fetched.Warnings) != 1 || !strings.Contains(fetched.Warnings[0], "Crossref") {
		t.Fatalf("warnings = %+v", fetched.Warnings)
	}
	if !fetched.Items[0].InLibrary || fetched.Items[1].InLibrary || fetched.Items[2].InLibrary {
		t.Fatalf("in_library flags = %+v", fetched.Items)
	}
	if fetched.Items[1].Key == "" || fetched.Items[1].Key != "smith2024" {
		t.Fatalf("suggested key = %q", fetched.Items[1].Key)
	}

	// Validation.
	env.expectStatus(env.request(http.MethodGet, "/api/v1/references/fetch", nil), http.StatusBadRequest)
	env.expectStatus(env.request(http.MethodGet, "/api/v1/references/fetch?q=x&provider=scholar", nil), http.StatusBadRequest)
	env.expectStatus(env.request(http.MethodGet, "/api/v1/references/fetch?q="+strings.Repeat("a", 201), nil), http.StatusBadRequest)

	// Import selected items: new, duplicate DOI, no-DOI, key collision, and one invalid.
	noDOI := fetched.Items[2]
	collision := providers.LiteraturePaper{Key: "smith2024", Type: "article", Title: "Collision Paper", Authors: []providers.LiteratureAuthor{{Family: "Smith", Given: "John"}}, Year: "2025", DOI: "10.1/collision"}
	invalid := providers.LiteraturePaper{Key: "bad", Title: "   "}
	w = env.request(http.MethodPost, "/api/v1/references/fetch/import", map[string]any{
		"items": []providers.LiteraturePaper{fetched.Items[1], fetched.Items[0], noDOI, collision, invalid},
	})
	env.expectStatus(w, http.StatusOK)
	var imported importResult
	env.data(w, &imported)
	if imported.Created != 3 || imported.Skipped != 2 || len(imported.Errors) != 2 {
		t.Fatalf("import result = %+v", imported)
	}
	if imported.Errors[0].Message == "" || !strings.Contains(imported.Errors[0].Message, "DOI") {
		t.Fatalf("duplicate error = %+v", imported.Errors[0])
	}

	// Verify stored references and key collision suffix.
	w = env.request(http.MethodGet, "/api/v1/references?limit=100", nil)
	env.expectStatus(w, http.StatusOK)
	var list struct {
		Items []domain.Reference `json:"items"`
		Total int                `json:"total"`
	}
	env.data(w, &list)
	if list.Total != 4 {
		t.Fatalf("total = %d, want 4", list.Total)
	}
	byKey := map[string]domain.Reference{}
	for _, r := range list.Items {
		byKey[r.Key] = r
	}
	newRef, ok := byKey["smith2024"]
	if !ok {
		t.Fatalf("missing smith2024 in %+v", byKey)
	}
	if newRef.DOI != "10.1/new" || newRef.Title != "New Paper" || newRef.ContainerTitle != "Journal of Tests" || len(newRef.Authors) != 1 || newRef.Authors[0].Family != "Smith" {
		t.Fatalf("stored fetched ref = %+v", newRef)
	}
	if _, ok := byKey["smith2024a"]; !ok {
		t.Fatalf("expected smith2024a collision suffix, got keys %v", keysOf(byKey))
	}
	if _, ok := byKey["lee2023"]; !ok {
		t.Fatalf("missing lee2023, got keys %v", keysOf(byKey))
	}

	// Re-import is idempotent (duplicates skipped).
	w = env.request(http.MethodPost, "/api/v1/references/fetch/import", map[string]any{
		"items": []providers.LiteraturePaper{fetched.Items[1], fetched.Items[0]},
	})
	env.expectStatus(w, http.StatusOK)
	env.data(w, &imported)
	if imported.Created != 0 || imported.Skipped != 2 {
		t.Fatalf("re-import result = %+v", imported)
	}

	// Empty / oversized request validation.
	env.expectStatus(env.request(http.MethodPost, "/api/v1/references/fetch/import", map[string]any{"items": []any{}}), http.StatusBadRequest)
	tooMany := make([]providers.LiteraturePaper, 51)
	for i := range tooMany {
		tooMany[i] = providers.LiteraturePaper{Title: fmt.Sprintf("T%d", i)}
	}
	env.expectStatus(env.request(http.MethodPost, "/api/v1/references/fetch/import", map[string]any{"items": tooMany}), http.StatusBadRequest)
}

func keysOf(m map[string]domain.Reference) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestLookupDOIAndErrors(t *testing.T) {
	env := newTestEnv(t)
	fake := &fakeLiterature{lookupPaper: &providers.LiteraturePaper{
		Type:           "article",
		Title:          "Attention Is All You Need",
		Authors:        []providers.LiteratureAuthor{{Family: "Vaswani", Given: "Ashish"}},
		Year:           "2017",
		ContainerTitle: "NeurIPS",
		DOI:            "10.1000/xyz",
		URL:            "https://doi.org/10.1000/xyz",
		Source:         "crossref",
	}}
	env.mod.literature = fake

	// Normalizes doi.org URLs before calling the provider.
	w := env.request(http.MethodGet, "/api/v1/references/lookup?doi="+url.QueryEscape("https://doi.org/10.1000/xyz"), nil)
	env.expectStatus(w, http.StatusOK)
	if fake.lastDOI != "10.1000/xyz" {
		t.Fatalf("lookup DOI = %q", fake.lastDOI)
	}
	var paper providers.LiteraturePaper
	env.data(w, &paper)
	if paper.Key != "vaswani2017" || paper.Title != "Attention Is All You Need" || paper.InLibrary {
		t.Fatalf("lookup result = %+v", paper)
	}

	// Once it's in the library, lookups mark in_library.
	body := validReferenceBody("vaswani2017")
	body["doi"] = "10.1000/xyz"
	body["title"] = "Attention Is All You Need"
	body["year"] = "2017"
	env.expectStatus(env.request(http.MethodPost, "/api/v1/references", body), http.StatusCreated)
	w = env.request(http.MethodGet, "/api/v1/references/lookup?doi=10.1000/xyz", nil)
	env.expectStatus(w, http.StatusOK)
	env.data(w, &paper)
	if !paper.InLibrary {
		t.Fatalf("expected in_library=true: %+v", paper)
	}

	// Invalid DOI.
	env.expectStatus(env.request(http.MethodGet, "/api/v1/references/lookup?doi=not-a-doi", nil), http.StatusBadRequest)
	env.expectStatus(env.request(http.MethodGet, "/api/v1/references/lookup", nil), http.StatusBadRequest)

	// Provider not found → 404 reference_not_found.
	fake.lookupErr = &providers.Error{Provider: "literature", Message: "doi not found", Err: providers.ErrNotFound}
	w = env.request(http.MethodGet, "/api/v1/references/lookup?doi=10.1000/missing", nil)
	env.expectStatus(w, http.StatusNotFound)
	if code, _ := env.errorBody(w); code != "reference_not_found" {
		t.Fatalf("not found code = %q", code)
	}

	// Provider unavailable → 502 literature_unavailable.
	fake.lookupErr = &providers.Error{Provider: "crossref", StatusCode: 503, Message: "down", Retryable: true, Err: providers.ErrUnavailable}
	w = env.request(http.MethodGet, "/api/v1/references/lookup?doi=10.1000/down", nil)
	env.expectStatus(w, http.StatusBadGateway)
	if code, _ := env.errorBody(w); code != "literature_unavailable" {
		t.Fatalf("unavailable code = %q", code)
	}

	// Search upstream failure maps the same way.
	fake.searchErr = &providers.Error{Provider: "crossref", StatusCode: 503, Message: "down", Retryable: true, Err: providers.ErrUnavailable}
	w = env.request(http.MethodGet, "/api/v1/references/fetch?q=x", nil)
	env.expectStatus(w, http.StatusBadGateway)
	if code, _ := env.errorBody(w); code != "literature_unavailable" {
		t.Fatalf("fetch unavailable code = %q", code)
	}
}
