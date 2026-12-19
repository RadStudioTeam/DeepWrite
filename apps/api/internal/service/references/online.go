package references

import (
	"errors"
	"regexp"
	"strings"
	"unicode"

	"deepwrite/api/internal/domain"
)

var (
	doiRe         = regexp.MustCompile(`^10\.\d{4,9}/\S+$`)
	doiPrefixRe   = regexp.MustCompile(`(?i)^(?:https?://(?:dx\.)?doi\.org/|doi:\s*)`)
	nonKeyRuneRe  = regexp.MustCompile(`[^\p{L}\p{N}]+`)
	maxDOICharLen = 256
	maxKeySuggest = 48
)

// NormalizeDOI accepts a bare DOI, "doi:" prefixed DOI or doi.org URL and
// returns a canonical bare DOI. It rejects whitespace/control characters and
// malformed prefixes.
func NormalizeDOI(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("DOI 不能为空")
	}
	s = doiPrefixRe.ReplaceAllString(s, "")
	s = strings.TrimSpace(strings.TrimRight(s, ".,;"))
	if len(s) > maxDOICharLen {
		return "", errors.New("DOI 过长")
	}
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", errors.New("DOI 不能包含空白或控制字符")
		}
	}
	if !doiRe.MatchString(s) {
		return "", errors.New("DOI 格式无效（例如 10.1000/xyz）")
	}
	return s, nil
}

// SuggestCitationKey builds a readable, validation-safe citation key such as
// "smith2024" from the first author and year. CJK names are kept as letters.
func SuggestCitationKey(ref domain.Reference) string {
	base := ""
	if len(ref.Authors) > 0 {
		a := ref.Authors[0]
		switch {
		case a.Family != "":
			base = a.Family
		case a.Literal != "":
			base = a.Literal
		case a.Given != "":
			base = a.Given
		}
	}
	base = nonKeyRuneRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(base)), "")
	if base == "" && ref.Title != "" {
		title := nonKeyRuneRe.ReplaceAllString(strings.ToLower(ref.Title), "")
		if r := []rune(title); len(r) > 12 {
			title = string(r[:12])
		}
		base = title
	}
	if base == "" {
		base = "ref"
	}
	if r := []rune(base); len(r) > maxKeySuggest {
		base = string(r[:maxKeySuggest])
	}
	year := firstYear(ref.Year)
	if year == "" {
		year = nonKeyRuneRe.ReplaceAllString(strings.ToLower(ref.Year), "")
		if r := []rune(year); len(r) > 8 {
			year = string(r[:8])
		}
	}
	key := base + year
	if key == "" {
		key = "ref"
	}
	if r := []rune(key); len(r) > maxKeySuggest+8 {
		key = string(r[:maxKeySuggest+8])
	}
	return key
}

// UniqueCitationKey returns base when unused, otherwise base+"a", base+"b", …
// Case-insensitive collisions are detected through taken (lower-case keys).
func UniqueCitationKey(base string, taken map[string]bool) string {
	base = strings.TrimSpace(base)
	if base == "" {
		base = "ref"
	}
	if !taken[strings.ToLower(base)] {
		return base
	}
	for n := 0; n < 10000; n++ {
		suffix := alphaSuffix(n)
		trimmed := base
		if r := []rune(trimmed); len(r)+len(suffix) > 64 {
			trimmed = string(r[:64-len(suffix)])
		}
		candidate := trimmed + suffix
		if !taken[strings.ToLower(candidate)] {
			return candidate
		}
	}
	return base + "x"
}

func alphaSuffix(n int) string {
	var b strings.Builder
	for {
		b.WriteByte(byte('a' + n%26))
		n = n/26 - 1
		if n < 0 {
			break
		}
	}
	runes := []rune(b.String())
	for i, j := 0, len(runes)-1; i < j; i, j = i+1, j-1 {
		runes[i], runes[j] = runes[j], runes[i]
	}
	return string(runes)
}
