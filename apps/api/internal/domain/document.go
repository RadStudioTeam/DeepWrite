package domain

import (
	"encoding/json"
	"time"
)

// Document is the canonical structured content: LaTeX (content_tex) is the
// canonical editor format. Legacy documents created before the LaTeX editor
// carry Markdown in content_md instead; content_json is a legacy optional
// editor-state blob kept for older clients.
type Document struct {
	ID          string          `json:"id"`
	SpaceID     string          `json:"space_id"`
	Title       string          `json:"title"`
	ContentMD   string          `json:"content_md"`
	ContentTex  string          `json:"content_tex"`
	ContentJSON json.RawMessage `json:"content_json"`
	WordCount   int             `json:"word_count"`
	Version     int             `json:"version"`
	CreatedBy   string          `json:"created_by"`
	UpdatedBy   string          `json:"updated_by"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

type DocumentSummary struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Excerpt   string    `json:"excerpt"`
	WordCount int       `json:"word_count"`
	Version   int       `json:"version"`
	CreatedBy string    `json:"created_by"`
	UpdatedAt time.Time `json:"updated_at"`
	CreatedAt time.Time `json:"created_at"`
}

type DocumentVersion struct {
	DocumentID  string          `json:"document_id"`
	Version     int             `json:"version"`
	Title       string          `json:"title"`
	ContentMD   string          `json:"content_md"`
	ContentTex  string          `json:"content_tex"`
	ContentJSON json.RawMessage `json:"content_json"`
	WordCount   int             `json:"word_count"`
	Label       string          `json:"label"`
	CreatedBy   string          `json:"created_by"`
	CreatedAt   time.Time       `json:"created_at"`
}

type DocumentVersionSummary struct {
	DocumentID string    `json:"document_id"`
	Version    int       `json:"version"`
	Title      string    `json:"title"`
	Label      string    `json:"label"`
	WordCount  int       `json:"word_count"`
	CreatedBy  string    `json:"created_by"`
	CreatedAt  time.Time `json:"created_at"`
}
