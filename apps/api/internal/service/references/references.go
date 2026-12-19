// Package references owns the pure bibliographic logic of the reference
// library: parsing BibTeX / CSL-JSON imports, exporting them back, and
// normalizing the shared reference shape. It has no store/HTTP dependencies so
// it is unit-testable in isolation.
package references

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"deepwrite/api/internal/domain"
)

// ImportIssue describes one entry that was skipped during import.
type ImportIssue struct {
	Index   int    `json:"index"`
	Key     string `json:"key,omitempty"`
	Message string `json:"message"`
}

// Parse detects the input format (or uses format when explicit) and parses
// references. Supported formats: "auto", "bibtex", "csljson".
func Parse(content, format string) ([]domain.Reference, []ImportIssue, error) {
	format = strings.ToLower(strings.TrimSpace(format))
	if format == "" || format == "auto" {
		trimmed := strings.TrimSpace(content)
		if strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, "{") {
			format = "csljson"
		} else {
			format = "bibtex"
		}
	}
	switch format {
	case "bibtex":
		refs, issues := parseBibTeXWithIssues(content)
		return refs, issues, nil
	case "csljson":
		refs, issues, err := ParseCSLJSON(content)
		return refs, issues, err
	default:
		return nil, nil, errors.New("仅支持 bibtex、csljson 或 auto 格式")
	}
}

// --- BibTeX parsing ----------------------------------------------------------

var bibTypeMap = map[string]string{
	"article":       domain.ReferenceTypeArticle,
	"book":          domain.ReferenceTypeBook,
	"inbook":        domain.ReferenceTypeInCollection,
	"incollection":  domain.ReferenceTypeInCollection,
	"inproceedings": domain.ReferenceTypeInProceedings,
	"conference":    domain.ReferenceTypeInProceedings,
	"phdthesis":     domain.ReferenceTypeThesis,
	"mastersthesis": domain.ReferenceTypeThesis,
	"thesis":        domain.ReferenceTypeThesis,
	"techreport":    domain.ReferenceTypeReport,
	"report":        domain.ReferenceTypeReport,
	"manual":        domain.ReferenceTypeMisc,
	"misc":          domain.ReferenceTypeMisc,
	"online":        domain.ReferenceTypeMisc,
	"unpublished":   domain.ReferenceTypeMisc,
}

var bibFieldMap = map[string]string{
	"journal":     "container_title",
	"booktitle":   "container_title",
	"address":     "publisher_place",
	"location":    "publisher_place",
	"school":      "institution",
	"institution": "institution",
	"number":      "issue",
	"pages":       "pages",
	"volume":      "volume",
	"edition":     "edition",
	"publisher":   "publisher",
	"doi":         "doi",
	"url":         "url",
	"isbn":        "isbn",
	"note":        "note",
	"title":       "title",
	"year":        "year",
}

// ParseBibTeX parses common BibTeX entries. Invalid entries are skipped and
// reported in issues (with a zero-based entry index).
func ParseBibTeX(content string) []domain.Reference {
	refs, _ := parseBibTeXWithIssues(content)
	return refs
}

