package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"deepwrite/api/internal/domain"
)

// APIError is an HTTP-aware error. Errors implement error so services can
// return them directly. WriteError maps domain sentinel errors too.
type APIError struct {
	Status     int
	Code       string
	Message    string
	Details    any
	RetryAfter int // seconds, sets Retry-After on 429/503
	Err        error
}

func (e *APIError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Err != nil {
		return e.Message + ": " + e.Err.Error()
	}
	return e.Message
}

func (e *APIError) Unwrap() error { return e.Err }

func NewError(status int, code, message string) *APIError {
	return &APIError{Status: status, Code: code, Message: message}
}

func BadRequest(message string) *APIError {
	return NewError(http.StatusBadRequest, "validation_error", message)
}

func Unauthorized(message string) *APIError {
	if message == "" {
		message = "请先登录"
	}
	return NewError(http.StatusUnauthorized, "unauthenticated", message)
}

func Forbidden(message string) *APIError {
	if message == "" {
		message = "没有权限执行此操作"
	}
	return NewError(http.StatusForbidden, "forbidden", message)
}

func NotFound(message string) *APIError {
	if message == "" {
		message = "资源不存在或已被删除"
	}
	return NewError(http.StatusNotFound, "not_found", message)
}

func Conflict(code, message string) *APIError {
	if code == "" {
		code = "conflict"
	}
	return NewError(http.StatusConflict, code, message)
}

func TooManyRequests(message string, retryAfter int) *APIError {
	return &APIError{Status: http.StatusTooManyRequests, Code: "rate_limited", Message: message, RetryAfter: retryAfter}
}

func QuotaExceeded(message string) *APIError {
	if message == "" {
		message = "本月用量额度已用完，请下月再试或联系管理员"
	}
	return NewError(http.StatusPaymentRequired, "quota_exceeded", message)
}

func Internal(err error) *APIError {
	return &APIError{Status: http.StatusInternalServerError, Code: "internal_error", Message: "服务内部错误，请稍后重试", Err: err}
}

type errorBody struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Details   any    `json:"details,omitempty"`
	RequestID string `json:"request_id,omitempty"`
}

// WriteError writes the standard error envelope. Domain sentinel errors are
// mapped to their HTTP equivalents; unexpected errors are logged and hidden.
func WriteError(c *gin.Context, err error) {
	if err == nil {
		return
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		writeAPIError(c, apiErr)
		return
	}
	switch {
	case errors.Is(err, domain.ErrNotFound):
		writeAPIError(c, NotFound(""))
	case errors.Is(err, domain.ErrConflict):
		writeAPIError(c, Conflict("", "资源已存在或发生冲突"))
	case errors.Is(err, domain.ErrForbidden):
		writeAPIError(c, Forbidden(""))
	default:
		slog.Error("unhandled request error", "request_id", RequestID(c), "error", err)
		writeAPIError(c, Internal(err))
	}
}

func writeAPIError(c *gin.Context, e *APIError) {
	if e.Status == 0 {
		e.Status = http.StatusInternalServerError
	}
	if e.Code == "" {
		e.Code = "error"
	}
	if e.Message == "" {
		e.Message = http.StatusText(e.Status)
	}
	if e.Err != nil && e.Status >= 500 {
		slog.Error("request failed", "request_id", RequestID(c), "code", e.Code, "error", e.Err)
	}
	if e.RetryAfter > 0 {
		c.Header("Retry-After", strconv.Itoa(e.RetryAfter))
	}
	c.AbortWithStatusJSON(e.Status, gin.H{
		"error": errorBody{
			Code:      e.Code,
			Message:   e.Message,
			Details:   e.Details,
			RequestID: RequestID(c),
		},
	})
}

// JSON writes the success envelope with the given status.
func JSON(c *gin.Context, status int, data any) {
	c.JSON(status, gin.H{"data": data})
}

// NoContent ends a request with 204.
func NoContent(c *gin.Context) {
	c.Status(http.StatusNoContent)
}

// List is the standard list payload.
type List struct {
	Items  any `json:"items"`
	Total  int `json:"total"`
	Limit  int `json:"limit"`
	Offset int `json:"offset"`
}

// Pagination returns limit/offset clamped to safe bounds. Invalid values fall
// back to defaults rather than failing the request.
func Pagination(c *gin.Context) (limit, offset int) {
	limit = QueryInt(c, "limit", 50)
	offset = QueryInt(c, "offset", 0)
	if limit <= 0 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

// QueryInt parses an integer query parameter, returning def on error.
func QueryInt(c *gin.Context, key string, def int) int {
	raw := strings.TrimSpace(c.Query(key))
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return n
}

// DecodeJSON decodes a bounded JSON request body. On failure it writes a 400
// response and returns false. Empty bodies are rejected.
func DecodeJSON(c *gin.Context, dst any) bool {
	return DecodeJSONLimit(c, dst, 2<<20)
}

// DecodeJSONLimit is DecodeJSON with a custom maximum body size.
func DecodeJSONLimit(c *gin.Context, dst any, maxBytes int64) bool {
	if c.Request.Body == nil {
		WriteError(c, BadRequest("请求体不能为空"))
		return false
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
	dec := json.NewDecoder(c.Request.Body)
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			WriteError(c, NewError(http.StatusRequestEntityTooLarge, "request_too_large", "请求体过大"))
			return false
		}
		if errors.Is(err, io.EOF) {
			WriteError(c, BadRequest("请求体不能为空"))
			return false
		}
		WriteError(c, BadRequest("请求体不是合法的 JSON"))
		return false
	}
	return true
}

// RoundCostMicros converts a float USD-micro amount to int64 safely.
func RoundCostMicros(v float64) int64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return int64(math.Round(v))
}

// ParseInt parses a positive integer query parameter with bounds. Returns def
// when absent or invalid; clamps to [min,max] when out of range.
func ParseInt(c *gin.Context, key string, def, min, max int) int {
	n := QueryInt(c, key, def)
	if n < min {
		n = min
	}
	if n > max {
		n = max
	}
	return n
}

// helper for request-scoped logger is in context.go.
var _ = slog.Default
