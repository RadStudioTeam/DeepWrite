package literature

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"deepwrite/api/internal/providers"
)

func TestCrossrefSearchMapping(t *testing.T) {
	var gotPath, gotQuery, gotMailto, gotUA string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.Query().Get("query")
		gotMailto = r.URL.Query().Get("mailto")
		gotUA = r.Header.Get("User-Agent")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
		  "message": {
		    "total-results": 42,
		    "items": [
		      {
		        "DOI": "10.1000/xyz",
		        "title": ["Attention Is All You Need"],
		        "author": [{"given": "Ashish", "family": "Vaswani"}, {"name": "DeepMind Team"}],
		        "issued": {"date-parts": [[2017, 6, 12]]},
		        "container-title": ["NeurIPS"],
		        "publisher": "Curran Associates",
		        "publisher-location": "Red Hook, NY",
		        "type": "proceedings-article",
		        "page": "5998-6008",
		        "ISBN": ["978-1-5108-0000-0"],
		        "URL": "https://example.org/paper",
		        "abstract": "<jats:p>We propose &amp; study the Transformer.</jats:p>"
		      },
		      {"DOI": "10.1000/notitle", "title": []}
		    ]
		  }
		}`))
	}))
	defer ts.Close()

	c := New(Options{CrossrefBaseURL: ts.URL, Mailto: "team@example.com"})
	res, err := c.Search(context.Background(), "transformer", "crossref", 10, 20)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if gotPath != "/works" || gotQuery != "transformer" || gotMailto != "team@example.com" || !strings.Contains(gotUA, "team@example.com") {
		t.Fatalf("request = path %q query %q mailto %q ua %q", gotPath, gotQuery, gotMailto, gotUA)
	}
	if res.Provider != "crossref" || res.Total != 42 || len(res.Items) != 1 {
		t.Fatalf("result = %+v", res)
	}
	p := res.Items[0]
	if p.Key != "" || p.Title != "Attention Is All You Need" || p.Type != "inproceedings" || p.Year != "2017" {
		t.Fatalf("paper = %+v", p)
	}
	if p.DOI != "10.1000/xyz" || p.ContainerTitle != "NeurIPS" || p.PublisherPlace != "Red Hook, NY" || p.Pages != "5998-6008" || p.ISBN != "978-1-5108-0000-0" {
		t.Fatalf("paper fields = %+v (doi=%q container=%q place=%q pages=%q isbn=%q)", p, p.DOI, p.ContainerTitle, p.PublisherPlace, p.Pages, p.ISBN)
	}
	if p.Abstract != "We propose & study the Transformer." {
		t.Fatalf("abstract = %q", p.Abstract)
	}
	if len(p.Authors) != 2 || p.Authors[0].Family != "Vaswani" || p.Authors[0].Given != "Ashish" || p.Authors[1].Literal != "DeepMind Team" {
		t.Fatalf("authors = %+v", p.Authors)
	}
	if p.Source != "crossref" || p.ExternalID != "10.1000/xyz" || p.URL != "https://example.org/paper" {
		t.Fatalf("source fields = %+v", p)
	}
}

func TestSemanticScholarSearchMapping(t *testing.T) {
	var gotFields, gotKey string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotFields = r.URL.Query().Get("fields")
		gotKey = r.Header.Get("x-api-key")
		if r.URL.Path != "/paper/search" {
			t.Fatalf("path = %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{
		  "total": 7,
		  "data": [{
		    "paperId": "abc123",
		    "title": "Graph Neural Networks",
		    "abstract": "A survey.",
		    "year": 2021,
		    "authors": [{"name": "Min Lee"}, {"name": "张三"}],
		    "venue": "arXiv",
		    "journal": {"name": "Nature", "volume": "5", "pages": "10-20"},
		    "externalIds": {"DOI": "10.1/abc", "ArXiv": "2101.00001"},
		    "url": "https://www.semanticscholar.org/paper/abc123",
		    "publicationTypes": ["JournalArticle"]
		  }]
		}`))
	}))
	defer ts.Close()

	c := New(Options{SemanticScholarBaseURL: ts.URL, SemanticScholarAPIKey: "secret-key"})
	res, err := c.Search(context.Background(), "gnn", "semanticscholar", 5, 0)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if gotKey != "secret-key" || !strings.Contains(gotFields, "externalIds") {
		t.Fatalf("request key=%q fields=%q", gotKey, gotFields)
	}
	if res.Total != 7 || len(res.Items) != 1 || res.Items[0].Source != "semanticscholar" {
		t.Fatalf("result = %+v", res)
	}
	p := res.Items[0]
	if p.Title != "Graph Neural Networks" || p.Type != "article" || p.Year != "2021" || p.ContainerTitle != "Nature" || p.Volume != "5" || p.Pages != "10-20" {
		t.Fatalf("paper = %+v", p)
	}
	if p.DOI != "10.1/abc" || p.Note != "arXiv:2101.00001" || p.ExternalID != "abc123" {
		t.Fatalf("paper fields = %+v", p)
	}
	if len(p.Authors) != 2 || p.Authors[0].Family != "Lee" || p.Authors[0].Given != "Min" || p.Authors[1].Family != "张三" {
		t.Fatalf("authors = %+v", p.Authors)
	}
}

