// Package extract turns raw uploaded/fetched bytes into plain text, and
// provides the text helpers shared by ingestion, document export and RAG
// citations (normalization, chunking, word count, excerpts).
//
// It has no dependency on any other internal package so that both the search
// adapters (HTML/PDF fetching) and the AI module (file ingestion) can use it.
package extract

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

// ErrUnsupported is returned for a file type the extractor does not handle.
var ErrUnsupported = errors.New("extract: unsupported file type")

// ErrEmpty is returned when a source yields no usable text.
var ErrEmpty = errors.New("extract: no extractable text")

// Result is the text extracted from one source.
type Result struct {
	Title       string
	Description string
	Text        string
	MimeType    string
}

// Extract dispatches on a lower-case file extension (with or without the
// leading dot). Content type is used as a hint for HTML.
func Extract(ext string, data []byte) (Result, error) {
	ext = strings.ToLower(ext)
	if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	switch ext {
	case ".txt", ".csv", ".md", ".markdown":
		text, err := PlainText(data)
		if err != nil {
			return Result{}, err
		}
		mime := "text/plain"
		if ext == ".md" || ext == ".markdown" {
			mime = "text/markdown"
		} else if ext == ".csv" {
			mime = "text/csv"
		}
		return Result{Text: text, MimeType: mime}, nil
	case ".pdf":
		text, err := PDF(data)
		if err != nil {
			return Result{}, err
		}
		return Result{Text: text, MimeType: "application/pdf"}, nil
	case ".docx":
		text, err := DOCX(data)
		if err != nil {
			return Result{}, err
		}
		return Result{Text: text, MimeType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document"}, nil
	case ".html", ".htm":
		res, err := HTML(data, "text/html")
		if err != nil {
			return Result{}, err
		}
		return Result{Title: res.Title, Description: res.Description, Text: res.Text, MimeType: "text/html"}, nil
	default:
		return Result{}, fmt.Errorf("%w: %s", ErrUnsupported, ext)
	}
}

// PlainText decodes text bytes. UTF-8 is preferred; invalid UTF-8 falls back to
// GB18030 (common for Chinese .txt files), and content containing NUL bytes is
// treated as binary and rejected.
func PlainText(data []byte) (string, error) {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if bytes.IndexByte(data, 0) >= 0 {
		return "", errors.New("extract: content looks binary (contains NUL bytes)")
	}
	if utf8.Valid(data) {
		return string(data), nil
	}
	decoded, _, err := transform.Bytes(simplifiedchinese.GB18030.NewDecoder(), data)
	if err != nil {
		return "", fmt.Errorf("extract: text is neither valid UTF-8 nor GB18030: %w", err)
	}
	if bytes.IndexByte(decoded, 0) >= 0 {
		return "", errors.New("extract: content looks binary (contains NUL bytes)")
	}
	return string(decoded), nil
}

// Normalize canonicalizes extracted text: unifies newlines, strips BOM and NUL
// bytes, trims trailing spaces and collapses runs of blank lines.
func Normalize(s string) string {
	s = strings.TrimPrefix(s, "\ufeff")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\x00", "")
	s = strings.ReplaceAll(s, "\u00a0", " ")
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	blank := 0
	for _, ln := range lines {
		ln = strings.TrimRightFunc(ln, unicode.IsSpace)
		if strings.TrimSpace(ln) == "" {
			blank++
			if blank > 1 {
				continue
			}
			out = append(out, "")
			continue
		}
		blank = 0
		out = append(out, ln)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// WordCount counts CJK characters (one each) plus runs of Latin letters/digits
// (one word each), matching the API contract.
func WordCount(s string) int {
	count := 0
	inWord := false
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Han, r):
			count++
			inWord = false
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if !inWord {
				count++
				inWord = true
			}
		default:
			inWord = false
		}
	}
	return count
}

// TruncateRunes returns at most max runes of s (no ellipsis).
func TruncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max])
}

// Excerpt returns a short plain-text preview of Markdown content.
func Excerpt(md string, max int) string {
	if max <= 0 {
		max = 140
	}
	plain := StripMarkdown(md)
	plain = strings.Join(strings.Fields(plain), " ")
	if utf8.RuneCountInString(plain) <= max {
		return plain
	}
	return TruncateRunes(plain, max) + "…"
}

