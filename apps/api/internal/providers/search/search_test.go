package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"deepwrite/api/internal/providers"
)

// buildPDFBytes builds a tiny single-page PDF with a Helvetica text run.
func buildPDFBytes(text string) []byte {
	var buf strings.Builder
	offsets := make([]int, 6)
	buf.WriteString("%PDF-1.4\n")
	writeObj := func(n int, body string) {
		offsets[n] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", n, body)
	}
	writeObj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	writeObj(2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	writeObj(3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>")
	stream := "BT /F1 12 Tf 72 720 Td (" + text + ") Tj ET"
	writeObj(4, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream))
	writeObj(5, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	xref := buf.Len()
	buf.WriteString("xref\n0 6\n0000000000 65535 f \n")
	for i := 1; i <= 5; i++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xref)
	return []byte(buf.String())
}

func TestIsPublicIP(t *testing.T) {
	public := []string{
		"8.8.8.8", "1.1.1.1", "93.184.216.34", "203.0.114.1", "172.32.0.1",
		"2606:4700:4700::1111", "2001:4860:4860::8888", "::ffff:8.8.8.8",
		"2002:0808:0808::1", // 6to4 embedding public 8.8.8.8
	}
	for _, s := range public {
		ip := netip.MustParseAddr(s)
		if !IsPublicIP(ip) {
			t.Errorf("IsPublicIP(%s) = false, want true", s)
		}
	}
	blocked := []string{
		"127.0.0.1", "127.1.2.3", "10.0.0.1", "10.255.255.255", "172.16.0.1", "172.31.255.255",
		"192.168.0.1", "192.168.255.255", "169.254.169.254", "169.254.0.1",
		"100.64.0.1", "100.100.100.200", "100.127.255.255",
		"0.0.0.0", "0.1.2.3", "224.0.0.1", "239.255.255.255", "240.0.0.1", "255.255.255.255",
		"192.0.2.1", "198.51.100.1", "203.0.113.1", "198.18.0.1", "192.88.99.1",
		"::1", "::", "fe80::1", "fc00::1", "fd12:3456::1", "ff02::1", "fec0::1",
		"::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:169.254.169.254", "::ffff:100.64.0.1",
		"2001:db8::1", "64:ff9b::7f00:1", "64:ff9b::a00:1", "2002:7f00:0001::1", "2002:0a00:0001::1",
		"100::1", "2001::1",
	}
	for _, s := range blocked {
		ip := netip.MustParseAddr(s)
		if IsPublicIP(ip) {
			t.Errorf("IsPublicIP(%s) = true, want false", s)
		}
	}
	if IsPublicIP(netip.Addr{}) {
		t.Errorf("invalid addr must be blocked")
	}
}

// lookupTable builds a fake resolver for tests.
func lookupTable(table map[string][]string, calls *int) func(ctx context.Context, host string) ([]netip.Addr, error) {
	return func(ctx context.Context, host string) ([]netip.Addr, error) {
		if calls != nil {
			*calls++
		}
		ips, ok := table[host]
		if !ok {
			return nil, fmt.Errorf("no such host %q", host)
		}
		out := make([]netip.Addr, 0, len(ips))
		for _, s := range ips {
			out = append(out, netip.MustParseAddr(s))
		}
		return out, nil
	}
}

func TestFetchBlocksUnsafeURLs(t *testing.T) {
	calls := 0
	f := NewFetcher(FetcherOptions{
		Timeout: 2 * time.Second,
		LookupIP: lookupTable(map[string][]string{
			"internal.example": {"10.0.0.5"},
			"meta.example":     {"169.254.169.254"},
			"mixed.example":    {"10.0.0.5", "93.184.216.34"},
			"public.example":   {"93.184.216.34"},
		}, &calls),
	})
	blocked := []string{
		"http://127.0.0.1/",
		"http://127.0.0.1:8080/admin",
		"http://10.0.0.1/",
		"http://172.16.5.5/",
		"http://192.168.1.10/",
		"http://169.254.169.254/latest/meta-data/",
		"http://100.100.100.200/latest/meta-data/",
		"http://100.64.0.1/",
		"http://0.0.0.0/",
		"http://[::1]/",
		"http://[::ffff:127.0.0.1]/",
		"http://[fe80::1]/",
		"http://localhost/",
		"http://localhost:3000/",
		"http://api.localhost/",
		"http://service.internal/",
		"http://printer.local/",
		"http://metadata.google.internal/computeMetadata/v1/",
		"file:///etc/passwd",
		"ftp://example.com/file",
		"gopher://example.com/",
		"javascript:alert(1)",
		"http://user:password@example.com/",
		"http://internal.example/",
		"http://meta.example/",
		"://not-a-url",
		"not a url",
	}
	for _, raw := range blocked {
		page, err := f.Fetch(context.Background(), raw)
		if err == nil {
			t.Errorf("Fetch(%q) unexpectedly succeeded: %+v", raw, page)
			continue
		}
		if !errors.Is(err, ErrBlockedURL) {
			t.Errorf("Fetch(%q) error = %v, want ErrBlockedURL", raw, err)
		}
	}
	// Only the two hostname-based cases (internal.example, meta.example) need
	// the resolver; IP literals and localhost-style names are rejected before
	// any DNS lookup, and nothing was ever dialed.
	if calls != 2 {
		t.Errorf("resolver called %d times, want 2 (hostname cases only)", calls)
	}
}

func TestValidateURLHostnameResolution(t *testing.T) {
	f := NewFetcher(FetcherOptions{
		LookupIP: lookupTable(map[string][]string{
			"internal.example":  {"10.0.0.5"},
			"mixed.example":     {"10.0.0.5", "93.184.216.34"},
			"public.example":    {"93.184.216.34"},
			"v6private.example": {"fd00::1"},
		}, nil),
	})
	ctx := context.Background()
	// A hostname resolving only to private addresses is blocked.
	req := httptest.NewRequest(http.MethodGet, "http://internal.example/x", nil)
	if err := f.validateURL(ctx, req.URL); !errors.Is(err, ErrBlockedURL) {
		t.Errorf("private-resolving host: %v, want ErrBlockedURL", err)
	}
	req = httptest.NewRequest(http.MethodGet, "http://v6private.example/x", nil)
	if err := f.validateURL(ctx, req.URL); !errors.Is(err, ErrBlockedURL) {
		t.Errorf("private v6-resolving host: %v, want ErrBlockedURL", err)
	}
	// At least one public address is required and sufficient.
	req = httptest.NewRequest(http.MethodGet, "http://mixed.example/x", nil)
	if err := f.validateURL(ctx, req.URL); err != nil {
		t.Errorf("mixed host should pass validation: %v", err)
	}
	req = httptest.NewRequest(http.MethodGet, "https://public.example/x", nil)
	if err := f.validateURL(ctx, req.URL); err != nil {
		t.Errorf("public host should pass validation: %v", err)
	}
	// Unresolvable host is a fetch failure, not an SSRF block.
	req = httptest.NewRequest(http.MethodGet, "http://nxdomain.example/x", nil)
	if err := f.validateURL(ctx, req.URL); !errors.Is(err, ErrFetchFailed) || errors.Is(err, ErrBlockedURL) {
		t.Errorf("unresolvable host: %v, want ErrFetchFailed (not blocked)", err)
	}
}

func TestRedirectValidation(t *testing.T) {
	f := NewFetcher(FetcherOptions{
		LookupIP: lookupTable(map[string][]string{"public.example": {"93.184.216.34"}}, nil),
	})
	check := f.client.CheckRedirect
	if check == nil {
		t.Fatalf("CheckRedirect is not configured")
	}
	// Redirect to a private/metadata host is refused.
	for _, target := range []string{"http://127.0.0.1/", "http://169.254.169.254/latest/meta-data/", "http://10.0.0.1/", "file:///etc/passwd", "http://internal.invalid/"} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		via := []*http.Request{httptest.NewRequest(http.MethodGet, "https://public.example/", nil)}
		if err := check(req, via); err == nil {
			t.Errorf("redirect to %q should be refused", target)
		}
	}
	// Too many redirects (more than 3).
	req := httptest.NewRequest(http.MethodGet, "https://public.example/ok", nil)
	via := make([]*http.Request, 4)
	for i := range via {
		via[i] = httptest.NewRequest(http.MethodGet, "https://public.example/prev", nil)
	}
	if err := check(req, via); !errors.Is(err, ErrTooManyRedirects) {
		t.Errorf("4-hop redirect: %v, want ErrTooManyRedirects", err)
	}
	// A public redirect within the budget is allowed.
	via = via[:3]
	if err := check(req, via); err != nil {
		t.Errorf("public redirect within budget: %v", err)
	}
}

