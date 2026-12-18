package aiapi

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/httpapi"
	"deepwrite/api/internal/service/writing"
)

// auth returns the authenticated principal or writes a 401.
func (m *Module) auth(c *gin.Context) (httpapi.AuthInfo, bool) {
	info, ok := httpapi.CurrentAuth(c)
	if !ok {
		httpapi.WriteError(c, httpapi.Unauthorized(""))
		return info, false
	}
	return info, true
}

// badRequest writes a 400 validation_error, attaching the field name when set.
func badRequest(c *gin.Context, field, message string) {
	e := httpapi.BadRequest(message)
	if field != "" {
		e.Details = map[string]any{"field": field}
	}
	httpapi.WriteError(c, e)
}

// traceID returns the request id (used as run.trace_id) and guarantees the
// response carries X-Request-ID even when the core middleware did not run
// (unit tests mount the module directly).
func traceID(c *gin.Context) string {
	if id := httpapi.RequestID(c); id != "" {
		return id
	}
	id := "req_" + uuid.NewString()
	c.Header("X-Request-ID", id)
	return id
}

// writeServiceError maps service-layer errors to the HTTP envelope. Writing
// validation errors become 400 validation_error; everything else falls through
// to the shared mapper (domain sentinels, APIError, hidden internal errors).
func (m *Module) writeServiceError(c *gin.Context, err error) {
	if err == nil {
		return
	}
	if writing.IsValidation(err) {
		httpapi.WriteError(c, httpapi.BadRequest(err.Error()))
		return
	}
	var ve *validationError
	if errors.As(err, &ve) {
		badRequest(c, ve.Field, ve.Message)
		return
	}
	httpapi.WriteError(c, err)
}

// validationError is a small field-aware validation error for handlers.
type validationError struct {
	Field   string
	Message string
}

func (e *validationError) Error() string { return e.Message }

func fieldError(field, message string) error {
	return &validationError{Field: field, Message: message}
}

// audit records an audit log entry. Failures never break the request; audit
// metadata must never contain prompts, document bodies or secrets.
func (m *Module) audit(c *gin.Context, auth httpapi.AuthInfo, action, resourceType, resourceID string, metadata map[string]any) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 3*time.Second)
	defer cancel()
	entry := &domain.AuditLog{
		ID:           uuid.NewString(),
		SpaceID:      auth.SpaceID,
		UserID:       auth.UserID,
		Action:       action,
		ResourceType: resourceType,
		ResourceID:   resourceID,
		Metadata:     metadata,
		IP:           c.ClientIP(),
		CreatedAt:    time.Now().UTC(),
	}
	if err := m.store.CreateAuditLog(ctx, entry); err != nil {
		m.logger.Warn("audit log write failed", "action", action, "error", err)
	}
}

// normalizeContentJSON validates an optional content_json value. Absent
// (nil) and literal null both mean "no editor state" and are stored as nil so
// the document serializes `"content_json": null`.
func normalizeContentJSON(raw json.RawMessage, maxBytes int) (json.RawMessage, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	if len(raw) > maxBytes {
		return nil, fieldError("content_json", "编辑器内容过大")
	}
	if !json.Valid([]byte(trimmed)) {
		return nil, fieldError("content_json", "content_json 不是合法的 JSON")
	}
	return json.RawMessage(trimmed), nil
}

// validateTitle trims and validates a 1–160 character title.
func validateTitle(field, raw string) (string, error) {
	title := strings.TrimSpace(raw)
	if title == "" {
		return "", fieldError(field, "标题不能为空")
	}
	if utf8.RuneCountInString(title) > 160 {
		return "", fieldError(field, "标题不能超过 160 个字符")
	}
	return title, nil
}

// sanitizeFilename turns a title into a safe download filename (no path
// separators or control characters).
func sanitizeFilename(title string) string {
	s := strings.TrimSpace(title)
	if i := strings.LastIndexAny(s, `/\`); i >= 0 {
		s = s[i+1:]
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 0x20 || r == 0x7f:
			continue
		case strings.ContainsRune(`"*?<>|:;`, r):
			continue
		default:
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	if utf8.RuneCountInString(out) > 80 {
		out = string([]rune(out)[:80])
	}
	return out
}

// contentDisposition builds an attachment header with an ASCII fallback and an
// RFC 5987 UTF-8 filename* so Chinese titles download correctly.
func contentDisposition(title, ext string) string {
	base := sanitizeFilename(title)
	if base == "" {
		base = "document"
	}
	ascii := "document"
	ok := true
	for _, r := range base {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' {
			ok = false
			break
		}
	}
	if ok {
		ascii = base
	}
	return `attachment; filename="` + ascii + "." + ext + `"; filename*=UTF-8''` + rfc5987Escape(base+"."+ext)
}

// rfc5987Escape percent-encodes a UTF-8 string for the filename* parameter.
func rfc5987Escape(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch >= 'a' && ch <= 'z', ch >= 'A' && ch <= 'Z', ch >= '0' && ch <= '9':
			b.WriteByte(ch)
		case strings.ContainsRune("!#$&+-.^_`|~", rune(ch)):
			b.WriteByte(ch)
		default:
			b.WriteByte('%')
			b.WriteByte(hex[ch>>4])
			b.WriteByte(hex[ch&0x0f])
		}
	}
	return b.String()
}

// nowUTC is a tiny helper to keep timestamps consistent in tests and handlers.
func nowUTC() time.Time { return time.Now().UTC() }