func parseBibTeXWithIssues(content string) ([]domain.Reference, []ImportIssue) {
	refs := make([]domain.Reference, 0)
	issues := make([]ImportIssue, 0)
	src := strings.ReplaceAll(content, "\r\n", "\n")
	src = strings.ReplaceAll(src, "\r", "\n")
	macros := make(map[string]string)
	index := 0
	for i := 0; i < len(src); {
		ch := src[i]
		if ch == '%' {
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		}
		if ch != '@' {
			i++
			continue
		}
		i++
		start := i
		for i < len(src) && (isAlphaNum(src[i]) || src[i] == '_' || src[i] == '-') {
			i++
		}
		entryType := strings.ToLower(strings.TrimSpace(src[start:i]))
		for i < len(src) && (src[i] == ' ' || src[i] == '\t' || src[i] == '\n') {
			i++
		}
		if i >= len(src) || (src[i] != '{' && src[i] != '(') {
			continue
		}
		open := src[i]
		closeCh := byte('}')
		if open == '(' {
			closeCh = ')'
		}
		bodyStart := i + 1
		bodyEnd, next := readBalanced(src, i, open, closeCh)
		i = next
		body := src[bodyStart:bodyEnd]
		if entryType == "string" {
			if name, value := parseBibStringMacro(body); name != "" {
				macros[name] = value
			}
			continue
		}
		if entryType == "comment" || entryType == "preamble" {
			continue
		}
		index++
		key, fields := parseBibFields(body, macros)
		key = strings.TrimSpace(key)
		if key == "" {
			issues = append(issues, ImportIssue{Index: index, Message: "条目缺少引用键"})
			continue
		}
		title := cleanBibText(fields["title"])
		if title == "" {
			issues = append(issues, ImportIssue{Index: index, Key: key, Message: "条目缺少 title"})
			continue
		}
		refType, ok := bibTypeMap[entryType]
		if !ok {
			refType = domain.ReferenceTypeMisc
		}
		ref := domain.Reference{
			Key:     key,
			Type:    refType,
			Title:   title,
			Authors: ParseAuthorList(fields["author"]),
			Editors: ParseAuthorList(fields["editor"]),
		}
		for field, value := range fields {
			clean := cleanBibText(value)
			switch target, ok := bibFieldMap[field]; {
			case field == "author" || field == "editor":
				continue
			case field == "year":
				ref.Year = clean
			case field == "month":
				continue
			case ok && target != "":
				setReferenceField(&ref, target, clean)
			}
		}
		if ref.Year == "" && fields["date"] != "" {
			ref.Year = firstYear(cleanBibText(fields["date"]))
		}
		refs = append(refs, ref)
	}
	return refs, issues
}

func isAlphaNum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

// readBalanced returns the index of the matching closing delimiter and the
// position after it. It understands escaped characters and nested braces.
func readBalanced(s string, start int, open, closeCh byte) (int, int) {
	depth := 0
	for i := start; i < len(s); i++ {
		ch := s[i]
		if ch == '\\' {
			i++
			continue
		}
		if ch == '{' {
			depth++
			continue
		}
		if ch == '}' {
			depth--
			if depth == 0 && closeCh == '}' {
				return i, i + 1
			}
			continue
		}
		if ch == open && open == '(' && depth == 0 && i == start {
			continue
		}
		if ch == closeCh && closeCh == ')' && depth == 0 {
			return i, i + 1
		}
	}
	return len(s), len(s)
}

func parseBibStringMacro(body string) (string, string) {
	eq := strings.Index(body, "=")
	if eq < 0 {
		return "", ""
	}
	name := strings.ToLower(strings.TrimSpace(body[:eq]))
	raw := strings.TrimSpace(body[eq+1:])
	if name == "" || raw == "" {
		return "", ""
	}
	switch raw[0] {
	case '{':
		end, _ := readBalanced(raw, 0, '{', '}')
		if end > 1 {
			return name, cleanBibText(raw[1:end])
		}
	case '"':
		if idx := strings.Index(raw[1:], `"`); idx >= 0 {
			return name, cleanBibText(raw[1 : 1+idx])
		}
	default:
		return name, cleanBibText(strings.TrimRight(raw, ","))
	}
	return "", ""
}

