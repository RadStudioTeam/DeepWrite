package extract

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestWordCount(t *testing.T) {
	cases := []struct {
		in   string
		want int
	}{
		{"", 0},
		{"Hello world", 2},
		{"你好，世界！", 4},
		{"机器学习是AI的重要分支", 11},       // 10 Han + 1 for "AI"
		{"DeepWrite 2026 论文写作", 6}, // DeepWrite, 2026, 论文写作(4)
		{"# 标题\n\n正文。", 4},
		{"hello-world foo_bar", 4},
	}
	for _, tc := range cases {
		if got := WordCount(tc.in); got != tc.want {
			t.Errorf("WordCount(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestExcerptAndStripMarkdown(t *testing.T) {
	md := "# 标题\n\n这是**加粗**的正文，包含[链接](https://example.com)和`代码`。\n\n> 引用内容\n\n- 列表项一\n- 列表项二\n\n```go\nfmt.Println(\"hi\")\n```\n\n---\n\n![图片](https://example.com/a.png)"
	plain := StripMarkdown(md)
	for _, forbidden := range []string{"#", "**", "](", "`", ">", "![", "---"} {
		if strings.Contains(plain, forbidden) {
			t.Errorf("StripMarkdown left %q in %q", forbidden, plain)
		}
	}
	for _, want := range []string{"标题", "这是加粗的正文", "链接", "引用内容", "列表项一", "fmt.Println"} {
		if !strings.Contains(plain, want) {
			t.Errorf("StripMarkdown dropped %q: %q", want, plain)
		}
	}

	short := Excerpt("# 标题\n\n这是正文。", 140)
	if short != "标题 这是正文。" {
		t.Errorf("short excerpt = %q", short)
	}
	long := Excerpt(strings.Repeat("字", 300), 140)
	if utf8.RuneCountInString(long) != 141 || !strings.HasSuffix(long, "…") {
		t.Errorf("long excerpt rune count = %d (want 140 + ellipsis)", utf8.RuneCountInString(long))
	}
}

func TestNormalize(t *testing.T) {
	in := "\ufeff第一行  \r\n\r\n\r\n\r\n第二行\r\n第三行\t\r\n"
	got := Normalize(in)
	want := "第一行\n\n第二行\n第三行"
	if got != want {
		t.Errorf("Normalize = %q, want %q", got, want)
	}
}

func TestChunkInvariants(t *testing.T) {
	// A sentence-aligned Chinese document: chunks must stay within the size
	// budget, overlap by roughly the configured amount, and end on sentence
	// boundaries.
	sentence := "注意力机制是深度学习中的核心结构，它让模型能够关注输入中的关键部分。"
	var b strings.Builder
	for i := 0; i < 150; i++ {
		b.WriteString(sentence)
	}
	text := b.String()
	chunks := Chunk(text, 900, 120)
	if len(chunks) < 5 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}
	for i, c := range chunks {
		if n := utf8.RuneCountInString(c); n > 900 {
			t.Errorf("chunk %d has %d runes, want <= 900", i, n)
		}
		if !strings.HasSuffix(c, "。") {
			t.Errorf("chunk %d should end at a sentence boundary: %q", i, c[len(c)-10:])
		}
	}
	// Overlap: the next chunk starts with the trailing overlap of the previous.
	for i := 1; i < len(chunks); i++ {
		prev := []rune(chunks[i-1])
		tail := prev
		if len(tail) > 120 {
			tail = tail[len(tail)-120:]
		}
		tailStr := strings.TrimLeftFunc(string(tail), unicode.IsSpace)
		if !strings.HasPrefix(chunks[i], tailStr) {
			t.Errorf("chunk %d does not start with the previous chunk's overlap; prev tail=%q next head=%q", i, tailStr, chunks[i][:minInt(len(chunks[i]), 60)])
		}
	}
	if !strings.HasPrefix(chunks[0], sentence[:10]) {
		t.Errorf("first chunk does not start at the beginning")
	}
	if !strings.HasSuffix(chunks[len(chunks)-1], "。") {
		t.Errorf("last chunk does not reach the end")
	}

	// A single very long sentence without punctuation is split, never dropped.
	run := strings.Repeat("长", 2000)
	longChunks := Chunk(run, 900, 120)
	if len(longChunks) < 3 {
		t.Fatalf("long run should be split into >=3 chunks, got %d", len(longChunks))
	}
	total := 0
	for _, c := range longChunks {
		if n := utf8.RuneCountInString(c); n > 900 {
			t.Errorf("long-run chunk has %d runes", n)
		}
		total += len([]rune(c))
	}
	if !strings.Contains(strings.Join(longChunks, ""), run[:100]) {
		t.Errorf("long run content lost")
	}

	// Boundaries and degenerate inputs.
	if got := Chunk("   \n\n ", 900, 120); got != nil {
		t.Errorf("whitespace-only text should yield nil chunks, got %v", got)
	}
	short := "只有一句话。"
	if got := Chunk(short, 900, 120); len(got) != 1 || got[0] != short {
		t.Errorf("short text chunk = %v", got)
	}
	small := Chunk(strings.Repeat("甲乙丙丁戊己庚辛壬癸。", 20), 100, 20)
	for i, c := range small {
		if n := utf8.RuneCountInString(c); n > 100 {
			t.Errorf("small chunk %d has %d runes", i, n)
		}
	}
	noOverlap := Chunk(strings.Repeat("句子内容在这里。", 60), 100, 0)
	for i, c := range noOverlap {
		if n := utf8.RuneCountInString(c); n > 100 {
			t.Errorf("no-overlap chunk %d has %d runes", i, n)
		}
	}
	// Newlines are respected as boundaries.
	lines := Chunk("第一行内容\n第二行内容\n第三行内容\n", 10, 2)
	if len(lines) < 2 {
		t.Errorf("expected newline-aware chunking, got %v", lines)
	}
	for i, ln := range lines {
		if n := utf8.RuneCountInString(ln); n > 10 {
			t.Errorf("newline chunk %d has %d runes", i, n)
		}
	}
}

func TestPlainTextUTF8AndGB18030(t *testing.T) {
	if got, err := PlainText([]byte("hello 中文")); err != nil || got != "hello 中文" {
		t.Errorf("UTF-8 plain text: %q, %v", got, err)
	}
	if got, err := PlainText([]byte{0xEF, 0xBB, 0xBF, 'a', 'b'}); err != nil || got != "ab" {
		t.Errorf("BOM should be stripped: %q, %v", got, err)
	}
	if _, err := PlainText([]byte("abc\x00def")); err == nil {
		t.Errorf("NUL bytes should be rejected as binary")
	}
	gbk, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte("这是GB18030编码的中文文本。"))
	if err != nil {
		t.Fatalf("encode GB18030: %v", err)
	}
	if utf8.Valid(gbk) {
		t.Skip("unexpected: GB18030 bytes happen to be valid UTF-8")
	}
	got, err := PlainText(gbk)
	if err != nil || got != "这是GB18030编码的中文文本。" {
		t.Errorf("GB18030 fallback = %q, %v", got, err)
	}
}

const sampleHTML = `<!doctype html>
<html><head>
<title>高等教育中的人工智能</title>
<meta name="description" content="一篇关于人工智能与高等教育的示例文章">
<style>.hidden{display:none}</style>
<script>window.alert("xss")</script>
</head><body>
<nav>首页 关于我们 登录</nav>
<header>站点页眉</header>
<article>
  <h1>高等教育中的人工智能</h1>
  <p>人工智能正在改变<strong>高等教育</strong>的教学方式。</p>
  <p>教师可以使用智能工具辅助备课、批改与个性化辅导。</p>
  <ul><li>个性化学习</li><li>智能评价</li></ul>
</article>
<aside>侧边栏广告</aside>
<footer>版权所有</footer>
</body></html>`

func TestHTMLExtraction(t *testing.T) {
	res, err := HTML([]byte(sampleHTML), "text/html")
	if err != nil {
		t.Fatalf("HTML: %v", err)
	}
	if res.Title != "高等教育中的人工智能" {
		t.Errorf("title = %q", res.Title)
	}
	if res.Description != "一篇关于人工智能与高等教育的示例文章" {
		t.Errorf("description = %q", res.Description)
	}
	for _, want := range []string{"人工智能正在改变", "高等教育的教学方式", "教师可以使用智能工具", "个性化学习", "智能评价"} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("text missing %q: %q", want, res.Text)
		}
	}
	for _, forbidden := range []string{"window.alert", "xss", "首页 关于我们 登录", "站点页眉", "侧边栏广告", "版权所有"} {
		if strings.Contains(res.Text, forbidden) {
			t.Errorf("text leaked non-content %q: %q", forbidden, res.Text)
		}
	}
}

