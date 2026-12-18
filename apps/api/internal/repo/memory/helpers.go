package memory

import (
	"bytes"
	"encoding/json"
	"fmt"

	"deepwrite/api/internal/domain"
)

// normRaw validates and normalises a caller-provided JSON document. Empty input
// and the JSON literal null both mean SQL NULL (nil), matching what the
// Postgres jsonb round-trip returns. The returned slice is a defensive copy.
func normRaw(raw json.RawMessage) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	if !json.Valid(trimmed) {
		return nil, fmt.Errorf("memory: invalid JSON value")
	}
	out := make(json.RawMessage, len(trimmed))
	copy(out, trimmed)
	return out, nil
}

func cloneRaw(raw json.RawMessage) json.RawMessage {
	if raw == nil {
		return nil
	}
	out := make(json.RawMessage, len(raw))
	copy(out, raw)
	return out
}

// cloneDocument returns a defensive copy of a document.
func cloneDocument(d *domain.Document) *domain.Document {
	if d == nil {
		return nil
	}
	c := *d
	c.ContentJSON = cloneRaw(d.ContentJSON)
	return &c
}

func cloneVersion(v *domain.DocumentVersion) *domain.DocumentVersion {
	if v == nil {
		return nil
	}
	c := *v
	c.ContentJSON = cloneRaw(v.ContentJSON)
	return &c
}

func cloneKB(kb *domain.KnowledgeBase) *domain.KnowledgeBase {
	if kb == nil {
		return nil
	}
	c := *kb
	return &c
}

func cloneSource(src *domain.Source) *domain.Source {
	if src == nil {
		return nil
	}
	c := *src
	return &c
}

func cloneChunk(ch *domain.Chunk) *domain.Chunk {
	if ch == nil {
		return nil
	}
	c := *ch
	if ch.Embedding != nil {
		c.Embedding = make([]float32, len(ch.Embedding))
		copy(c.Embedding, ch.Embedding)
	}
	return &c
}

func cloneConversation(c *domain.Conversation) *domain.Conversation {
	if c == nil {
		return nil
	}
	cp := *c
	return &cp
}

// normCitations returns a non-nil defensive copy. Citations are always stored
// and returned as a JSON array (never null).
func normCitations(in []domain.Citation) []domain.Citation {
	out := make([]domain.Citation, len(in))
	copy(out, in)
	return out
}

func cloneMessage(m *domain.Message) *domain.Message {
	if m == nil {
		return nil
	}
	c := *m
	c.Citations = normCitations(m.Citations)
	return &c
}

// normTrace round-trips spans through JSON so the in-memory representation
// matches a Postgres jsonb round-trip (notably map numbers become float64).
// An empty trace is stored as nil (SQL NULL).
func normTrace(in []domain.TraceSpan) ([]domain.TraceSpan, error) {
	if len(in) == 0 {
		return nil, nil
	}
	b, err := json.Marshal(in)
	if err != nil {
		return nil, fmt.Errorf("memory: encode trace: %w", err)
	}
	var out []domain.TraceSpan
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("memory: decode trace: %w", err)
	}
	return out, nil
}

func cloneTrace(in []domain.TraceSpan) []domain.TraceSpan {
	if len(in) == 0 {
		return nil
	}
	b, err := json.Marshal(in)
	if err != nil {
		return nil
	}
	var out []domain.TraceSpan
	if err := json.Unmarshal(b, &out); err != nil {
		return nil
	}
	return out
}

// normMetadata round-trips audit metadata through JSON for parity with jsonb.
// Nil and empty maps both become nil (SQL NULL).
func normMetadata(in map[string]any) (map[string]any, error) {
	if len(in) == 0 {
		return nil, nil
	}
	b, err := json.Marshal(in)
	if err != nil {
		return nil, fmt.Errorf("memory: encode metadata: %w", err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("memory: decode metadata: %w", err)
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

func cloneMetadata(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	b, err := json.Marshal(in)
	if err != nil {
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil
	}
	return out
}

func cloneRun(r *domain.Run) *domain.Run {
	if r == nil {
		return nil
	}
	c := *r
	c.InputSnapshot = cloneRaw(r.InputSnapshot)
	c.OutputSnapshot = cloneRaw(r.OutputSnapshot)
	c.Trace = cloneTrace(r.Trace)
	if r.FinishedAt != nil {
		t := r.FinishedAt.UTC()
		c.FinishedAt = &t
	}
	return &c
}

func cloneUsage(u *domain.UsageRecord) *domain.UsageRecord {
	if u == nil {
		return nil
	}
	c := *u
	return &c
}

func cloneAudit(a *domain.AuditLog) *domain.AuditLog {
	if a == nil {
		return nil
	}
	c := *a
	c.Metadata = cloneMetadata(a.Metadata)
	return &c
}