// parseBibFields returns the citation key and a map of lower-cased field name
// to raw (brace-aware) value. Bare tokens matching an @string macro expand to
// the macro's value.
func parseBibFields(body string, macros map[string]string) (string, map[string]string) {
	fields := make(map[string]string)
	comma := findTopLevelComma(body)
	if comma < 0 {
		return strings.TrimSpace(body), fields
	}
	key := strings.TrimSpace(body[:comma])
	i := comma + 1
	for i < len(body) {
		for i < len(body) && (isSpace(body[i]) || body[i] == ',') {
			i++
		}
		if i >= len(body) {
			break
		}
		nameStart := i
		for i < len(body) && (isAlphaNum(body[i]) || body[i] == '_' || body[i] == '-') {
			i++
		}
		name := strings.ToLower(strings.TrimSpace(body[nameStart:i]))
		for i < len(body) && isSpace(body[i]) {
			i++
		}
		if i >= len(body) || body[i] != '=' {
			// Skip malformed remainder of this field up to the next comma.
			for i < len(body) && body[i] != ',' {
				i++
			}
			continue
		}
		i++
		var value strings.Builder
		for {
			for i < len(body) && isSpace(body[i]) {
				i++
			}
			if i >= len(body) {
				break
			}
			switch body[i] {
			case '{':
				end, next := readBalanced(body, i, '{', '}')
				if end > i+1 {
					value.WriteString(body[i+1 : end])
				}
				i = next
			case '"':
				j := i + 1
				var q strings.Builder
				for j < len(body) {
					if body[j] == '\\' && j+1 < len(body) {
						q.WriteByte(body[j])
						q.WriteByte(body[j+1])
						j += 2
						continue
					}
					if body[j] == '"' {
						break
					}
					q.WriteByte(body[j])
					j++
				}
				value.WriteString(q.String())
				if j < len(body) {
					j++
				}
				i = j
			default:
				j := i
				for j < len(body) && body[j] != ',' && body[j] != '#' && !isSpace(body[j]) {
					j++
				}
				token := body[i:j]
				if resolved, ok := macros[strings.ToLower(strings.Trim(token, `{}"`))]; ok {
					value.WriteString(resolved)
				} else {
					value.WriteString(token)
				}
				i = j
			}
			for i < len(body) && isSpace(body[i]) {
				i++
			}
			if i < len(body) && body[i] == '#' {
				i++
				continue
			}
			break
		}
		if name != "" {
			fields[name] = value.String()
		}
		for i < len(body) && body[i] != ',' {
			i++
		}
	}
	return key, fields
}