func testResponse(t *testing.T, target, contentType string) *http.Response {
	t.Helper()
	return &http.Response{
		Header:  http.Header{"Content-Type": []string{contentType}},
		Request: httptest.NewRequest(http.MethodGet, target, nil),
	}
}

func TestExtractPageHTML(t *testing.T) {
	body := `<!doctype html><html><head><title>页面标题</title><meta name="description" content="页面描述"><script>evil()</script></head><body><nav>导航</nav><article><h1>页面标题</h1><p>这是正文内容，用于测试抽取。</p></article><footer>页脚</footer></body></html>`
	page, err := extractPage(testResponse(t, "https://example.com/a/b?x=1", "text/html; charset=utf-8"), []byte(body))
	if err != nil {
		t.Fatalf("extractPage: %v", err)
	}
	if page.Title != "页面标题" || page.Text == "" || strings.Contains(page.Text, "evil()") || strings.Contains(page.Text, "导航") || strings.Contains(page.Text, "页脚") {
		t.Fatalf("unexpected page: %+v", page)
	}
	if page.Metadata["description"] != "页面描述" {
		t.Fatalf("description metadata = %v", page.Metadata)
	}
	if page.URL != "https://example.com/a/b?x=1" || page.ContentType != "text/html" {
		t.Fatalf("url/content type = %q/%q", page.URL, page.ContentType)
	}
	// No title: the hostname is used instead of failing.
	page, err = extractPage(testResponse(t, "https://no-title.example/x", "text/html"), []byte(`<html><body><p>无标题正文</p></body></html>`))
	if err != nil {
		t.Fatalf("extractPage(no title): %v", err)
	}
	if page.Title != "no-title.example" || !strings.Contains(page.Text, "无标题正文") {
		t.Fatalf("title fallback page: %+v", page)
	}
}

