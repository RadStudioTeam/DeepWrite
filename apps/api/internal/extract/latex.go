package extract

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// This file holds the LaTeX-side helpers: a plain-text projection used for
// word counts/excerpts/plain export, and a best-effort Markdown → LaTeX
// converter for documents created before LaTeX became the canonical format.

// DocumentPlainText returns the readable plain text of a document body:
// LaTeX source (content_tex) when present, otherwise legacy Markdown.
func DocumentPlainText(contentTex, contentMd string) string {
	if strings.TrimSpace(contentTex) != "" {
		return StripLatex(contentTex)
	}
	return StripMarkdown(contentMd)
}

// DocumentWordCount counts words of the canonical document body: LaTeX source
// is stripped of markup first, while legacy Markdown keeps the historical
// raw-source count.
func DocumentWordCount(contentTex, contentMd string) int {
	if strings.TrimSpace(contentTex) != "" {
		return WordCount(StripLatex(contentTex))
	}
	return WordCount(contentMd)
}

// latexDropArgCommands are commands whose braced argument carries no prose
// (labels, spacing, file names) and is dropped together with the command.
var latexDropArgCommands = map[string]bool{
	"label":             true,
	"vspace":            true,
	"hspace":            true,
	"setlength":         true,
	"usepackage":        true,
	"documentclass":     true,
	"bibliographystyle": true,
	"bibliography":      true,
	"pagestyle":         true,
	"thispagestyle":     true,
	"includegraphics":   true,
	"input":             true,
	"include":           true,
	"geometry":          true,
	"hypersetup":        true,
	"graphicspath":      true,
	"captionsetup":      true,
	"nocite":            true,
	"index":             true,
	"setcounter":        true,
	"addtocounter":      true,
	"linespread":        true,
	"pagecolor":         true,
	"newcommand":        true,
	"renewcommand":      true,
	"providecommand":    true,
}

// latexHeadingCommands keep their argument as visible text, preceded by a
// line break so headings stay separated in the plain projection.
var latexHeadingCommands = map[string]bool{
	"part": true, "chapter": true, "section": true, "subsection": true,
	"subsubsection": true, "paragraph": true, "subparagraph": true,
	"caption": true, "title": true, "author": true, "date": true,
}

// StripLatex projects LaTeX source onto readable plain text. It removes
// comments, the preamble, environment delimiters, commands and grouping braces,
// keeps the prose in command arguments, unwraps citation keys as [key] and
// marks list items with "· ". It is deliberately lossy and is only used for
// word counts, excerpts and plain-text export.
func StripLatex(tex string) string {
	src := strings.ReplaceAll(tex, "\r\n", "\n")
	src = strings.ReplaceAll(src, "\r", "\n")
	src = stripLatexComments(src)
	if start := strings.Index(src, `\begin{document}`); start >= 0 {
		src = src[start+len(`\begin{document}`):]
		if end := strings.Index(src, `\end{document}`); end >= 0 {
			src = src[:end]
		}
	}

	var b strings.Builder
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == '\\':
			j := i + 1
			if j < len(src) && isASCIILetter(src[j]) {
				for j < len(src) && isASCIILetter(src[j]) {
					j++
				}
				cmd := src[i+1 : j]
				if j < len(src) && src[j] == '*' {
					j++
				}
				switch {
				case cmd == "begin" || cmd == "end":
					if k, ok := skipLatexGroup(src, j, '{', '}'); ok {
						j = k
					}
					b.WriteByte('\n')
				case cmd == "href":
					if k, ok := skipLatexGroup(src, j, '[', ']'); ok {
						j = k
					}
					if k, ok := skipLatexGroup(src, j, '{', '}'); ok {
						j = k // drop the URL, keep the following label text
					}
					if j < len(src) && src[j] == '{' {
						j++
					}
				case cmd == "url" || cmd == "nolinkurl":
					if inner, k, ok := readLatexGroup(src, j); ok {
						b.WriteString(inner)
						j = k
					}
				case cmd == "cite" || cmd == "citep" || cmd == "citet" || cmd == "citealp" ||
					cmd == "citeauthor" || cmd == "citeyear" || cmd == "autocite":
					if k, ok := skipLatexGroup(src, j, '[', ']'); ok {
						j = k
					}
					if inner, k, ok := readLatexGroup(src, j); ok {
						b.WriteString("[" + strings.ReplaceAll(inner, ",", ", ") + "]")
						j = k
					}
				case cmd == "item":
					b.WriteString("\n· ")
					if k, ok := skipLatexGroup(src, j, '[', ']'); ok {
						j = k
					}
				case latexHeadingCommands[cmd]:
					if k, ok := skipLatexGroup(src, j, '[', ']'); ok {
						j = k
					}
					b.WriteByte('\n')
				case latexDropArgCommands[cmd]:
					if k, ok := skipLatexGroup(src, j, '[', ']'); ok {
						j = k
					}
					if k, ok := skipLatexGroup(src, j, '{', '}'); ok {
						j = k
					}
				}
				i = j
			} else if j < len(src) {
				switch src[j] {
				case '\\':
					b.WriteByte('\n')
				case '%', '&', '_', '#', '$', '{', '}':
					b.WriteByte(src[j])
				case ' ', ',', ';', ':', '~':
					b.WriteByte(' ')
				case '(', ')', '[', ']', '!', '-':
					// math delimiters / spacing / discretionary hyphen
				}
				i = j + 1
			} else {
				i++
			}
		case c == '$' || c == '{' || c == '}' || c == '^' || c == '_':
			i++
		case c == '~' || c == '&':
			b.WriteByte(' ')
			i++
		default:
			b.WriteByte(c)
			i++
		}
	}
	return cleanPlainLines(b.String())
}