func findTopLevelComma(s string) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '\\' {
			i++
			continue
		}
		switch ch {
		case '{', '(':
			depth++
		case '}', ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func isSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func cleanBibText(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '\\' && i+1 < len(s) {
			next := s[i+1]
			// Keep LaTeX escapes that are commonly used for accents intact as
			// their base letter where obvious; otherwise keep both characters.
			if next == '&' || next == '%' || next == '$' || next == '#' || next == '_' || next == '{' || next == '}' {
				b.WriteByte(next)
				i++
				continue
			}
			b.WriteByte(ch)
			continue
		}
		if ch == '{' || ch == '}' {
			continue
		}
		if ch == '~' {
			b.WriteByte(' ')
			continue
		}
		b.WriteByte(ch)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

var authorSplitRe = regexp.MustCompile(`(?i)\s+and\s+`)

// ParseAuthorList parses a BibTeX-style "and"-separated author list.
func ParseAuthorList(raw string) []domain.ReferenceAuthor {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []domain.ReferenceAuthor{}
	}
	parts := authorSplitRe.Split(raw, -1)
	out := make([]domain.ReferenceAuthor, 0, len(parts))
	for _, part := range parts {
		if a, ok := parseOneAuthor(part); ok {
			out = append(out, a)
		}
	}
	return out
}

func parseOneAuthor(raw string) (domain.ReferenceAuthor, bool) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return domain.ReferenceAuthor{}, false
	}
	if strings.HasPrefix(name, "{") && strings.HasSuffix(name, "}") {
		literal := cleanBibText(strings.TrimSuffix(strings.TrimPrefix(name, "{"), "}"))
		if literal == "" {
			return domain.ReferenceAuthor{}, false
		}
		return domain.ReferenceAuthor{Literal: literal}, true
	}
	clean := cleanBibText(name)
	if clean == "" {
		return domain.ReferenceAuthor{}, false
	}
	if idx := strings.Index(clean, ","); idx >= 0 {
		family := strings.TrimSpace(clean[:idx])
		given := strings.TrimSpace(strings.ReplaceAll(clean[idx+1:], ",", " "))
		if family == "" {
			return domain.ReferenceAuthor{Family: given}, true
		}
		return domain.ReferenceAuthor{Family: family, Given: given}, true
	}
	fields := strings.Fields(clean)
	if len(fields) == 1 {
		return domain.ReferenceAuthor{Family: fields[0]}, true
	}
	if containsCJK(clean) && !strings.Contains(clean, " ") {
		return domain.ReferenceAuthor{Family: clean}, true
	}
	return domain.ReferenceAuthor{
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

func setReferenceField(ref *domain.Reference, field, value string) {
	switch field {
	case "container_title":
		ref.ContainerTitle = value
	case "publisher":
		ref.Publisher = value
	case "publisher_place":
		ref.PublisherPlace = value
	case "institution":
		ref.Institution = value
	case "volume":
		ref.Volume = value
	case "issue":
		ref.Issue = value
	case "pages":
		ref.Pages = value
	case "edition":
		ref.Edition = value
	case "doi":
		ref.DOI = value
	case "url":
		ref.URL = value
	case "isbn":
		ref.ISBN = value
	case "note":
		ref.Note = value
	case "title":
		ref.Title = value
	}
}

var yearRe = regexp.MustCompile(`\d{4}`)

func firstYear(s string) string {
	return yearRe.FindString(s)
}

// --- CSL-JSON parsing --------------------------------------------------------

var cslTypeMap = map[string]string{
	"article-journal":   domain.ReferenceTypeArticle,
	"article-magazine":  domain.ReferenceTypeArticle,
	"article-newspaper": domain.ReferenceTypeArticle,
	"article":           domain.ReferenceTypeArticle,
	"book":              domain.ReferenceTypeBook,
	"monograph":         domain.ReferenceTypeBook,
	"paper-conference":  domain.ReferenceTypeInProceedings,
	"chapter":           domain.ReferenceTypeInCollection,
	"thesis":            domain.ReferenceTypeThesis,
	"report":            domain.ReferenceTypeReport,
	"webpage":           domain.ReferenceTypeMisc,
	"post-weblog":       domain.ReferenceTypeMisc,
	"document":          domain.ReferenceTypeMisc,
	"manuscript":        domain.ReferenceTypeMisc,
}

// ParseCSLJSON parses a CSL-JSON array (or {items:[...]}) into references.
func ParseCSLJSON(content string) ([]domain.Reference, []ImportIssue, error) {
	trimmed := strings.TrimSpace(content)
	var items []map[string]any
	if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
		var wrapper struct {
			Items []map[string]any `json:"items"`
		}
		if werr := json.Unmarshal([]byte(trimmed), &wrapper); werr != nil || wrapper.Items == nil {
			return nil, nil, errors.New("CSL-JSON 解析失败：需要 JSON 数组或包含 items 数组的对象")
		}
		items = wrapper.Items
	}
	refs := make([]domain.Reference, 0, len(items))
	issues := make([]ImportIssue, 0)
	for idx, item := range items {
		key := strings.TrimSpace(asString(item["id"]))
		if key == "" {
			key = strings.TrimSpace(asString(item["citation-key"]))
		}
		if key == "" {
			issues = append(issues, ImportIssue{Index: idx + 1, Message: "条目缺少 id（引用键）"})
			continue
		}
		title := strings.TrimSpace(asString(item["title"]))
		if title == "" {
			issues = append(issues, ImportIssue{Index: idx + 1, Key: key, Message: "条目缺少 title"})
			continue
		}
		refType := domain.ReferenceTypeMisc
		if mapped, ok := cslTypeMap[strings.ToLower(strings.TrimSpace(asString(item["type"])))]; ok {
			refType = mapped
		}
		ref := domain.Reference{
			Key:            key,
			Type:           refType,
			Title:          title,
			Authors:        parseCSLNames(item["author"]),
			Editors:        parseCSLNames(item["editor"]),
			Year:           parseCSLYear(item["issued"]),
			ContainerTitle: strings.TrimSpace(asString(item["container-title"])),
			Publisher:      strings.TrimSpace(asString(item["publisher"])),
			PublisherPlace: strings.TrimSpace(asString(item["publisher-place"])),
			Institution:    strings.TrimSpace(firstNonEmpty(asString(item["publisher"]), asString(item["authority"]))),
			Volume:         strings.TrimSpace(asString(item["volume"])),
			Issue:          strings.TrimSpace(firstNonEmpty(asString(item["issue"]), asString(item["number"]))),
			Pages:          strings.TrimSpace(asString(item["page"])),
			Edition:        strings.TrimSpace(asString(item["edition"])),
			DOI:            strings.TrimSpace(asString(item["DOI"])),
			URL:            strings.TrimSpace(asString(item["URL"])),
			ISBN:           strings.TrimSpace(asString(item["ISBN"])),
			Note:           strings.TrimSpace(asString(item["note"])),
		}
		refs = append(refs, ref)
	}
	return refs, issues, nil
}

