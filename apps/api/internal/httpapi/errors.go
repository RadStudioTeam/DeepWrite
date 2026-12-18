package httpapi

import (
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/service/auth"
)

// validationError is BadRequest with structured details (for example
// {"field":"email"}).
func validationError(message string, details any) *APIError {
	e := BadRequest(message)
	e.Details = details
	return e
}

// writeServiceError maps an auth-service error onto the API envelope. Any
// other error goes through WriteError's usual mapping (domain sentinels,
// *APIError, or a sanitized 500).
func writeServiceError(c *gin.Context, err error) {
	var ae *auth.Error
	if errors.As(err, &ae) {
		WriteError(c, &APIError{
			Status:     ae.Status,
			Code:       ae.Code,
			Message:    ae.Message,
			Details:    ae.Details,
			RetryAfter: ae.RetryAfter,
			Err:        ae.Err,
		})
		return
	}
	WriteError(c, err)
}

// normalizeSpaceName trims and validates a space name: 1–80 characters and no
// control characters. Personal-space auto-names and team names share this
// rule.
func normalizeSpaceName(raw string) (string, *APIError) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", validationError("请输入空间名称", map[string]any{"field": "name"})
	}
	if utf8.RuneCountInString(name) > 80 {
		return "", validationError("空间名称不能超过 80 个字符", map[string]any{"field": "name"})
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return "", validationError("空间名称包含无效字符", map[string]any{"field": "name"})
		}
	}
	return name, nil
}

// requireActiveSpace loads the authenticated principal and enforces the tenant
// boundary: the {id} path parameter must equal the access token's active space.
// A mismatch is reported as 404 so callers cannot probe other spaces.
func requireActiveSpace(c *gin.Context) (AuthInfo, bool) {
	info, ok := MustAuth(c)
	if !ok {
		return AuthInfo{}, false
	}
	if c.Param("id") != info.SpaceID {
		WriteError(c, NotFound(""))
		return AuthInfo{}, false
	}
	return info, true
}

// requireRole writes 403 unless the caller's current role is one of allowed.
func requireRole(c *gin.Context, info AuthInfo, allowed ...string) bool {
	for _, role := range allowed {
		if info.Role == role {
			return true
		}
	}
	WriteError(c, Forbidden(""))
	return false
}

// truncateString bounds a string to max runes (used for IPs in audit rows).
func truncateString(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

// auditIP normalizes the client IP recorded in audit rows. It is never a
// secret; control characters and excessive length are stripped.
func auditIP(raw string) string {
	ip := strings.TrimSpace(raw)
	if ip == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range ip {
		if r < 0x20 || r == 0x7f || r == ' ' {
			continue
		}
		b.WriteRune(r)
		if b.Len() >= 64 {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

// memberRole validates the role values accepted by the member endpoints.
func memberRole(raw string, allowEmpty bool) (string, *APIError) {
	role := strings.ToLower(strings.TrimSpace(raw))
	if role == "" && allowEmpty {
		return domain.RoleMember, nil
	}
	switch role {
	case domain.RoleMember, domain.RoleAdmin:
		return role, nil
	default:
		return "", validationError("角色无效，只能为 member 或 admin", map[string]any{"field": "role"})
	}
}

// isOwnerOrAdmin reports whether a role may manage a space and its members.
func isOwnerOrAdmin(role string) bool {
	return role == domain.RoleOwner || role == domain.RoleAdmin
}