// StripMarkdown performs a minimal Markdown-to-text conversion for exports and
// excerpts: it removes fenced code markers, heading hashes, emphasis markers,
// link/image syntax, blockquote markers, list bullets and simple HTML tags.
func StripMarkdown(md string) string {
	// Fenced code blocks: keep the code, drop the fences.
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	var b strings.Builder
	for _, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			continue
		}
		// Horizontal rule.
		if isRule(trimmed) {
			b.WriteString("\n")
			continue
		}
		ln = stripInline(ln)
		// Blockquote prefix.
		ln = strings.TrimLeft(ln, " ")
		for strings.HasPrefix(ln, ">") {
			ln = strings.TrimPrefix(ln, ">")
			ln = strings.TrimPrefix(ln, " ")
		}
		// Headings.
		ln = strings.TrimLeft(ln, " ")
		if strings.HasPrefix(ln, "#") {
			ln = strings.TrimLeft(ln, "#")
			ln = strings.TrimLeft(ln, " ")
		}
		// Unordered list markers.
		trimmedLN := strings.TrimLeft(ln, " ")
		if strings.HasPrefix(trimmedLN, "- ") || strings.HasPrefix(trimmedLN, "* ") || strings.HasPrefix(trimmedLN, "+ ") {
			indent := len(ln) - len(trimmedLN)
			ln = ln[:indent] + "• " + trimmedLN[2:]
		}
		b.WriteString(strings.TrimRight(ln, " \t"))
		b.WriteString("\n")
	}
	return strings.TrimSpace(b.String())
}

func isRule(trimmed string) bool {
	if len(trimmed) < 3 {
		return false
	}
	ch := trimmed[0]
	if ch != '-' && ch != '*' && ch != '_' {
		return false
	}
	n := 0
	for i := 0; i < len(trimmed); i++ {
		switch trimmed[i] {
		case ch:
			n++
		case ' ', '\t':
		default:
			return false
		}
	}
	return n >= 3
}

// stripInline removes inline Markdown constructs while keeping visible text.
func stripInline(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		switch c {
		case '\\':
			if i+1 < len(s) {
				b.WriteByte(s[i+1])
				i += 2
				continue
			}
			i++
		case '`':
			// Inline code: drop the backticks.
			i++
		case '!':
			if i+1 < len(s) && s[i+1] == '[' {
				if label, next, ok := parseLink(s, i+1); ok {
					_ = label
					i = next
					continue
				}
			}
			b.WriteByte(c)
			i++
		case '[':
			if label, next, ok := parseLink(s, i); ok {
				b.WriteString(label)
				i = next
				continue
			}
			b.WriteByte(c)
			i++
		case '*', '_':
			// Emphasis / strong markers are dropped; runs are fine.
			i++
		case '<':
			if end := strings.IndexByte(s[i:], '>'); end > 0 && end <= 80 && looksLikeTag(s[i+1:i+end]) {
				i += end + 1
				continue
			}
			b.WriteByte(c)
			i++
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

// parseLink parses "[label](url)" starting at s[i] == '['. It returns the
// label, the index just past the closing ')', and whether parsing succeeded.
func parseLink(s string, i int) (label string, next int, ok bool) {
	if i >= len(s) || s[i] != '[' {
		return "", i, false
	}
	closeLabel := strings.IndexByte(s[i+1:], ']')
	if closeLabel < 0 {
		return "", i, false
	}
	closeLabel += i + 1
	if closeLabel+1 >= len(s) || s[closeLabel+1] != '(' {
		return "", i, false
	}
	depth := 1
	j := closeLabel + 2
	for j < len(s) {
		switch s[j] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return s[i+1 : closeLabel], j + 1, true
			}
		}
		j++
	}
	return "", i, false
}

func looksLikeTag(s string) bool {
	if s == "" || s[0] == ' ' {
		return false
	}
	// Closing tags and known inline HTML tags (keeps "a < b" prose intact).
	if strings.HasPrefix(s, "/") {
		return true
	}
	for _, tag := range []string{"br", "b", "i", "em", "strong", "code", "span", "sup", "sub", "u", "s", "mark", "a ", "div", "p", "img"} {
		if strings.HasPrefix(strings.ToLower(s), tag) {
			return true
		}
	}
	return false
}