func asString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case int:
		return strconv.Itoa(t)
	case json.Number:
		return t.String()
	default:
		return ""
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func parseCSLNames(v any) []domain.ReferenceAuthor {
	arr, ok := v.([]any)
	if !ok {
		return []domain.ReferenceAuthor{}
	}
	out := make([]domain.ReferenceAuthor, 0, len(arr))
	for _, raw := range arr {
		switch t := raw.(type) {
		case string:
			if a, ok := parseOneAuthor(t); ok {
				out = append(out, a)
			}
		case map[string]any:
			literal := strings.TrimSpace(asString(t["literal"]))
			if literal == "" {
				literal = strings.TrimSpace(asString(t["name"]))
			}
			family := strings.TrimSpace(asString(t["family"]))
			given := strings.TrimSpace(asString(t["given"]))
			if family == "" && given == "" && literal == "" {
				continue
			}
			if family == "" && given == "" {
				out = append(out, domain.ReferenceAuthor{Literal: literal})
				continue
			}
			if family == "" {
				family = given
				given = ""
			}
			out = append(out, domain.ReferenceAuthor{Family: family, Given: given})
		}
	}
	return out
}

func parseCSLYear(v any) string {
	switch t := v.(type) {
	case string:
		if y := firstYear(t); y != "" {
			return y
		}
		return strings.TrimSpace(t)
	case float64:
		return strconv.Itoa(int(t))
	case map[string]any:
		if parts, ok := t["date-parts"].([]any); ok && len(parts) > 0 {
			if first, ok := parts[0].([]any); ok && len(first) > 0 {
				y := strings.TrimSpace(asString(first[0]))
				if y != "" {
					return y
				}
			}
		}
		if raw := strings.TrimSpace(asString(t["raw"])); raw != "" {
			if y := firstYear(raw); y != "" {
				return y
			}
		}
		if literal := strings.TrimSpace(asString(t["literal"])); literal != "" {
			return literal
		}
	}
	return ""
}

// --- Export ------------------------------------------------------------------

var reverseBibType = map[string]string{
	domain.ReferenceTypeArticle:       "article",
	domain.ReferenceTypeBook:          "book",
	domain.ReferenceTypeInProceedings: "inproceedings",
	domain.ReferenceTypeInCollection:  "incollection",
	domain.ReferenceTypeThesis:        "phdthesis",
	domain.ReferenceTypeReport:        "techreport",
	domain.ReferenceTypeMisc:          "misc",
}

var reverseCSLType = map[string]string{
	domain.ReferenceTypeArticle:       "article-journal",
	domain.ReferenceTypeBook:          "book",
	domain.ReferenceTypeInProceedings: "paper-conference",
	domain.ReferenceTypeInCollection:  "chapter",
	domain.ReferenceTypeThesis:        "thesis",
	domain.ReferenceTypeReport:        "report",
	domain.ReferenceTypeMisc:          "document",
}

