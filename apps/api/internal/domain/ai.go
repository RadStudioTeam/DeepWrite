package domain

import (
	"encoding/json"
	"time"
)

const (
	RoleUser      = "user"
	RoleAssistant = "assistant"

	RunKindCompose = "compose"
	RunKindChat    = "chat"
	RunKindIngest  = "ingest"

	RunRunning   = "running"
	RunSucceeded = "succeeded"
	RunFailed    = "failed"
	RunCancelled = "cancelled"
)

// Citation is a numbered source reference returned alongside generated text.
type Citation struct {
	Index       int    `json:"index"`
	SourceID    string `json:"source_id,omitempty"`
	SourceTitle string `json:"source_title"`
	ChunkID     string `json:"chunk_id,omitempty"`
	URL         string `json:"url,omitempty"`
	Excerpt     string `json:"excerpt,omitempty"`
}

type Conversation struct {
	ID           string    `json:"id"`
	SpaceID      string    `json:"space_id"`
	UserID       string    `json:"user_id"`
	Title        string    `json:"title"`
	MessageCount int       `json:"message_count"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type Message struct {
	ID             string     `json:"id"`
	ConversationID string     `json:"conversation_id"`
	Role           string     `json:"role"`
	Content        string     `json:"content"`
	Citations      []Citation `json:"citations"`
	RunID          string     `json:"run_id,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
}

// TraceSpan records one phase of a run (retrieval, generation, persistence…)
// relative to the start of the run, used for audit/replay.
type TraceSpan struct {
	Name          string         `json:"name"`
	StartOffsetMS int64          `json:"start_offset_ms"`
	DurationMS    int64          `json:"duration_ms"`
	Attributes    map[string]any `json:"attributes,omitempty"`
}

type Run struct {
	ID               string          `json:"id"`
	SpaceID          string          `json:"space_id"`
	UserID           string          `json:"user_id"`
	Kind             string          `json:"kind"`
	Status           string          `json:"status"`
	Provider         string          `json:"provider"`
	Model            string          `json:"model"`
	PromptTokens     int             `json:"prompt_tokens"`
	CompletionTokens int             `json:"completion_tokens"`
	TotalTokens      int             `json:"total_tokens"`
	CostMicros       int64           `json:"cost_micros"`
	LatencyMS        int64           `json:"latency_ms"`
	TraceID          string          `json:"trace_id"`
	InputSnapshot    json.RawMessage `json:"input_snapshot,omitempty"`
	OutputSnapshot   json.RawMessage `json:"output_snapshot,omitempty"`
	Trace            []TraceSpan     `json:"trace,omitempty"`
	Error            string          `json:"error,omitempty"`
	DocumentID       string          `json:"document_id,omitempty"`
	ConversationID   string          `json:"conversation_id,omitempty"`
	CreatedAt        time.Time       `json:"created_at"`
	FinishedAt       *time.Time      `json:"finished_at,omitempty"`
}

// RunSummary is the list view of a Run (no snapshots/trace).
type RunSummary struct {
	ID               string    `json:"id"`
	Kind             string    `json:"kind"`
	Status           string    `json:"status"`
	Provider         string    `json:"provider"`
	Model            string    `json:"model"`
	PromptTokens     int       `json:"prompt_tokens"`
	CompletionTokens int       `json:"completion_tokens"`
	TotalTokens      int       `json:"total_tokens"`
	CostMicros       int64     `json:"cost_micros"`
	LatencyMS        int64     `json:"latency_ms"`
	Error            string    `json:"error,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
}

// UsageRecord is one billed event. Embedding events created by ingestion carry
// the ingest run's id so that one run counts once in summaries.
type UsageRecord struct {
	ID               string    `json:"id"`
	SpaceID          string    `json:"space_id"`
	UserID           string    `json:"user_id"`
	RunID            string    `json:"run_id"`
	Kind             string    `json:"kind"`
	Provider         string    `json:"provider"`
	Model            string    `json:"model"`
	PromptTokens     int       `json:"prompt_tokens"`
	CompletionTokens int       `json:"completion_tokens"`
	TotalTokens      int       `json:"total_tokens"`
	CostMicros       int64     `json:"cost_micros"`
	CreatedAt        time.Time `json:"created_at"`
}

type DailyUsage struct {
	Date             string `json:"date"`
	PromptTokens     int    `json:"prompt_tokens"`
	CompletionTokens int    `json:"completion_tokens"`
	TotalTokens      int    `json:"total_tokens"`
	CostMicros       int64  `json:"cost_micros"`
	Runs             int    `json:"runs"`
}

// UsageSummary aggregates billing_usage for a space and time range. Runs is the
// count of distinct non-empty run ids attached to usage records.
type UsageSummary struct {
	From             string       `json:"from"`
	To               string       `json:"to"`
	PromptTokens     int          `json:"prompt_tokens"`
	CompletionTokens int          `json:"completion_tokens"`
	TotalTokens      int          `json:"total_tokens"`
	CostMicros       int64        `json:"cost_micros"`
	Runs             int          `json:"runs"`
	Daily            []DailyUsage `json:"daily"`
}

type AuditLog struct {
	ID           string         `json:"id"`
	SpaceID      string         `json:"space_id"`
	UserID       string         `json:"user_id"`
	UserEmail    string         `json:"user_email,omitempty"`
	Action       string         `json:"action"`
	ResourceType string         `json:"resource_type"`
	ResourceID   string         `json:"resource_id"`
	Metadata     map[string]any `json:"metadata,omitempty"`
	IP           string         `json:"ip"`
	CreatedAt    time.Time      `json:"created_at"`
}
