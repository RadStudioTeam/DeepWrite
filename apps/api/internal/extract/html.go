package extract

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"unicode"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

// htmlSkip lists elements whose text is never part of the readable content.
var htmlSkip = map[string]bool{
	"script": true, "style": true, "noscript": true, "template": true,
	"nav": true, "header": true, "footer": true, "aside": true,
	"svg": true, "canvas": true, "form": true, "input": true, "select": true,
	"textarea": true, "button": true, "iframe": true, "object": true,
	"embed": true, "video": true, "audio": true, "map": true, "math": true,
}

var htmlBlock = map[string]bool{
	"address": true, "article": true, "blockquote": true, "br": true, "dd": true,
	"div": true, "dl": true, "dt": true, "figcaption": true, "figure": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"hr": true, "li": true, "main": true, "ol": true, "p": true, "pre": true,
	"section": true, "table": true, "tbody": true, "td": true, "tfoot": true,
	"th": true, "thead": true, "tr": true, "ul": true,
}

// HTML extracts the title, meta description and readable main text from an
// HTML document. The bytes may be in any charset declared by contentType or a
// <meta> tag; UTF-8 is assumed when nothing is declared. Every navigation,
// script, style and chrome element is dropped.
func HTML(data []byte, contentType string) (Result, error) {
	decoded := data
	if reader, err := charset.NewReader(bytes.NewReader(data), contentType); err == nil {
		if b, rerr := readAllLimited(reader, len(data)*4+64*1024); rerr == nil {
			decoded = b
		}
	}
	doc, err := html.Parse(bytes.NewReader(decoded))
	if err != nil {
		return Result{}, err
	}
	res := Result{MimeType: "text/html"}
	// Title: <title>, else first <h1>, else empty.
	title := strings.TrimSpace(findTitle(doc))
	if title == "" {
		title = strings.TrimSpace(findFirstText(doc, "h1"))
	}
	res.Title = collapseInline(title)
	res.Description = collapseInline(findMetaDescription(doc))
	res.Text = Normalize(collapseCJKSpaces(extractReadable(doc)))
	return res, nil
}

func findTitle(doc *html.Node) string {
	var title string
	var walk func(*html.Node) bool
	walk = func(n *html.Node) bool {
		if n.Type == html.ElementNode && n.Data == "title" {
			title = textContent(n)
			return true
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if walk(c) {
				return true
			}
		}
		return false
	}
	walk(doc)
	return title
}