func TestSearchAllMergesDedupesAndWarns(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/works":
			_, _ = w.Write([]byte(`{"message":{"total-results":2,"items":[
			  {"DOI":"10.1/same","title":["Shared Paper"],"type":"journal-article","issued":{"date-parts":[[2020]]}},
			  {"DOI":"10.1/only-cross","title":["Only Crossref"],"type":"journal-article","issued":{"date-parts":[[2021]]}}
			]}}`))
		case r.URL.Path == "/paper/search":
			_, _ = w.Write([]byte(`{"total":2,"data":[
			  {"paperId":"s1","title":"Shared Paper","year":2020,"externalIds":{"DOI":"10.1/SAME"},"abstract":"S2 abstract"},
			  {"paperId":"s2","title":"Only S2","year":2022,"externalIds":{"DOI":"10.1/only-s2"}}
			]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	c := New(Options{CrossrefBaseURL: ts.URL, SemanticScholarBaseURL: ts.URL})
	res, err := c.Search(context.Background(), "paper", "all", 10, 0)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(res.Items) != 3 || res.Total != 4 || len(res.Warnings) != 0 {
		t.Fatalf("result = %+v", res)
	}
	// Interleaved by rank: cross[0], s2[0] merged, cross[1], s2[1].
	if res.Items[0].DOI != "10.1/same" || res.Items[0].Abstract != "S2 abstract" {
		t.Fatalf("merged item = %+v", res.Items[0])
	}
	if res.Items[1].DOI != "10.1/only-cross" || res.Items[2].DOI != "10.1/only-s2" {
		t.Fatalf("order = %+v", res.Items)
	}

	// Semantic Scholar failure → Crossref results + warning.
	ts2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/works" {
			_, _ = w.Write([]byte(`{"message":{"total-results":1,"items":[{"DOI":"10.1/a","title":["A"],"type":"journal-article"}]}}`))
			return
		}
		http.Error(w, "rate limited", http.StatusTooManyRequests)
	}))
	defer ts2.Close()
	c2 := New(Options{CrossrefBaseURL: ts2.URL, SemanticScholarBaseURL: ts2.URL})
	res2, err := c2.Search(context.Background(), "a", "all", 10, 0)
	if err != nil {
		t.Fatalf("Search with one failure: %v", err)
	}
	if len(res2.Items) != 1 || len(res2.Warnings) != 1 || !strings.Contains(res2.Warnings[0], "Semantic Scholar") {
		t.Fatalf("degraded result = %+v", res2)
	}
}

func TestLookupDOIFallbackAndErrors(t *testing.T) {
	s2Works := true
	crossWorks := false
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/works/10.1/fallback") {
			if !crossWorks {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte(`{"message":{"DOI":"10.1/fallback","title":["From Crossref"],"type":"journal-article"}}`))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/paper/DOI:10.1/fallback") {
			if !s2Works {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte(`{"paperId":"p1","title":"From S2","year":2022,"externalIds":{"DOI":"10.1/fallback"}}`))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/works/10.1/ratelimited") {
			http.Error(w, "limit", http.StatusTooManyRequests)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/paper/DOI:10.1/ratelimited") {
			http.Error(w, "limit", http.StatusTooManyRequests)
			return
		}
		http.NotFound(w, r)
	}))
	defer ts.Close()
	c := New(Options{CrossrefBaseURL: ts.URL, SemanticScholarBaseURL: ts.URL})

	p, err := c.LookupDOI(context.Background(), "10.1/fallback")
	if err != nil || p == nil || p.Title != "From S2" || p.Source != "semanticscholar" {
		t.Fatalf("fallback = %+v, %v", p, err)
	}
	// Crossref preferred when it succeeds.
	crossWorks = true
	p, err = c.LookupDOI(context.Background(), "10.1/fallback")
	if err != nil || p.Title != "From Crossref" || p.Source != "crossref" {
		t.Fatalf("crossref preferred = %+v, %v", p, err)
	}
	// Both 404 → ErrNotFound.
	s2Works = false
	crossWorks = false
	_, err = c.LookupDOI(context.Background(), "10.1/missing")
	if !errors.Is(err, providers.ErrNotFound) {
		t.Fatalf("missing err = %v, want ErrNotFound", err)
	}
	// Both rate limited → unavailable with Retryable error.
	_, err = c.LookupDOI(context.Background(), "10.1/ratelimited")
	var pe *providers.Error
	if !errors.As(err, &pe) || !pe.Retryable || pe.StatusCode != 429 {
		t.Fatalf("rate limited err = %v", err)
	}
}
