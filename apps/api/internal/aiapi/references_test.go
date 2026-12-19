package aiapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/httpapi"
	"deepwrite/api/internal/providers"
)

func validReferenceBody(key string) map[string]any {
	return map[string]any{
		"key":             key,
		"type":            "article",
		"title":           "Attention Is All You Need",
		"authors":         []map[string]any{{"family": "Vaswani", "given": "Ashish"}},
		"year":            "2017",
		"container_title": "NeurIPS",
		"volume":          "30",
		"pages":           "5998--6008",
		"doi":             "10.5555/3295222",
	}
}

func TestReferenceCRUDValidationAndIsolation(t *testing.T) {
	env := newTestEnv(t)

	// Create.
	w := env.request(http.MethodPost, "/api/v1/references", validReferenceBody("vaswani2017"))
	env.expectStatus(w, http.StatusCreated)
	var ref domain.Reference
	env.data(w, &ref)
	if ref.ID == "" || ref.SpaceID != env.space.ID || ref.Key != "vaswani2017" || ref.CreatedBy != env.user.ID {
		t.Fatalf("unexpected created reference: %+v", ref)
	}
	if len(ref.Authors) != 1 || ref.Authors[0].Family != "Vaswani" || ref.Editors == nil {
		t.Fatalf("unexpected authors/editors: %+v", ref)
	}

	// Duplicate key (case-insensitive) conflicts.
	w = env.request(http.MethodPost, "/api/v1/references", validReferenceBody("Vaswani2017"))
	env.expectStatus(w, http.StatusConflict)
	if code, _ := env.errorBody(w); code != "reference_key_exists" {
		t.Fatalf("conflict code = %q", code)
	}

	// Validation.
	cases := []struct {
		name string
		body map[string]any
	}{
		{"bad key", map[string]any{"key": "bad key", "title": "T"}},
		{"key braces", map[string]any{"key": "a{b}", "title": "T"}},
		{"missing title", map[string]any{"key": "notitle"}},
		{"bad type", map[string]any{"key": "badtype", "type": "video", "title": "T"}},
		{"author too long", map[string]any{"key": "longauthor", "title": "T", "authors": []map[string]any{{"family": strings.Repeat("a", 201)}}}},
	}
	for _, tc := range cases {
		w = env.request(http.MethodPost, "/api/v1/references", tc.body)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400; body=%s", tc.name, w.Code, w.Body.String())
		}
	}

	// List/filter/pagination.
	second := validReferenceBody("zhang2023")
	second["type"] = "book"
	second["title"] = "深度学习导论"
	second["authors"] = []map[string]any{{"family": "张三"}, {"family": "李四"}}
	second["container_title"] = ""
	env.expectStatus(env.request(http.MethodPost, "/api/v1/references", second), http.StatusCreated)

	w = env.request(http.MethodGet, "/api/v1/references?q=vaswani", nil)
	env.expectStatus(w, http.StatusOK)
	var list struct {
		Items  []domain.Reference `json:"items"`
		Total  int                `json:"total"`
		Limit  int                `json:"limit"`
		Offset int                `json:"offset"`
	}
	env.data(w, &list)
	if list.Total != 1 || len(list.Items) != 1 || list.Items[0].Key != "vaswani2017" {
		t.Fatalf("search list = %+v", list)
	}
	w = env.request(http.MethodGet, "/api/v1/references?limit=1&offset=1", nil)
	env.expectStatus(w, http.StatusOK)
	env.data(w, &list)
	if list.Total != 2 || len(list.Items) != 1 || list.Limit != 1 || list.Offset != 1 {
		t.Fatalf("paged list = %+v", list)
	}

	// Get + cross-space isolation.
	w = env.request(http.MethodGet, "/api/v1/references/"+ref.ID, nil)
	env.expectStatus(w, http.StatusOK)
	now := time.Now().UTC()
	otherUser := &domain.User{ID: uuid.NewString(), Email: "other-ref@example.com", Name: "Other", CreatedAt: now}
	otherSpace := &domain.Space{ID: uuid.NewString(), Name: "其他空间", Kind: domain.SpaceKindPersonal, Plan: domain.PlanFree, CreatedBy: otherUser.ID, CreatedAt: now}
	if err := env.store.CreateUserWithSpace(context.Background(), otherUser, otherSpace, &domain.Membership{SpaceID: otherSpace.ID, UserID: otherUser.ID, Role: domain.RoleOwner, CreatedAt: now}); err != nil {
		t.Fatalf("create other space: %v", err)
	}
	otherAuth := httpapi.AuthInfo{UserID: otherUser.ID, Email: otherUser.Email, SpaceID: otherSpace.ID, Role: domain.RoleOwner, SessionID: "sess_other"}
	env.expectStatus(env.requestAs(otherAuth, http.MethodGet, "/api/v1/references/"+ref.ID, nil), http.StatusNotFound)
	env.expectStatus(env.requestAs(otherAuth, http.MethodDelete, "/api/v1/references/"+ref.ID, nil), http.StatusNotFound)
	w = env.requestAs(otherAuth, http.MethodGet, "/api/v1/references", nil)
	env.expectStatus(w, http.StatusOK)
	env.data(w, &list)
	if list.Total != 0 || len(list.Items) != 0 {
		t.Fatalf("other space list = %+v", list)
	}
	// Same key in another space is independent.
	env.expectStatus(env.requestAs(otherAuth, http.MethodPost, "/api/v1/references", validReferenceBody("vaswani2017")), http.StatusCreated)

	// Partial update preserves omitted fields.
	w = env.request(http.MethodPatch, "/api/v1/references/"+ref.ID, map[string]any{"title": "Attention Is All You Need (Updated)", "year": "2018"})
	env.expectStatus(w, http.StatusOK)
	var updated domain.Reference
	env.data(w, &updated)
	if updated.Title != "Attention Is All You Need (Updated)" || updated.Year != "2018" || updated.ContainerTitle != "NeurIPS" || len(updated.Authors) != 1 {
		t.Fatalf("patch result = %+v", updated)
	}
	// Patch key conflict.
	w = env.request(http.MethodPatch, "/api/v1/references/"+ref.ID, map[string]any{"key": "zhang2023"})
	env.expectStatus(w, http.StatusConflict)
	// Invalid patch leaves stored reference unchanged.
	w = env.request(http.MethodPatch, "/api/v1/references/"+ref.ID, map[string]any{"title": "  "})
	env.expectStatus(w, http.StatusBadRequest)
	var after domain.Reference
	env.data(env.request(http.MethodGet, "/api/v1/references/"+ref.ID, nil), &after)
	if after.Title != updated.Title {
		t.Fatalf("failed patch mutated reference: %+v", after)
	}

	// Delete then not found.
	env.expectStatus(env.request(http.MethodDelete, "/api/v1/references/"+ref.ID, nil), http.StatusNoContent)
	env.expectStatus(env.request(http.MethodGet, "/api/v1/references/"+ref.ID, nil), http.StatusNotFound)
	env.expectStatus(env.request(http.MethodDelete, "/api/v1/references/"+ref.ID, nil), http.StatusNotFound)
}