func TestExtractPageContentTypes(t *testing.T) {
	// Plain text (UTF-8).
	page, err := extractPage(testResponse(t, "https://example.com/readme", "text/plain; charset=utf-8"), []byte("纯文本内容\n第二行"))
	if err != nil || page.ContentType != "text/plain" || !strings.Contains(page.Text, "纯文本内容") {
		t.Errorf("plain text page = %+v, %v", page, err)
	}
	// Markdown is treated as text.
	if page, err := extractPage(testResponse(t, "https://example.com/a.md", "text/markdown"), []byte("# 标题\n\n正文")); err != nil || !strings.Contains(page.Text, "正文") {
		t.Errorf("markdown page = %+v, %v", page, err)
	}
	// Octet-stream with HTML bytes is sniffed.
	page, err = extractPage(testResponse(t, "https://example.com/sniff", "application/octet-stream"), []byte(`<!doctype html><html><head><title>嗅探标题</title></head><body><p>嗅探正文</p></body></html>`))
	if err != nil || page.ContentType != "text/html" || page.Title != "嗅探标题" || !strings.Contains(page.Text, "嗅探正文") {
		t.Errorf("sniffed html page = %+v, %v", page, err)
	}
	// PDF content type.
	pdfPage, err := extractPage(testResponse(t, "https://example.com/doc.pdf", "application/pdf"), buildPDFBytes("PDF Text Sample"))
	if err != nil || pdfPage.ContentType != "application/pdf" || !strings.Contains(pdfPage.Text, "PDF Text Sample") {
		t.Errorf("pdf page = %+v, %v", pdfPage, err)
	}
	// Unsupported binary type.
	if _, err := extractPage(testResponse(t, "https://example.com/img.png", "image/png"), []byte{0x89, 0x50, 0x4e, 0x47}); !errors.Is(err, ErrUnsupportedContent) {
		t.Errorf("image/png error = %v, want ErrUnsupportedContent", err)
	}
	// Octet-stream with binary bytes -> unsupported.
	if _, err := extractPage(testResponse(t, "https://example.com/blob", "application/octet-stream"), []byte{0x00, 0x01, 0x02, 0x03, 0xff}); !errors.Is(err, ErrUnsupportedContent) {
		t.Errorf("binary octet-stream error = %v, want ErrUnsupportedContent", err)
	}
}