// stripLatexComments removes unescaped % comments while leaving verbatim-like
// environments untouched.
func stripLatexComments(src string) string {
	lines := strings.Split(src, "\n")
	inVerbatim := false
	out := make([]string, 0, len(lines))
	for _, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if strings.HasPrefix(trimmed, `\begin{verbatim}`) ||
			strings.HasPrefix(trimmed, `\begin{lstlisting}`) ||
			strings.HasPrefix(trimmed, `\begin{minted}`) ||
			strings.HasPrefix(trimmed, `\begin{Verbatim}`) {
			inVerbatim = true
		}
		if !inVerbatim {
			var b strings.Builder
			for i := 0; i < len(ln); i++ {
				if ln[i] == '\\' && i+1 < len(ln) {
					b.WriteByte(ln[i])
					b.WriteByte(ln[i+1])
					i++
					continue
				}
				if ln[i] == '%' {
					break
				}
				b.WriteByte(ln[i])
			}
			ln = b.String()
		}
		if strings.HasPrefix(trimmed, `\end{verbatim}`) ||
			strings.HasPrefix(trimmed, `\end{lstlisting}`) ||
			strings.HasPrefix(trimmed, `\end{minted}`) ||
			strings.HasPrefix(trimmed, `\end{Verbatim}`) {
			inVerbatim = false
		}
		out = append(out, ln)
	}
	return strings.Join(out, "\n")
}