func TestReferenceImportAndExport(t *testing.T) {
	env := newTestEnv(t)
	bib := `@article{smith2024,
  author = {Smith, John},
  title = {First Title},
  journal = {Journal of Tests},
  year = {2024}
}
@book{lee2023,
  author = {Lee, Min},
  title = {A Book},
  publisher = {Press},
  year = {2023}
}
`
	w := env.request(http.MethodPost, "/api/v1/references/import", map[string]any{"format": "auto", "content": bib})
	env.expectStatus(w, http.StatusOK)
	var result importResult
	env.data(w, &result)
	if result.Created != 2 || result.Updated != 0 || result.Skipped != 0 || len(result.Errors) != 0 {
		t.Fatalf("first import = %+v", result)
	}

	// Re-import updates by key (case-insensitive) and adds new entries.
	bib2 := `@article{SMITH2024,
  author = {Smith, John},
  title = {Updated Title},
  journal = {Journal of Tests},
  year = {2025}
}
@misc{new2022, title = {New Entry}, year = {2022}}
@misc{notitle, year = {2020}}
`
	w = env.request(http.MethodPost, "/api/v1/references/import", map[string]any{"content": bib2})
	env.expectStatus(w, http.StatusOK)
	env.data(w, &result)
	if result.Created != 1 || result.Updated != 1 || result.Skipped != 1 || len(result.Errors) != 1 {
		t.Fatalf("second import = %+v", result)
	}

	// CSL-JSON import.
	csl := `[{"id":"csl2021","type":"paper-conference","title":"CSL Paper","author":[{"family":"Wang","given":"Li"}],"issued":{"date-parts":[[2021]]},"container-title":"Proceedings"}]`
	w = env.request(http.MethodPost, "/api/v1/references/import", map[string]any{"content": csl, "format": "csljson"})
	env.expectStatus(w, http.StatusOK)
	env.data(w, &result)
	if result.Created != 1 || result.Updated != 0 {
		t.Fatalf("csl import = %+v", result)
	}

	// Verify updated title and total 4.
	w = env.request(http.MethodGet, "/api/v1/references?limit=100", nil)
	env.expectStatus(w, http.StatusOK)
	var list struct {
		Items []domain.Reference `json:"items"`
		Total int                `json:"total"`
	}
	env.data(w, &list)
	if list.Total != 4 {
		t.Fatalf("total after imports = %d, want 4", list.Total)
	}
	foundUpdated := false
	for _, r := range list.Items {
		if r.Key == "smith2024" && r.Title == "Updated Title" && r.Year == "2025" {
			foundUpdated = true
		}
	}
	if !foundUpdated {
		t.Fatalf("updated reference not found in %+v", list.Items)
	}

	// Invalid imports.
	env.expectStatus(env.request(http.MethodPost, "/api/v1/references/import", map[string]any{"content": "   "}), http.StatusBadRequest)
	env.expectStatus(env.request(http.MethodPost, "/api/v1/references/import", map[string]any{"content": "@article{onlykey}"}), http.StatusBadRequest)
	env.expectStatus(env.request(http.MethodPost, "/api/v1/references/import", map[string]any{"content": csl, "format": "ris"}), http.StatusBadRequest)

	// Export BibTeX.
	w = env.request(http.MethodGet, "/api/v1/references/export?format=bibtex", nil)
	env.expectStatus(w, http.StatusOK)
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/x-bibtex") {
		t.Fatalf("bibtex content-type = %q", ct)
	}
	if cd := w.Header().Get("Content-Disposition"); !strings.Contains(cd, ".bib") {
		t.Fatalf("bibtex content-disposition = %q", cd)
	}
	bibOut := w.Body.String()
	for _, want := range []string{"@article{smith2024,", "title = {Updated Title}", "@inproceedings{csl2021,", "booktitle = {Proceedings}"} {
		if !strings.Contains(bibOut, want) {
			t.Fatalf("bibtex export missing %q:\n%s", want, bibOut)
		}
	}
	// Export CSL-JSON.
	w = env.request(http.MethodGet, "/api/v1/references/export?format=csljson", nil)
	env.expectStatus(w, http.StatusOK)
	var exported []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &exported); err != nil || len(exported) != 4 {
		t.Fatalf("csl export invalid (%v): %s", err, w.Body.String())
	}
	env.expectStatus(env.request(http.MethodGet, "/api/v1/references/export?format=ris", nil), http.StatusBadRequest)
}

