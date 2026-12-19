package references

import (
	"strings"
	"testing"

	"deepwrite/api/internal/domain"
)

func TestNormalizeDOI(t *testing.T) {
	okCases := map[string]string{
		"10.1000/xyz":                   "10.1000/xyz",
		"  10.1000/xyz. ":               "10.1000/xyz",
		"doi:10.1000/xyz":               "10.1000/xyz",
		"DOI: 10.1000/xyz":              "10.1000/xyz",
		"https://doi.org/10.1000/xyz":   "10.1000/xyz",
		"http://dx.doi.org/10.1000/xyz": "10.1000/xyz",
	}
	for in, want := range okCases {
		got, err := NormalizeDOI(in)
		if err != nil || got != want {
			t.Fatalf("NormalizeDOI(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "   ", "abc", "11.1000/xyz", "10.12/xyz", "10.1000/xy z", "10.1000/xyz\x00", "10.1000/" + strings.Repeat("a", 300)} {
		if _, err := NormalizeDOI(bad); err == nil {
			t.Fatalf("NormalizeDOI(%q) succeeded, want error", bad)
		}
	}
}

func TestSuggestCitationKey(t *testing.T) {
	cases := []struct {
		ref  domain.Reference
		want string
	}{
		{domain.Reference{Authors: []domain.ReferenceAuthor{{Family: "Smith", Given: "John"}}, Year: "2024"}, "smith2024"},
		{domain.Reference{Authors: []domain.ReferenceAuthor{{Family: "张三"}}, Year: "2023"}, "张三2023"},
		{domain.Reference{Authors: []domain.ReferenceAuthor{{Literal: "World Health Organization"}}, Year: "2022-05"}, "worldhealthorganization2022"},
		{domain.Reference{Title: "Attention Is All You Need", Year: "2017"}, "attentionisa2017"},
		{domain.Reference{Title: "???", Year: ""}, "ref"},
	}
	for _, tc := range cases {
		got := SuggestCitationKey(tc.ref)
		if got != tc.want {
			t.Fatalf("SuggestCitationKey(%+v) = %q, want %q", tc.ref, got, tc.want)
		}
	}
	if got := SuggestCitationKey(domain.Reference{Authors: []domain.ReferenceAuthor{{Family: "Smith"}}, Year: "2024", Title: ""}); len([]rune(got)) > 64 {
		t.Fatalf("key too long: %q", got)
	}
}

func TestUniqueCitationKey(t *testing.T) {
	taken := map[string]bool{"smith2024": true}
	if got := UniqueCitationKey("Smith2024", taken); got != "Smith2024a" {
		t.Fatalf("collision = %q, want Smith2024a", got)
	}
	if got := UniqueCitationKey("lee2023", taken); got != "lee2023" {
		t.Fatalf("free key = %q", got)
	}
	taken["smith2024a"] = true
	taken["smith2024b"] = true
	if got := UniqueCitationKey("smith2024", taken); got != "smith2024c" {
		t.Fatalf("sequence = %q, want smith2024c", got)
	}
	// Suffix respects the 64-rune key cap.
	long := strings.Repeat("a", 64)
	taken[long] = true
	got := UniqueCitationKey(long, taken)
	if len([]rune(got)) > 64 || got == long {
		t.Fatalf("truncated unique key = %q (%d runes)", got, len([]rune(got)))
	}
}
