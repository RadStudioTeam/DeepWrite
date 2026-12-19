package domain

import "time"

// Reference types (normalized subset shared by BibTeX and CSL-JSON).
const (
	ReferenceTypeArticle       = "article"
	ReferenceTypeBook          = "book"
	ReferenceTypeInProceedings = "inproceedings"
	ReferenceTypeInCollection  = "incollection"
	ReferenceTypeThesis        = "thesis"
	ReferenceTypeReport        = "report"
	ReferenceTypeMisc          = "misc"
)

// ValidReferenceType reports whether t is one of the normalized reference types.
func ValidReferenceType(t string) bool {
	switch t {
	case ReferenceTypeArticle, ReferenceTypeBook, ReferenceTypeInProceedings,
		ReferenceTypeInCollection, ReferenceTypeThesis, ReferenceTypeReport, ReferenceTypeMisc:
		return true
	default:
		return false
	}
}

// ReferenceAuthor is one author/editor name. Western names use Family + Given;
// organizations or names without a split use Literal.
type ReferenceAuthor struct {
	Family  string `json:"family"`
	Given   string `json:"given,omitempty"`
	Literal string `json:"literal,omitempty"`
}

// Reference is a bibliographic entry in a space's reference library. It is
// cited with \cite{Key}; the key is unique per space (case-insensitive).
type Reference struct {
	ID             string            `json:"id"`
	SpaceID        string            `json:"space_id"`
	Key            string            `json:"key"`
	Type           string            `json:"type"`
	Title          string            `json:"title"`
	Authors        []ReferenceAuthor `json:"authors"`
	Editors        []ReferenceAuthor `json:"editors"`
	Year           string            `json:"year"`
	ContainerTitle string            `json:"container_title"`
	Publisher      string            `json:"publisher"`
	PublisherPlace string            `json:"publisher_place"`
	Institution    string            `json:"institution"`
	Volume         string            `json:"volume"`
	Issue          string            `json:"issue"`
	Pages          string            `json:"pages"`
	Edition        string            `json:"edition"`
	DOI            string            `json:"doi"`
	URL            string            `json:"url"`
	ISBN           string            `json:"isbn"`
	Note           string            `json:"note"`
	CreatedBy      string            `json:"created_by"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
}