func TestHTMLTitleFallbacksAndCharset(t *testing.T) {
	// No <title>: falls back to <h1>.
	res, err := HTML([]byte(`<html><body><h1>只有一级标题</h1><p>正文内容。</p></body></html>`), "text/html")
	if err != nil {
		t.Fatalf("HTML: %v", err)
	}
	if res.Title != "只有一级标题" {
		t.Errorf("h1 fallback title = %q", res.Title)
	}
	// Neither title nor h1: empty (the fetcher falls back to the hostname).
	res, _ = HTML([]byte(`<html><body><p>没有标题的页面。</p></body></html>`), "text/html")
	if res.Title != "" || !strings.Contains(res.Text, "没有标题的页面") {
		t.Errorf("no-title page: %+v", res)
	}
	// GBK bytes declared only via <meta charset>.
	htmlGBK := `<html><head><meta charset="gbk"><title>中文标题</title></head><body><p>中文正文内容。</p></body></html>`
	gbk, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(htmlGBK))
	if err != nil {
		t.Fatalf("encode GBK: %v", err)
	}
	res, err = HTML(gbk, "text/html")
	if err != nil {
		t.Fatalf("GBK HTML: %v", err)
	}
	if !strings.Contains(res.Title, "中文标题") || !strings.Contains(res.Text, "中文正文内容") {
		t.Errorf("GBK HTML decoding failed: title=%q text=%q", res.Title, res.Text)
	}
}

