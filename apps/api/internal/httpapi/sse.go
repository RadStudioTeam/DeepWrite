package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
)

// SSEWriter emits Server-Sent Events. Events are written as
//
//	event: <name>\ndata: <json>\n\n
//
// Write errors (usually a disconnected client) are returned to the caller so
// generation can stop and the run can be finalized.
type SSEWriter struct {
	c       *gin.Context
	flusher http.Flusher
	closed  bool
}

// NewSSEWriter sets SSE headers and returns a writer. It fails if the
// underlying ResponseWriter cannot flush.
func NewSSEWriter(c *gin.Context) (*SSEWriter, error) {
	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		return nil, fmt.Errorf("streaming unsupported by response writer")
	}
	h := c.Writer.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	c.Writer.WriteHeader(http.StatusOK)
	flusher.Flush()
	return &SSEWriter{c: c, flusher: flusher}, nil
}

// Event writes one named event with a JSON payload and flushes it.
func (s *SSEWriter) Event(name string, payload any) error {
	if s == nil || s.closed {
		return fmt.Errorf("sse stream closed")
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(s.c.Writer, "event: %s\ndata: %s\n\n", name, data); err != nil {
		s.closed = true
		return err
	}
	s.flusher.Flush()
	return nil
}

// Closed reports whether a previous write failed.
func (s *SSEWriter) Closed() bool { return s == nil || s.closed }

// Comment writes a keep-alive comment. Useful for long upstream calls.
func (s *SSEWriter) Comment(text string) error {
	if s == nil || s.closed {
		return fmt.Errorf("sse stream closed")
	}
	if _, err := fmt.Fprintf(s.c.Writer, ": %s\n\n", text); err != nil {
		s.closed = true
		return err
	}
	s.flusher.Flush()
	return nil
}
