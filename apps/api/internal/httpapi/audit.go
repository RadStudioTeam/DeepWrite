package httpapi

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"deepwrite/api/internal/domain"
)

// audit records a governance event. It is best effort: a failed audit write is
// logged and never blocks the user's operation. Callers pass only metadata
// that is safe to persist (names, roles, emails) — never secrets, OTPs,
// document bodies or prompts.
func (s *Server) audit(c *gin.Context, info AuthInfo, spaceID, action, resourceType, resourceID string, metadata map[string]any) {
	if s.store == nil {
		return
	}
	entry := &domain.AuditLog{
		ID:           uuid.NewString(),
		SpaceID:      spaceID,
		UserID:       info.UserID,
		UserEmail:    info.Email,
		Action:       action,
		ResourceType: resourceType,
		ResourceID:   resourceID,
		Metadata:     metadata,
		IP:           auditIP(c.ClientIP()),
		CreatedAt:    time.Now().UTC(),
	}
	if err := s.store.CreateAuditLog(c.Request.Context(), entry); err != nil {
		s.logger.Warn("audit log write failed",
			"request_id", RequestID(c),
			"action", action,
			"space_id", spaceID,
			"error", err,
		)
	}
}

// handleAuditLogs serves GET /audit-logs for owners and admins of the active
// space, newest first. Plain members get 403.
func (s *Server) handleAuditLogs(c *gin.Context) {
	info, ok := MustAuth(c)
	if !ok {
		return
	}
	if info.Role != domain.RoleOwner && info.Role != domain.RoleAdmin {
		WriteError(c, Forbidden("只有空间所有者或管理员可以查看审计日志"))
		return
	}
	limit, offset := Pagination(c)
	logs, total, err := s.store.ListAuditLogs(c.Request.Context(), info.SpaceID, limit, offset)
	if err != nil {
		WriteError(c, Internal(err))
		return
	}
	if logs == nil {
		logs = []domain.AuditLog{}
	}
	JSON(c, http.StatusOK, List{Items: logs, Total: total, Limit: limit, Offset: offset})
}