// cleanPlainLines collapses whitespace inside lines, trims them and collapses
// runs of blank lines into one.
func cleanPlainLines(s string) string {
	raw := strings.Split(s, "\n")
	lines := make([]string, 0, len(raw))
	blank := 0
	for _, ln := range raw {
		ln = strings.Join(strings.Fields(ln), " ")
		if ln == "" {
			blank++
			if blank > 1 || len(lines) == 0 {
				continue
			}
			lines = append(lines, "")
			continue
		}
		blank = 0
		lines = append(lines, ln)
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

func isASCIILetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// skipLatexGroup returns the index just past a balanced {..} or [..] group
// starting at or after i (leading spaces are skipped). When no group starts
// there it returns (i, false).
func skipLatexGroup(s string, i int, open, close byte) (int, bool) {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	if i >= len(s) || s[i] != open {
		return i, false
	}
	depth := 0
	for j := i; j < len(s); j++ {
		if s[j] == '\\' && j+1 < len(s) {
			j++
			continue
		}
		if s[j] == open {
			depth++
		} else if s[j] == close {
			depth--
			if depth == 0 {
				return j + 1, true
			}
		}
	}
	return len(s), true
}

// readLatexGroup reads a balanced {..} group at or after i and returns its raw
// content plus the index just past the closing brace.
func readLatexGroup(s string, i int) (inner string, next int, ok bool) {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	if i >= len(s) || s[i] != '{' {
		return "", i, false
	}
	start := i + 1
	depth := 0
	for j := i; j < len(s); j++ {
		if s[j] == '\\' && j+1 < len(s) {
			j++
			continue
		}
		if s[j] == '{' {
			depth++
		} else if s[j] == '}' {
			depth--
			if depth == 0 {
				return s[start:j], j + 1, true
			}
		}
	}
	return s[start:], len(s), true
}

/* ------------------------------ Markdown → LaTeX ------------------------------ */

var (
	mdHeadingRe = regexp.MustCompile(`^\s{0,3}(#{1,6})\s+(.*?)\s*#*\s*$`)
	mdRuleRe    = regexp.MustCompile(`^\s{0,3}(?:[-*_]\s*){3,}$`)
)

// LatexFromMarkdown converts the Markdown subset DeepWrite documents used
// (headings, emphasis, inline code, fenced code, lists, quotes, links and
// paragraphs) into a LaTeX body fragment. It is used to derive an editable
// LaTeX view for legacy Markdown documents; it is intentionally conservative
// and never invents content.
func LatexFromMarkdown(md string) string {
	src := strings.ReplaceAll(md, "\r\n", "\n")
	src = strings.ReplaceAll(src, "\r", "\n")
	lines := strings.Split(src, "\n")

	var out []string
	var para []string
	flushPara := func() {
		if len(para) == 0 {
			return
		}
		text := strings.TrimSpace(strings.Join(para, "\n"))
		para = nil
		if text == "" {
			return
		}
		out = append(out, mdInlineToLatex(text))
	}

	i := 0
	for i < len(lines) {
		line := lines[i]
		trimmed := strings.TrimSpace(line)

		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			flushPara()
			fence := trimmed[:3]
			i++
			var code []string
			for i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), fence) {
				code = append(code, lines[i])
				i++
			}
			if i < len(lines) {
				i++
			}
			out = append(out, "\\begin{verbatim}\n"+strings.Join(code, "\n")+"\n\\end{verbatim}")
			continue
		}
		if trimmed == "" {
			flushPara()
			i++
			continue
		}
		if m := mdHeadingRe.FindStringSubmatch(line); m != nil {
			flushPara()
			cmd := "paragraph"
			switch len(m[1]) {
			case 1:
				cmd = "section"
			case 2:
				cmd = "subsection"
			case 3:
				cmd = "subsubsection"
			}
			out = append(out, "\\"+cmd+"{"+mdInlineToLatex(strings.TrimSpace(m[2]))+"}")
			i++
			continue
		}
		if mdRuleRe.MatchString(trimmed) {
			flushPara()
			out = append(out, `\par\noindent\rule{\linewidth}{0.4pt}\par`)
			i++
			continue
		}
		if strings.HasPrefix(trimmed, ">") {
			flushPara()
			var quote []string
			for i < len(lines) {
				t := strings.TrimSpace(lines[i])
				if !strings.HasPrefix(t, ">") {
					break
				}
				t = strings.TrimPrefix(t, ">")
				t = strings.TrimPrefix(t, " ")
				quote = append(quote, t)
				i++
			}
			out = append(out, "\\begin{quote}\n"+mdInlineToLatex(strings.Join(quote, "\n"))+"\n\\end{quote}")
			continue
		}
		if _, _, _, ok := mdListLine(line); ok {
			flushPara()
			var listLines []string
			for i < len(lines) {
				if _, _, _, ok := mdListLine(lines[i]); ok {
					listLines = append(listLines, lines[i])
					i++
					continue
				}
				if lines[i] != "" && (strings.HasPrefix(lines[i], "  ") || strings.HasPrefix(lines[i], "\t")) {
					listLines = append(listLines, lines[i])
					i++
					continue
				}
				break
			}
			out = append(out, mdListToLatex(listLines))
			continue
		}
		para = append(para, line)
		i++
	}
	flushPara()
	return strings.TrimSpace(strings.Join(out, "\n\n"))
}

