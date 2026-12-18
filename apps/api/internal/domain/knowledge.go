package domain

import "time"

const (
	SourceTypeFile = "file"
	SourceTypeURL  = "url"
	SourceTypeNote = "note"

	SourcePending    = "pending"
	SourceProcessing = "processing"
	SourceReady      = "ready"
	SourceFailed     = "failed"
)

type KnowledgeBase struct {
	ID          string    `json:"id"`
	SpaceID     string    `json:"space_id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	SourceCount int       `json:"source_count"`
	ChunkCount  int       `json:"chunk_count"`
	CreatedBy   string    `json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Source is one imported item inside a knowledge base. URI is a storage key
// for files, the URL for web pages, and empty for notes. It is never a
// filesystem path; signed access is not exposed in the MVP.
type Source struct {
	ID         string    `json:"id"`
	KBID       string    `json:"kb_id"`
	SpaceID    string    `json:"space_id"`
	Type       string    `json:"type"`
	Title      string    `json:"title"`
	URI        string    `json:"uri"`
	Status     string    `json:"status"`
	Error      string    `json:"error"`
	MimeType   string    `json:"mime_type"`
	SizeBytes  int64     `json:"size_bytes"`
	ChunkCount int       `json:"chunk_count"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// Chunk is one retrieval unit. Embedding is never serialized. SourceTitle,
// SourceType and SourceURI are joined read-only fields populated by search.
type Chunk struct {
	ID          string    `json:"-"`
	KBID        string    `json:"-"`
	SourceID    string    `json:"source_id"`
	SpaceID     string    `json:"-"`
	Ordinal     int       `json:"ordinal"`
	Content     string    `json:"content"`
	TokenCount  int       `json:"token_count"`
	Embedding   []float32 `json:"-"`
	SourceTitle string    `json:"source_title,omitempty"`
	SourceType  string    `json:"-"`
	SourceURI   string    `json:"-"`
	Score       float64   `json:"score,omitempty"`
}

// RetrievedChunk is the API-facing retrieval result.
type RetrievedChunk struct {
	ChunkID     string  `json:"chunk_id"`
	SourceID    string  `json:"source_id"`
	SourceTitle string  `json:"source_title"`
	Ordinal     int     `json:"ordinal"`
	Content     string  `json:"content"`
	Score       float64 `json:"score"`
	URL         string  `json:"url,omitempty"`
}
