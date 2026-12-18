package extract

import (
	"strings"
	"unicode"
)

// Chunking limits (API.md: ≈900 characters with 120 overlap).
const (
	ChunkSize    = 900
	ChunkOverlap = 120
)

// Chunk splits normalized text into overlapping chunks of at most size runes,
// preferring paragraph/sentence boundaries. Consecutive chunks share up to
// overlap runes of trailing context. size and overlap are clamped to sane
// values; overlap must be smaller than size.
func Chunk(text string, size, overlap int) []string {
	text = Normalize(text)
	if strings.TrimSpace(text) == "" {
		return nil
	}
	if size <= 0 {
		size = ChunkSize
	}
	if overlap < 0 {
		overlap = 0
	}
	if overlap >= size {
		overlap = size / 4
	}
	maxUnit := size - overlap
	if maxUnit <= 0 {
		maxUnit = size
	}
	units := splitUnits(text, maxUnit)

	chunks := make([]string, 0, 8)
	var cur []rune
	hasContent := false
	flush := func() {
		chunk := strings.TrimSpace(string(cur))
		if chunk == "" {
			return
		}
		chunks = append(chunks, chunk)
	}
	for _, unit := range units {
		ur := []rune(unit)
		if len(ur) == 0 {
			continue
		}
		if hasContent && len(cur)+len(ur) > size {
			flush()
			cur = overlapTail(cur, overlap)
			hasContent = false
		}
		cur = append(cur, ur...)
		hasContent = true
	}
	if hasContent {
		flush()
	}
	return chunks
}

// overlapTail returns up to n trailing runes of cur, without leading
// whitespace, suitable as the prefix of the next chunk.
func overlapTail(cur []rune, n int) []rune {
	if n <= 0 || len(cur) == 0 {
		return nil
	}
	if n > len(cur) {
		n = len(cur)
	}
	tail := cur[len(cur)-n:]
	for len(tail) > 0 && unicode.IsSpace(tail[0]) {
		tail = tail[1:]
	}
	out := make([]rune, len(tail))
	copy(out, tail)
	return out
}

// splitUnits breaks text into sentence-sized units that keep their trailing
// whitespace, then further splits units longer than maxUnit into fixed-size
// pieces. Concatenating all units reproduces the input.
func splitUnits(text string, maxUnit int) []string {
	runes := []rune(text)
	units := make([]string, 0, len(runes)/40+8)
	start := 0
	for i := 0; i < len(runes); i++ {
		if !isSentenceEnd(runes, i) {
			continue
		}
		j := i + 1
		// Keep closing quotes/brackets attached to the sentence.
		for j < len(runes) && isClosing(runes[j]) {
			j++
		}
		// Keep trailing whitespace with this unit.
		for j < len(runes) && unicode.IsSpace(runes[j]) {
			j++
		}
		units = append(units, string(runes[start:j]))
		start = j
		i = j - 1
	}
	if start < len(runes) {
		units = append(units, string(runes[start:]))
	}

	// Split any unit that is too long for one chunk segment.
	out := make([]string, 0, len(units))
	for _, u := range units {
		ur := []rune(u)
		for len(ur) > maxUnit {
			out = append(out, string(ur[:maxUnit]))
			ur = ur[maxUnit:]
		}
		if len(ur) > 0 {
			out = append(out, string(ur))
		}
	}
	return out
}

func isClosing(r rune) bool {
	switch r {
	case '”', '’', '」', '』', '）', ')', '】', '》', '"', '\'', ']':
		return true
	}
	return false
}

func isSentenceEnd(runes []rune, i int) bool {
	r := runes[i]
	switch r {
	case '。', '！', '？', '!', '?', '；', ';', '…', '\n':
		return true
	case '.':
		// Do not split decimals ("3.14"), enumerations ("1. ") or ellipses.
		if i > 0 && unicode.IsDigit(runes[i-1]) {
			return false
		}
		if i+1 < len(runes) {
			n := runes[i+1]
			if unicode.IsDigit(n) || n == '.' {
				return false
			}
			if !unicode.IsSpace(n) && !isClosing(n) {
				return false
			}
		}
		return true
	}
	return false
}