// mdListLine recognises a Markdown list item and returns its indentation, LaTeX
// environment kind ("itemize"/"enumerate") and text.
func mdListLine(line string) (indent int, kind, text string, ok bool) {
	indent = 0
	for indent < len(line) && (line[indent] == ' ' || line[indent] == '\t') {
		if line[indent] == '\t' {
			indent += 2
		}
		indent++
	}
	// Recompute byte index (tabs count as two columns for nesting only).
	idx := 0
	for idx < len(line) && (line[idx] == ' ' || line[idx] == '\t') {
		idx++
	}
	rest := line[idx:]
	if len(rest) >= 2 && (rest[0] == '-' || rest[0] == '*' || rest[0] == '+') && (rest[1] == ' ' || rest[1] == '\t') {
		return indent, "itemize", strings.TrimSpace(rest[2:]), true
	}
	j := 0
	for j < len(rest) && rest[j] >= '0' && rest[j] <= '9' {
		j++
	}
	if j > 0 && j+1 < len(rest) && (rest[j] == '.' || rest[j] == ')') && (rest[j+1] == ' ' || rest[j+1] == '\t') {
		return indent, "enumerate", strings.TrimSpace(rest[j+2:]), true
	}
	return 0, "", "", false
}

type mdListItem struct {
	indent int
	kind   string
	text   string
}

func mdListToLatex(lines []string) string {
	items := make([]mdListItem, 0, len(lines))
	for _, line := range lines {
		if indent, kind, text, ok := mdListLine(line); ok {
			items = append(items, mdListItem{indent: indent, kind: kind, text: text})
			continue
		}
		if len(items) > 0 {
			items[len(items)-1].text += " " + strings.TrimSpace(line)
		}
	}
	if len(items) == 0 {
		return ""
	}
	var b strings.Builder
	type frame struct {
		indent int
		kind   string
	}
	var stack []frame
	closeTop := func() {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
			b.WriteByte('\n')
		}
		b.WriteString("\\end{" + top.kind + "}\n")
	}
	for _, it := range items {
		for len(stack) > 0 && it.indent < stack[len(stack)-1].indent {
			closeTop()
		}
		if len(stack) == 0 {
			stack = append(stack, frame{indent: it.indent, kind: it.kind})
			b.WriteString("\\begin{" + it.kind + "}\n")
		} else if it.indent > stack[len(stack)-1].indent {
			stack = append(stack, frame{indent: it.indent, kind: it.kind})
			b.WriteString("\\begin{" + it.kind + "}\n")
		} else if it.kind != stack[len(stack)-1].kind {
			closeTop()
			stack = append(stack, frame{indent: it.indent, kind: it.kind})
			b.WriteString("\\begin{" + it.kind + "}\n")
		}
		b.WriteString("\\item " + mdInlineToLatex(it.text) + "\n")
	}
	for len(stack) > 0 {
		closeTop()
	}
	return strings.TrimSpace(b.String())
}

// mdInlineToLatex converts inline Markdown syntax to LaTeX, escaping LaTeX
// special characters in plain text.
func mdInlineToLatex(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		switch c {
		case '\\':
			if i+1 < len(s) && strings.ContainsRune("\\`*_{}[]()#+-.!~>", rune(s[i+1])) {
				b.WriteString(latexEscapeChar(s[i+1]))
				i += 2
				continue
			}
			b.WriteString(`\textbackslash{}`)
			i++
		case '`':
			if j := strings.IndexByte(s[i+1:], '`'); j >= 0 {
				b.WriteString(`\texttt{` + latexEscape(s[i+1:i+1+j]) + `}`)
				i = i + 1 + j + 1
				continue
			}
			b.WriteString(latexEscapeChar(c))
			i++
		case '!':
			if i+1 < len(s) && s[i+1] == '[' {
				if label, _, next, ok := parseMarkdownLink(s, i+1); ok {
					b.WriteString(mdInlineToLatex(label))
					i = next
					continue
				}
			}
			b.WriteString(latexEscapeChar(c))
			i++
		case '[':
			if label, url, next, ok := parseMarkdownLink(s, i); ok {
				if url != "" {
					b.WriteString(`\href{` + latexHrefURL(url) + `}{` + mdInlineToLatex(label) + `}`)
				} else {
					b.WriteString(mdInlineToLatex(label))
				}
				i = next
				continue
			}
			b.WriteString(latexEscapeChar(c))
			i++
		case '*':
			if i+1 < len(s) && s[i+1] == '*' {
				if j := strings.Index(s[i+2:], "**"); j >= 0 {
					b.WriteString(`\textbf{` + mdInlineToLatex(s[i+2:i+2+j]) + `}`)
					i = i + 2 + j + 2
					continue
				}
			}
			if mdItalicOpen(s, i, '*') {
				if end := mdItalicClose(s, i+1, '*'); end > 0 {
					b.WriteString(`\textit{` + mdInlineToLatex(s[i+1:end]) + `}`)
					i = end + 1
					continue
				}
			}
			b.WriteString(latexEscapeChar(c))
			i++
		case '_':
			if i+1 < len(s) && s[i+1] == '_' {
				if j := strings.Index(s[i+2:], "__"); j >= 0 {
					b.WriteString(`\textbf{` + mdInlineToLatex(s[i+2:i+2+j]) + `}`)
					i = i + 2 + j + 2
					continue
				}
			}
			if mdItalicOpen(s, i, '_') {
				if end := mdItalicClose(s, i+1, '_'); end > 0 {
					b.WriteString(`\textit{` + mdInlineToLatex(s[i+1:end]) + `}`)
					i = end + 1
					continue
				}
			}
			b.WriteString(latexEscapeChar(c))
			i++
		case '~':
			if i+1 < len(s) && s[i+1] == '~' {
				if j := strings.Index(s[i+2:], "~~"); j >= 0 {
					b.WriteString(mdInlineToLatex(s[i+2 : i+2+j]))
					i = i + 2 + j + 2
					continue
				}
			}
			b.WriteString(`\textasciitilde{}`)
			i++
		case '\n':
			b.WriteByte(' ')
			i++
		default:
			if c < 0x80 {
				b.WriteString(latexEscapeChar(c))
				i++
			} else {
				r, size := utf8.DecodeRuneInString(s[i:])
				b.WriteRune(r)
				i += size
			}
		}
	}
	return b.String()
}