func buildDOCX(t *testing.T, body string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatalf("zip create: %v", err)
	}
	if _, err := f.Write([]byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body + `</w:body></w:document>`)); err != nil {
		t.Fatalf("zip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func TestDOCXExtraction(t *testing.T) {
	data := buildDOCX(t, `<w:p><w:r><w:t>第一段：人工智能</w:t></w:r><w:r><w:t>与教育。</w:t></w:r></w:p><w:p><w:r><w:t>第二段内容</w:t><w:tab/><w:t>制表符后</w:t></w:r></w:p>`)
	text, err := DOCX(data)
	if err != nil {
		t.Fatalf("DOCX: %v", err)
	}
	for _, want := range []string{"第一段：人工智能与教育", "第二段内容", "制表符后"} {
		if !strings.Contains(text, want) {
			t.Errorf("DOCX text missing %q: %q", want, text)
		}
	}
	// A zip without word/document.xml is rejected.
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	_, _ = zw.Create("other.xml")
	_ = zw.Close()
	if _, err := DOCX(buf.Bytes()); err == nil {
		t.Errorf("zip without word/document.xml should fail")
	}
	if _, err := DOCX([]byte("not a zip")); err == nil {
		t.Errorf("non-zip DOCX should fail")
	}
	if _, err := DOCX(buildDOCX(t, "")); err != nil {
		t.Errorf("empty docx should parse to empty text, got %v", err)
	}
}

// buildPDF builds a tiny single-page PDF with a Helvetica text run.
func buildPDF(text string) []byte {
	var buf bytes.Buffer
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
	return buf.Bytes()
}

func TestPDFExtraction(t *testing.T) {
	text, err := PDF(buildPDF("Hello DeepWrite PDF"))
	if err != nil {
		t.Fatalf("PDF: %v", err)
	}
	if !strings.Contains(text, "Hello DeepWrite PDF") {
		t.Errorf("PDF text = %q", text)
	}
	if _, err := PDF([]byte("not a pdf")); err == nil {
		t.Errorf("invalid PDF should fail")
	}
	if _, err := PDF(nil); err == nil {
		t.Errorf("empty PDF should fail")
	}
}

func TestExtractDispatch(t *testing.T) {
	res, err := Extract(".md", []byte("# 标题\n\n正文"))
	if err != nil || res.MimeType != "text/markdown" || !strings.Contains(res.Text, "正文") {
		t.Errorf("Extract(.md) = %+v, %v", res, err)
	}
	res, err = Extract(".txt", []byte("纯文本"))
	if err != nil || res.MimeType != "text/plain" || res.Text != "纯文本" {
		t.Errorf("Extract(.txt) = %+v, %v", res, err)
	}
	res, err = Extract(".html", []byte(`<html><head><title>T</title></head><body><p>P</p></body></html>`))
	if err != nil || res.Title != "T" || !strings.Contains(res.Text, "P") {
		t.Errorf("Extract(.html) = %+v, %v", res, err)
	}
	res, err = Extract("DOCX", buildDOCX(t, `<w:p><w:r><w:t>hello</w:t></w:r></w:p>`))
	if err != nil || !strings.Contains(res.Text, "hello") {
		t.Errorf("Extract(.docx) = %+v, %v", res, err)
	}
	if _, err := Extract(".exe", []byte("MZ")); err == nil {
		t.Errorf("unsupported extension should fail")
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