func escapeBibValue(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '&', '%', '$', '#', '_':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '{', '}':
			// Braces are structural in BibTeX values; drop them.
		case '\n', '\r', '\t':
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func formatBibAuthors(list []domain.ReferenceAuthor) string {
	parts := make([]string, 0, len(list))
	for _, a := range list {
		if a.Literal != "" {
			parts = append(parts, "{"+a.Literal+"}")
			continue
		}
		if a.Family == "" {
			continue
		}
		if a.Given != "" {
			parts = append(parts, a.Family+", "+a.Given)
		} else {
			parts = append(parts, a.Family)
		}
	}
	return strings.Join(parts, " and ")
}

// ExportBibTeX renders references as a .bib document sorted by citation key.
func ExportBibTeX(refs []domain.Reference) string {
	sorted := append([]domain.Reference(nil), refs...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return strings.ToLower(sorted[i].Key) < strings.ToLower(sorted[j].Key)
	})
	var b strings.Builder
	for _, r := range sorted {
		entryType := reverseBibType[r.Type]
		if entryType == "" {
			entryType = "misc"
		}
		fmt.Fprintf(&b, "@%s{%s,\n", entryType, r.Key)
		writeBibField(&b, "title", escapeBibValue(r.Title))
		if authors := formatBibAuthors(r.Authors); authors != "" {
			writeBibField(&b, "author", authors)
		}
		if editors := formatBibAuthors(r.Editors); editors != "" {
			writeBibField(&b, "editor", editors)
		}
		if r.Type == domain.ReferenceTypeArticle {
			writeBibField(&b, "journal", escapeBibValue(r.ContainerTitle))
		} else if r.ContainerTitle != "" {
			writeBibField(&b, "booktitle", escapeBibValue(r.ContainerTitle))
		}
		writeBibField(&b, "year", escapeBibValue(r.Year))
		writeBibField(&b, "volume", escapeBibValue(r.Volume))
		writeBibField(&b, "number", escapeBibValue(r.Issue))
		writeBibField(&b, "pages", escapeBibValue(r.Pages))
		writeBibField(&b, "edition", escapeBibValue(r.Edition))
		if r.Type == domain.ReferenceTypeThesis {
			writeBibField(&b, "school", escapeBibValue(firstNonEmpty(r.Institution, r.Publisher)))
		} else {
			writeBibField(&b, "institution", escapeBibValue(r.Institution))
			writeBibField(&b, "publisher", escapeBibValue(r.Publisher))
		}
		writeBibField(&b, "address", escapeBibValue(r.PublisherPlace))
		writeBibField(&b, "doi", strings.TrimSpace(r.DOI))
		writeBibField(&b, "url", strings.TrimSpace(r.URL))
		writeBibField(&b, "isbn", strings.TrimSpace(r.ISBN))
		writeBibField(&b, "note", escapeBibValue(r.Note))
		b.WriteString("}\n\n")
	}
	return strings.TrimRight(b.String(), "\n") + "\n"
}

func writeBibField(b *strings.Builder, name, value string) {
	if strings.TrimSpace(value) == "" {
		return
	}
	fmt.Fprintf(b, "  %s = {%s},\n", name, value)
}

// ExportCSLJSON renders references as a CSL-JSON array sorted by key.
func ExportCSLJSON(refs []domain.Reference) ([]byte, error) {
	sorted := append([]domain.Reference(nil), refs...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return strings.ToLower(sorted[i].Key) < strings.ToLower(sorted[j].Key)
	})
	items := make([]map[string]any, 0, len(sorted))
	for _, r := range sorted {
		item := map[string]any{
			"id":    r.Key,
			"type":  reverseCSLType[r.Type],
			"title": r.Title,
		}
		if item["type"] == nil {
			item["type"] = "document"
		}
		if len(r.Authors) > 0 {
			item["author"] = cslAuthors(r.Authors)
		}
		if len(r.Editors) > 0 {
			item["editor"] = cslAuthors(r.Editors)
		}
		if r.Year != "" {
			if y, err := strconv.Atoi(firstYear(r.Year)); err == nil {
				item["issued"] = map[string]any{"date-parts": [][]int{{y}}}
			} else {
				item["issued"] = map[string]any{"literal": r.Year}
			}
		}
		setIf := func(key, value string) {
			if strings.TrimSpace(value) != "" {
				item[key] = value
			}
		}
		setIf("container-title", r.ContainerTitle)
		setIf("publisher", r.Publisher)
		setIf("publisher-place", r.PublisherPlace)
		setIf("volume", r.Volume)
		setIf("issue", r.Issue)
		setIf("page", r.Pages)
		setIf("edition", r.Edition)
		setIf("DOI", r.DOI)
		setIf("URL", r.URL)
		setIf("ISBN", r.ISBN)
		setIf("note", r.Note)
		items = append(items, item)
	}
	return json.MarshalIndent(items, "", "  ")
}

func cslAuthors(list []domain.ReferenceAuthor) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, a := range list {
		if a.Literal != "" {
			out = append(out, map[string]any{"literal": a.Literal})
			continue
		}
		m := map[string]any{"family": a.Family}
		if a.Given != "" {
			m["given"] = a.Given
		}
		out = append(out, m)
	}
	return out
}