func mdItalicOpen(s string, i int, delim byte) bool {
	if i+1 >= len(s) || s[i+1] == ' ' || s[i+1] == '\n' || s[i+1] == delim {
		return false
	}
	if delim == '_' && i > 0 {
		prev := s[i-1]
		if prev < 0x80 && (isASCIIAlnum(prev)) {
			return false
		}
	}
	return true
}

func mdItalicClose(s string, from int, delim byte) int {
	for j := from; j < len(s); j++ {
		if s[j] == '\\' {
			j++
			continue
		}
		if s[j] != delim {
			continue
		}
		if j == from || s[j-1] == ' ' || s[j-1] == '\n' {
			continue
		}
		if j+1 < len(s) && s[j+1] == delim {
			j++
			continue
		}
		if delim == '_' && j+1 < len(s) && isASCIIAlnum(s[j+1]) {
			continue
		}
		return j
	}
	return -1
}

func isASCIIAlnum(c byte) bool {
	return isASCIILetter(c) || (c >= '0' && c <= '9')
}

// parseMarkdownLink parses "[label](url)" starting at s[i] == '['.
func parseMarkdownLink(s string, i int) (label, url string, next int, ok bool) {
	if i >= len(s) || s[i] != '[' {
		return "", "", i, false
	}
	closeLabel := strings.IndexByte(s[i+1:], ']')
	if closeLabel < 0 {
		return "", "", i, false
	}
	closeLabel += i + 1
	if closeLabel+1 >= len(s) || s[closeLabel+1] != '(' {
		return "", "", i, false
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
				return s[i+1 : closeLabel], strings.TrimSpace(s[closeLabel+2 : j]), j + 1, true
			}
		}
		j++
	}
	return "", "", i, false
}

func latexEscapeChar(c byte) string {
	switch c {
	case '\\':
		return `\textbackslash{}`
	case '{':
		return `\{`
	case '}':
		return `\}`
	case '$':
		return `\$`
	case '&':
		return `\&`
	case '#':
		return `\#`
	case '^':
		return `\textasciicircum{}`
	case '_':
		return `\_`
	case '~':
		return `\textasciitilde{}`
	case '%':
		return `\%`
	default:
		return string(c)
	}
}

func latexEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		if c < 0x80 {
			b.WriteString(latexEscapeChar(c))
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		b.WriteRune(r)
		i += size
	}
	return b.String()
}

// latexHrefURL escapes the characters that break \href's first argument.
func latexHrefURL(url string) string {
	r := strings.NewReplacer(`\`, `\textbackslash{}`, `%`, `\%`, `#`, `\#`, `{`, `\{`, `}`, `\}`)
	return r.Replace(url)
}
