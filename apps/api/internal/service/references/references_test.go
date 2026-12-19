package references

import (
	"encoding/json"
	"strings"
	"testing"

	"deepwrite/api/internal/domain"
)

const sampleBibTeX = `% comment line
@string{jml = "Journal of ML"}

@article{smith2024,
  author = {Smith, John and Doe, Jane A.},
  title = {Attention {Is} All You Need},
  journal = jml,
  year = 2024,
  volume = {12},
  number = {3},
  pages = {1--10},
  doi = {10.1000/xyz},
  url = {https://example.com/paper}
}

@book{zhang2023,
  author = {张三 and 李四},
  title = "深度学习导论",
  publisher = {科学出版社},
  address = {北京},
  year = {2023},
  edition = {2},
  isbn = {978-7-03-000000-0}
}

@inproceedings{who2022,
  author = {{World Health Organization}},
  title = {Global Report},
  booktitle = {Proceedings of Global Health},
  pages = {45--60},
  year = {2022}
}

@misc{broken,
  author = {Nobody},
  year = {2021}
}
`

func TestParseBibTeX(t *testing.T) {
	refs, issues, err := Parse(sampleBibTeX, "auto")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(refs) != 3 {
		t.Fatalf("got %d refs, want 3: %+v", len(refs), refs)
	}
	if len(issues) != 1 || issues[0].Key != "broken" {
		t.Fatalf("unexpected issues: %+v", issues)
	}
	a := refs[0]
	if a.Key != "smith2024" || a.Type != domain.ReferenceTypeArticle || a.Title != "Attention Is All You Need" {
		t.Fatalf("unexpected article: %+v", a)
	}
	if len(a.Authors) != 2 || a.Authors[0].Family != "Smith" || a.Authors[0].Given != "John" || a.Authors[1].Family != "Doe" {
		t.Fatalf("unexpected authors: %+v", a.Authors)
	}
	if a.ContainerTitle != "Journal of ML" || a.Year != "2024" || a.Volume != "12" || a.Issue != "3" || a.Pages != "1--10" || a.DOI != "10.1000/xyz" {
		t.Fatalf("unexpected article fields: %+v", a)
	}
	b := refs[1]
	if b.Type != domain.ReferenceTypeBook || b.Publisher != "科学出版社" || b.PublisherPlace != "北京" || len(b.Authors) != 2 || b.Authors[0].Family != "张三" {
		t.Fatalf("unexpected book: %+v", b)
	}
	c := refs[2]
	if c.Type != domain.ReferenceTypeInProceedings || len(c.Authors) != 1 || c.Authors[0].Literal != "World Health Organization" || c.ContainerTitle != "Proceedings of Global Health" {
		t.Fatalf("unexpected inproceedings: %+v", c)
	}
}

func TestParseCSLJSON(t *testing.T) {
	raw := `[
	  {"id":"lee2021","type":"article-journal","title":"Graph Nets","author":[{"family":"Lee","given":"Min"}],"issued":{"date-parts":[[2021,5]]},"container-title":"Nature","volume":"5","issue":"2","page":"10-20","DOI":"10.1/abc"},
	  {"id":"org2020","type":"report","title":"Guideline","author":[{"literal":"WHO"}],"issued":{"literal":"2020a"},"publisher":"WHO Press"},
	  {"type":"book","title":"No Key"}
	]`
	refs, issues, err := Parse(raw, "csljson")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(refs) != 2 || len(issues) != 1 {
		t.Fatalf("got %d refs / %d issues: %+v %+v", len(refs), len(issues), refs, issues)
	}
	if refs[0].Key != "lee2021" || refs[0].Type != domain.ReferenceTypeArticle || refs[0].Year != "2021" || refs[0].ContainerTitle != "Nature" || refs[0].Issue != "2" {
		t.Fatalf("unexpected ref: %+v", refs[0])
	}
	if refs[1].Year != "2020a" || refs[1].Authors[0].Literal != "WHO" || refs[1].Institution != "WHO Press" {
		t.Fatalf("unexpected report: %+v", refs[1])
	}
}

func TestExportRoundTrip(t *testing.T) {
	refs, _, err := Parse(sampleBibTeX, "bibtex")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	bib := ExportBibTeX(refs)
	for _, want := range []string{"@article{smith2024,", "journal = {Journal of ML}", "author = {Smith, John and Doe, Jane A.}", "@book{zhang2023,", "@inproceedings{who2022,"} {
		if !strings.Contains(bib, want) {
			t.Fatalf("BibTeX export missing %q:\n%s", want, bib)
		}
	}
	reparsed, issues, err := Parse(bib, "bibtex")
	if err != nil || len(issues) != 0 || len(reparsed) != len(refs) {
		t.Fatalf("round-trip failed: refs=%d issues=%+v err=%v", len(reparsed), issues, err)
	}
	raw, err := ExportCSLJSON(refs)
	if err != nil {
		t.Fatalf("ExportCSLJSON: %v", err)
	}
	var items []map[string]any
	if err := json.Unmarshal(raw, &items); err != nil || len(items) != 3 {
		t.Fatalf("invalid CSL JSON (%v): %s", err, raw)
	}
	cslRefs, cslIssues, err := Parse(string(raw), "csljson")
	if err != nil || len(cslIssues) != 0 || len(cslRefs) != 3 {
		t.Fatalf("CSL round-trip failed: refs=%d issues=%+v err=%v", len(cslRefs), cslIssues, err)
	}
}

func TestParseInvalidFormat(t *testing.T) {
	if _, _, err := Parse("x", "ris"); err == nil {
		t.Fatalf("expected unsupported format error")
	}
	if _, _, err := ParseCSLJSON("{not json"); err == nil {
		t.Fatalf("expected invalid JSON error")
	}
}