type captureLLM struct {
	req providers.ChatRequest
}

func (c *captureLLM) Name() string  { return "mock" }
func (c *captureLLM) Model() string { return "deepwrite-mock" }
func (c *captureLLM) Complete(ctx context.Context, req providers.ChatRequest) (*providers.ChatResult, error) {
	c.req = req
	return &providers.ChatResult{Text: "正文 \\cite{vaswani2017}", Usage: providers.Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15}, FinishReason: "stop", Provider: "mock", Model: "deepwrite-mock"}, nil
}
func (c *captureLLM) Stream(ctx context.Context, req providers.ChatRequest, onDelta providers.StreamHandler) (*providers.ChatResult, error) {
	c.req = req
	if err := onDelta("正文 \\cite{vaswani2017}"); err != nil {
		return nil, err
	}
	return &providers.ChatResult{Usage: providers.Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15}, FinishReason: "stop", Provider: "mock", Model: "deepwrite-mock"}, nil
}

func TestComposePromptIncludesReferenceLibrary(t *testing.T) {
	env := newTestEnv(t)
	env.expectStatus(env.request(http.MethodPost, "/api/v1/references", validReferenceBody("vaswani2017")), http.StatusCreated)
	capture := &captureLLM{}
	env.mod.llm = capture
	w := env.request(http.MethodPost, "/api/v1/ai/compose", map[string]any{
		"action":      "custom",
		"instruction": "写一段关于 Transformer 的文字",
	})
	env.expectStatus(w, http.StatusOK)
	if len(capture.req.Messages) < 2 {
		t.Fatalf("captured messages = %+v", capture.req.Messages)
	}
	system := capture.req.Messages[0].Content
	user := capture.req.Messages[1].Content
	if !strings.Contains(system, `\cite{`) {
		t.Fatalf("system prompt missing cite rule: %s", system)
	}
	if !strings.Contains(user, "【可引用文献库】") || !strings.Contains(user, "vaswani2017") || !strings.Contains(user, "Attention Is All You Need") {
		t.Fatalf("user prompt missing reference hint: %s", user)
	}
}