func findMetaDescription(doc *html.Node) string {
	var desc string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if desc != "" {
			return
		}
		if n.Type == html.ElementNode && n.Data == "meta" {
			var name, prop, content string
			for _, a := range n.Attr {
				switch strings.ToLower(a.Key) {
				case "name":
					name = strings.ToLower(a.Val)
				case "property":
					prop = strings.ToLower(a.Val)
				case "content":
					content = a.Val
				}
			}
			if content != "" && (name == "description" || prop == "og:description") {
				desc = content
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return desc
}

func findFirstText(doc *html.Node, tag string) string {
	var out string
	var walk func(*html.Node) bool
	walk = func(n *html.Node) bool {
		if n.Type == html.ElementNode && n.Data == tag {
			out = textContent(n)
			return strings.TrimSpace(out) != ""
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if walk(c) {
				return true
			}
		}
		return false
	}
	walk(doc)
	return out
}

// extractReadable picks the main content root (best <article>, else <main>,
// else <body>/document) and renders its text.
func extractReadable(doc *html.Node) string {
	var articles []*html.Node
	var main *html.Node
	var body *html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "article":
				articles = append(articles, n)
			case "main":
				if main == nil {
					main = n
				}
			case "body":
				if body == nil {
					body = n
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	var root *html.Node
	if main != nil {
		root = main
	}
	if body != nil {
		root = body
	}
	// Prefer the article with the most informative text, but only if it is a
	// substantial part of the page (some sites wrap every teaser in <article>).
	bestArticle := (*html.Node)(nil)
	bestLen := 0
	for _, a := range articles {
		if l := len(textContent(a)); l > bestLen {
			bestLen = l
			bestArticle = a
		}
	}
	if bestArticle != nil && bestLen >= 200 {
		root = bestArticle
	}
	if root == nil {
		root = doc
	}
	var b strings.Builder
	renderText(&b, root)
	return b.String()
}

func renderText(b *strings.Builder, n *html.Node) {
	if n.Type == html.TextNode {
		text := n.Data
		if strings.TrimSpace(text) != "" {
			b.WriteString(collapseSpacesKeepNewlines(text))
			b.WriteString(" ")
		}
		return
	}
	if n.Type == html.ElementNode {
		if htmlSkip[n.Data] {
			return
		}
		if isHidden(n) {
			return
		}
		block := htmlBlock[n.Data]
		switch n.Data {
		case "br":
			b.WriteString("\n")
			return
		case "hr":
			b.WriteString("\n")
			return
		case "li":
			b.WriteString("\n- ")
		case "h1", "h2", "h3", "h4", "h5", "h6":
			b.WriteString("\n\n")
		}
		if block && n.Data != "li" && n.Data != "h1" && n.Data != "h2" && n.Data != "h3" && n.Data != "h4" && n.Data != "h5" && n.Data != "h6" {
			b.WriteString("\n")
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			renderText(b, c)
		}
		switch n.Data {
		case "h1", "h2", "h3", "h4", "h5", "h6":
			b.WriteString("\n\n")
		case "p", "div", "section", "blockquote", "pre", "tr", "table", "ul", "ol":
			b.WriteString("\n")
		}
		return
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		renderText(b, c)
	}
}

func isHidden(n *html.Node) bool {
	for _, a := range n.Attr {
		switch strings.ToLower(a.Key) {
		case "hidden":
			return true
		case "aria-hidden":
			if strings.EqualFold(strings.TrimSpace(a.Val), "true") {
				return true
			}
		case "style":
			s := strings.ToLower(strings.ReplaceAll(a.Val, " ", ""))
			if strings.Contains(s, "display:none") || strings.Contains(s, "visibility:hidden") {
				return true
			}
		}
	}
	return false
}

// textContent returns raw concatenated text of a subtree without any skip
// logic; used for title/meta and size heuristics.
func textContent(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

func collapseInline(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// collapseSpacesKeepNewlines squeezes runs of spaces/tabs but keeps newlines
// and other whitespace as single spaces (block rendering adds the real breaks).
func collapseSpacesKeepNewlines(s string) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !space {
				b.WriteByte(' ')
				space = true
			}
			continue
		}
		space = false
		b.WriteRune(r)
	}
	return b.String()
}

// readAllLimited reads at most max bytes from r. It is used for charset
// transcoding, where the decoded size can grow slightly.
func readAllLimited(r io.Reader, max int) ([]byte, error) {
	var b bytes.Buffer
	buf := make([]byte, 32*1024)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			if b.Len()+n > max {
				b.Write(buf[:max-b.Len()])
				return b.Bytes(), nil
			}
			b.Write(buf[:n])
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return b.Bytes(), nil
			}
			return b.Bytes(), err
		}
	}
}

// collapseCJKSpaces removes spaces that block-level rendering inserted between
// two Han characters, so inline markup like 改变<strong>高等教育</strong>的 does
// not turn into "改变 高等教育 的" in extracted text.
func collapseCJKSpaces(s string) string {
	runes := []rune(s)
	out := make([]rune, 0, len(runes))
	for i, r := range runes {
		if r == ' ' && i > 0 && i+1 < len(runes) && unicode.Is(unicode.Han, runes[i-1]) && unicode.Is(unicode.Han, runes[i+1]) {
			continue
		}
		out = append(out, r)
	}
	return string(out)
}
