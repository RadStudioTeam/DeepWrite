// Package rutil contains small, pure helpers shared by the memory and postgres
// Store implementations so that derived read values (document excerpts, usage
// day buckets, timestamp defaults) are identical in both backends.
//
// It is internal to the repo tree on purpose: services must not depend on it.
package rutil

import (
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/extract"
)

// ExcerptRunes is the maximum length of a document excerpt, in runes,
// including the trailing ellipsis when the content is truncated.
const ExcerptRunes = 160

var (
	reImage   = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	reLink    = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	reTag     = regexp.MustCompile(`<[^>]+>`)
	reHeading = regexp.MustCompile(`(?m)^\s{0,3}#{1,6}\s+`)
	reQuote   = regexp.MustCompile(`(?m)^\s{0,3}>\s?`)
	reList    = regexp.MustCompile(`(?m)^\s{0,3}(?:[-*+]|\d+[.)])\s+`)
	reRule    = regexp.MustCompile(`(?m)^\s*(?:[-*_]\s*){3,}$`)
	reSpace   = regexp.MustCompile(`\s+`)
	reNoise   = regexp.MustCompile("[*`~]+")
	reFence   = regexp.MustCompile("(?m)^\\s*(?:```|~~~).*$")
	reTable   = regexp.MustCompile(`(?m)^\s*\|?[\s:|-]+\|[\s:|-]*$`)
)

// PlainText turns Markdown-ish content into a single-line plain-text-ish
// string suitable for list excerpts. It is intentionally lossy: it strips
// common Markdown syntax, keeps the words, and collapses whitespace.
func PlainText(md string) string {
	s := strings.ReplaceAll(md, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = reFence.ReplaceAllString(s, "")
	s = reRule.ReplaceAllString(s, "")
	s = reTable.ReplaceAllString(s, " ")
	s = reImage.ReplaceAllString(s, "$1")
	s = reLink.ReplaceAllString(s, "$1")
	s = reTag.ReplaceAllString(s, " ")
	s = reHeading.ReplaceAllString(s, "")
	s = reQuote.ReplaceAllString(s, "")
	s = reList.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "|", " ")
	s = reNoise.ReplaceAllString(s, "")
	return strings.TrimSpace(reSpace.ReplaceAllString(s, " "))
}

// Excerpt returns up to ExcerptRunes runes of the plain-text form of content.
// A truncated excerpt ends with "…" and still fits within ExcerptRunes runes.
func Excerpt(content string) string {
	return clipExcerpt(PlainText(content))
}

// DocumentExcerpt picks the plain-text projection that matches the canonical
// document content: LaTeX when content_tex is present, legacy Markdown
// otherwise.
func DocumentExcerpt(contentTex, contentMd string) string {
	if strings.TrimSpace(contentTex) != "" {
		return clipExcerpt(extract.StripLatex(contentTex))
	}
	return Excerpt(contentMd)
}

func clipExcerpt(plain string) string {
	plain = strings.TrimSpace(reSpace.ReplaceAllString(plain, " "))
	if utf8.RuneCountInString(plain) <= ExcerptRunes {
		return plain
	}
	runes := []rune(plain)
	return strings.TrimRight(string(runes[:ExcerptRunes-1]), " ") + "…"
}

// FillNow normalises *t to UTC and, when it is the zero time, sets it to the
// current UTC time. Store methods use it for caller-supplied timestamps.
func FillNow(t *time.Time) {
	if t.IsZero() {
		*t = time.Now().UTC()
		return
	}
	*t = t.UTC()
}

// FillNowPtr is FillNow for optional timestamps: nil or zero becomes now.
func FillNowPtr(t **time.Time) {
	if *t == nil || (*t).IsZero() {
		now := time.Now().UTC()
		*t = &now
		return
	}
	utc := (*t).UTC()
	*t = &utc
}

// LoadLocation resolves an IANA timezone name. An empty name means UTC.
// It returns an error for names that are not valid IANA zones.
func LoadLocation(tz string) (*time.Location, error) {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		return time.UTC, nil
	}
	return time.LoadLocation(tz)
}

// DayLabels returns every calendar day label (YYYY-MM-DD) from fromLabel to
// toLabel inclusive in ascending order. Both labels are interpreted in loc.
// If toLabel precedes fromLabel the result is empty. Ranges larger than
// maxDays are truncated defensively.
func DayLabels(fromLabel, toLabel string, loc *time.Location) []string {
	if toLabel < fromLabel {
		return []string{}
	}
	const maxDays = 200000
	out := make([]string, 0, 32)
	cur, err := time.ParseInLocation("2006-01-02 15:04", fromLabel+" 12:00", loc)
	if err != nil {
		return out
	}
	end, err := time.ParseInLocation("2006-01-02 15:04", toLabel+" 12:00", loc)
	if err != nil {
		return out
	}
	for i := 0; i < maxDays; i++ {
		out = append(out, cur.Format("2006-01-02"))
		if cur.Equal(end) || cur.After(end) {
			break
		}
		cur = cur.AddDate(0, 0, 1)
	}
	return out
}

// FillDaily expands grouped daily rows into a continuous ascending slice from
// fromLabel to toLabel inclusive, inserting zero rows for missing days.
// byDay is keyed by YYYY-MM-DD label; its Date field is overwritten.
func FillDaily(fromLabel, toLabel string, loc *time.Location, byDay map[string]domain.DailyUsage) []domain.DailyUsage {
	labels := DayLabels(fromLabel, toLabel, loc)
	out := make([]domain.DailyUsage, 0, len(labels))
	for _, label := range labels {
		d, ok := byDay[label]
		if !ok {
			d = domain.DailyUsage{}
		}
		d.Date = label
		out = append(out, d)
	}
	return out
}

// DayLabel returns the YYYY-MM-DD label of t in loc.
func DayLabel(t time.Time, loc *time.Location) string {
	return t.In(loc).Format("2006-01-02")
}

// UsageRange derives the inclusive From/To labels for the half-open usage
// range [from, to): From is from in loc and To is (to - 1ns) in loc.
func UsageRange(from, to time.Time, loc *time.Location) (fromLabel, toLabel string) {
	return DayLabel(from, loc), DayLabel(to.Add(-time.Nanosecond), loc)
}