func TestMockSearchAndFetch(t *testing.T) {
	m := NewMock(nil)
	if m.Name() != "mock" {
		t.Fatalf("name = %q", m.Name())
	}
	res1, err := m.Search(context.Background(), "人工智能 教育", 5)
	if err != nil {
		t.Fatalf("mock search: %v", err)
	}
	res2, _ := m.Search(context.Background(), "人工智能 教育", 5)
	if len(res1) != 5 || len(res2) != 5 {
		t.Fatalf("expected 5 results, got %d/%d", len(res1), len(res2))
	}
	for i := range res1 {
		if !strings.Contains(res1[i].Title, "演示") {
			t.Errorf("mock result title must be labelled 演示: %q", res1[i].Title)
		}
		if !strings.HasPrefix(res1[i].URL, "https://example.com/") || res1[i].Snippet == "" {
			t.Errorf("unexpected mock result: %+v", res1[i])
		}
		if res1[i] != res2[i] {
			t.Errorf("mock search is not deterministic at index %d", i)
		}
	}
	if got, _ := m.Search(context.Background(), "x", 2); len(got) != 2 {
		t.Errorf("limit not honored: %d", len(got))
	}
	// Mock Fetch still uses the safe fetcher: loopback is blocked, and the
	// error chain preserves the sentinel.
	if _, err := m.Fetch(context.Background(), "http://127.0.0.1/"); !errors.Is(err, ErrBlockedURL) {
		t.Errorf("mock fetch loopback error = %v, want ErrBlockedURL", err)
	}
}

func TestSearxngSearch(t *testing.T) {
	var gotPath, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{
				{"title": "结果一", "url": "https://a.example/1", "content": "摘要一", "engine": "test", "publishedDate": "2026-01-01"},
				{"title": "无链接", "url": "", "content": "跳过"},
				{"title": "非法协议", "url": "javascript:alert(1)", "content": "跳过"},
				{"title": "结果二", "url": "https://b.example/2", "snippet": "摘要二"},
			},
		})
	}))
	defer srv.Close()
	s := NewSearxng(SearxngOptions{BaseURL: srv.URL, Timeout: 3 * time.Second})
	res, err := s.Search(context.Background(), "人工智能 教育", 5)
	if err != nil {
		t.Fatalf("searxng search: %v", err)
	}
	if gotPath != "/search" || !strings.Contains(gotQuery, "format=json") || !strings.Contains(gotQuery, "q=") {
		t.Fatalf("unexpected request path/query: %s?%s", gotPath, gotQuery)
	}
	if len(res) != 2 || res[0].Title != "结果一" || res[0].URL != "https://a.example/1" || res[0].Snippet != "摘要一" || res[0].Source != "searxng" || res[0].PublishedAt != "2026-01-01" {
		t.Fatalf("unexpected searxng results: %+v", res)
	}
	if res[1].Snippet != "摘要二" {
		t.Fatalf("snippet fallback failed: %+v", res[1])
	}
	// Limit.
	if got, _ := s.Search(context.Background(), "q", 1); len(got) != 1 {
		t.Errorf("searxng limit not honored: %d", len(got))
	}
	if s.Name() != "searxng" {
		t.Errorf("name = %q", s.Name())
	}
}

func TestSearxngAndSerperErrors(t *testing.T) {
	// Upstream 503 -> retryable provider error.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "2")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("upstream overloaded"))
	}))
	defer srv.Close()
	s := NewSearxng(SearxngOptions{BaseURL: srv.URL, Timeout: 3 * time.Second})
	_, err := s.Search(context.Background(), "q", 3)
	var pe *providers.Error
	if !errors.As(err, &pe) {
		t.Fatalf("searxng 503 error = %v, want *providers.Error", err)
	}
	if !pe.Retryable || pe.StatusCode != 503 || pe.RetryAfter != 2*time.Second {
		t.Fatalf("unexpected provider error: %+v", pe)
	}

	// Serper: verifies method, headers and body; 401 is non-retryable.
	var gotKey, gotAuth string
	var gotBody map[string]any
	serperSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("X-API-KEY")
		gotAuth = r.Header.Get("Content-Type")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		if gotKey != "secret-key" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"invalid key"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"organic": []map[string]any{
				{"title": "Serper 结果", "link": "https://c.example/3", "snippet": "Serper 摘要", "date": "2026-02-02"},
				{"title": "Bad", "link": "ftp://c.example/x", "snippet": "skip"},
			},
		})
	}))
	defer serperSrv.Close()
	good := NewSerper(SerperOptions{APIKey: "secret-key", Endpoint: serperSrv.URL, Timeout: 3 * time.Second})
	res, err := good.Search(context.Background(), "研究问题", 5)
	if err != nil {
		t.Fatalf("serper search: %v", err)
	}
	if gotKey != "secret-key" || gotAuth != "application/json" {
		t.Fatalf("serper headers: key=%q content-type=%q", gotKey, gotAuth)
	}
	if gotBody["q"] != "研究问题" || gotBody["num"] != float64(5) {
		t.Fatalf("serper body = %+v", gotBody)
	}
	if len(res) != 1 || res[0].Title != "Serper 结果" || res[0].URL != "https://c.example/3" || res[0].Snippet != "Serper 摘要" || res[0].Source != "serper" || res[0].PublishedAt != "2026-02-02" {
		t.Fatalf("unexpected serper results: %+v", res)
	}
	badKey := NewSerper(SerperOptions{APIKey: "wrong", Endpoint: serperSrv.URL, Timeout: 3 * time.Second})
	_, err = badKey.Search(context.Background(), "q", 5)
	if !errors.As(err, &pe) || pe.StatusCode != 401 || pe.Retryable {
		t.Fatalf("serper 401 error = %v, want non-retryable 401", err)
	}
	// Missing key is rejected before any network call.
	noKey := NewSerper(SerperOptions{Endpoint: serperSrv.URL})
	if _, err := noKey.Search(context.Background(), "q", 1); err == nil {
		t.Fatalf("serper without key should fail")
	}
}

func TestWrapFetchError(t *testing.T) {
	base := fmt.Errorf("%w: address 10.0.0.1 is not public", ErrBlockedURL)
	err := WrapFetchError("searxng", base)
	var pe *providers.Error
	if !errors.As(err, &pe) || pe.Provider != "searxng" || pe.Retryable {
		t.Fatalf("wrapped blocked error = %+v", pe)
	}
	if !errors.Is(err, ErrBlockedURL) {
		t.Fatalf("sentinel lost through wrapping")
	}
	retryable := WrapFetchError("serper", fmt.Errorf("%w: dial failed", ErrFetchFailed))
	if !errors.As(retryable, &pe) || !pe.Retryable {
		t.Fatalf("fetch failure should be retryable: %+v", pe)
	}
	if WrapFetchError("x", nil) != nil {
		t.Fatalf("nil error must stay nil")
	}
}
