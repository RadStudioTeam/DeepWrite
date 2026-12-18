package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/service/auth"
)

const (
	// maxSpacesPerUser is the MVP per-user space cap (personal + team).
	maxSpacesPerUser = 20
	// spaceBodyLimit bounds the small JSON bodies on space/member endpoints.
	spaceBodyLimit = 16 << 10
	// maxIDLen bounds path ids before they hit the store (UUIDs are 36 chars;
	// tests may use shorter opaque ids).
	maxIDLen = 128
)

// membersResponse is the documented GET /spaces/:id/members payload:
// {items, total} (no pagination in the MVP).
type membersResponse struct {
	Items []domain.Member `json:"items"`
	Total int             `json:"total"`
}

// handleCreateSpace serves POST /spaces: creates a team space owned by the
// caller. The caller's active space does not change. Limit: 20 spaces per user.
func (s *Server) handleCreateSpace(c *gin.Context) {
	info, ok := MustAuth(c)
	if !ok {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if !DecodeJSONLimit(c, &req, spaceBodyLimit) {
		return
	}
	name, aerr := normalizeSpaceName(req.Name)
	if aerr != nil {
		WriteError(c, aerr)
		return
	}
	ctx := c.Request.Context()
	spaces, err := s.store.ListSpacesByUser(ctx, info.UserID)
	if err != nil {
		WriteError(c, Internal(err))
		return
	}
	if len(spaces) >= maxSpacesPerUser {
		// A plan resource limit: docs/API.md maps resource quotas to 402
		// quota_exceeded (conflict is for space/membership conflicts).
		WriteError(c, QuotaExceeded("最多只能创建 20 个空间"))
		return
	}
	now := time.Now().UTC()
	space := &domain.Space{
		ID:        uuid.NewString(),
		Name:      name,
		Kind:      domain.SpaceKindTeam,
		Plan:      domain.PlanFree,
		CreatedBy: info.UserID,
		CreatedAt: now,
	}
	if err := s.store.CreateSpace(ctx, space); err != nil {
		WriteError(c, err)
		return
	}
	membership := &domain.Membership{
		SpaceID:   space.ID,
		UserID:    info.UserID,
		Role:      domain.RoleOwner,
		CreatedAt: now,
	}
	if err := s.store.AddMembership(ctx, membership); err != nil {
		// Store has no atomic "create team space + owner membership" operation;
		// report the failure (and log the orphaned space id) rather than leave
		// the caller with a space they cannot see.
		s.logger.Error("space created without owner membership",
			"request_id", RequestID(c),
			"space_id", space.ID,
			"error", err,
		)
		WriteError(c, Internal(err))
		return
	}
	space.Role = domain.RoleOwner
	s.audit(c, info, space.ID, "space.create", "space", space.ID, map[string]any{"name": name})
	JSON(c, http.StatusCreated, space)
}

// handleUpdateSpace serves PATCH /spaces/:id (owner/admin). Only the name is
// mutable; an omitted name is a no-op that returns the current space.
func (s *Server) handleUpdateSpace(c *gin.Context) {
	info, ok := requireActiveSpace(c)
	if !ok {
		return
	}
	if !requireRole(c, info, domain.RoleOwner, domain.RoleAdmin) {
		return
	}
	var req struct {
		Name *string `json:"name"`
	}
	if !DecodeJSONLimit(c, &req, spaceBodyLimit) {
		return
	}
	ctx := c.Request.Context()
	space, err := s.store.GetSpace(ctx, info.SpaceID)
	if err != nil {
		WriteError(c, err)
		return
	}
	if req.Name == nil {
		space.Role = info.Role
		JSON(c, http.StatusOK, space)
		return
	}
	name, aerr := normalizeSpaceName(*req.Name)
	if aerr != nil {
		WriteError(c, aerr)
		return
	}
	space.Name = name
	space.Role = "" // never persisted; set for the response only
	if err := s.store.UpdateSpace(ctx, space); err != nil {
		WriteError(c, err)
		return
	}
	space.Role = info.Role
	s.audit(c, info, info.SpaceID, "space.update", "space", info.SpaceID, map[string]any{"name": name})
	JSON(c, http.StatusOK, space)
}

// handleListMembers serves GET /spaces/:id/members for any space member.
func (s *Server) handleListMembers(c *gin.Context) {
	info, ok := requireActiveSpace(c)
	if !ok {
		return
	}
	members, err := s.store.ListMembers(c.Request.Context(), info.SpaceID)
	if err != nil {
		WriteError(c, Internal(err))
		return
	}
	if members == nil {
		members = []domain.Member{}
	}
	JSON(c, http.StatusOK, membersResponse{Items: members, Total: len(members)})
}

// handleAddMember serves POST /spaces/:id/members (owner/admin).
//
// Rules: personal spaces have no members; the target user must already have an
// account (404 user_not_found with guidance); only the owner may add admins;
// admins may add plain members; an existing member is a 409 conflict.
func (s *Server) handleAddMember(c *gin.Context) {
	info, ok := requireActiveSpace(c)
	if !ok {
		return
	}
	if !requireRole(c, info, domain.RoleOwner, domain.RoleAdmin) {
		return
	}
	var req struct {
		Email string `json:"email"`
		Role  string `json:"role"`
	}
	if !DecodeJSONLimit(c, &req, spaceBodyLimit) {
		return
	}
	email, err := auth.NormalizeEmail(req.Email)
	if err != nil {
		WriteError(c, validationError("请输入有效的邮箱地址", map[string]any{"field": "email"}))
		return
	}
	role, aerr := memberRole(req.Role, true)
	if aerr != nil {
		WriteError(c, aerr)
		return
	}
	if role == domain.RoleAdmin && info.Role != domain.RoleOwner {
		WriteError(c, Forbidden("只有空间所有者可以添加管理员"))
		return
	}
	ctx := c.Request.Context()
	space, err := s.store.GetSpace(ctx, info.SpaceID)
	if err != nil {
		WriteError(c, err)
		return
	}
	if space.Kind == domain.SpaceKindPersonal {
		WriteError(c, validationError("个人空间不支持成员管理", nil))
		return
	}
	target, err := s.store.GetUserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			WriteError(c, userNotFound())
			return
		}
		WriteError(c, Internal(err))
		return
	}
	if target == nil {
		WriteError(c, userNotFound())
		return
	}
	existing, gerr := s.store.GetMembership(ctx, info.SpaceID, target.ID)
	if gerr != nil && !errors.Is(gerr, domain.ErrNotFound) {
		WriteError(c, Internal(gerr))
		return
	}
	if gerr == nil && existing != nil {
		WriteError(c, Conflict("", "该用户已是空间成员"))
		return
	}
	now := time.Now().UTC()
	membership := &domain.Membership{
		SpaceID:   info.SpaceID,
		UserID:    target.ID,
		Role:      role,
		CreatedAt: now,
	}
	if err := s.store.AddMembership(ctx, membership); err != nil {
		switch {
		case errors.Is(err, domain.ErrConflict):
			WriteError(c, Conflict("", "该用户已是空间成员"))
		case errors.Is(err, domain.ErrForbidden):
			WriteError(c, Forbidden(""))
		case errors.Is(err, domain.ErrNotFound):
			WriteError(c, NotFound(""))
		default:
			WriteError(c, Internal(err))
		}
		return
	}
	member := domain.Member{
		UserID:    target.ID,
		Email:     target.Email,
		Name:      target.Name,
		Role:      role,
		CreatedAt: now,
	}
	s.audit(c, info, info.SpaceID, "member.add", "member", target.ID, map[string]any{
		"email": target.Email,
		"role":  role,
	})
	JSON(c, http.StatusCreated, member)
}

// userNotFound is the documented 404 user_not_found error for adding an email
// that has never signed in.
func userNotFound() *APIError {
	return &APIError{
		Status:  http.StatusNotFound,
		Code:    "user_not_found",
		Message: "该邮箱尚未注册 DeepWrite，请对方先登录一次后再添加",
	}
}

// handleUpdateMember serves PATCH /spaces/:id/members/:user_id. Only the owner
// may change roles; the owner's own role can never be changed. Admins (and
// plain members) get 403; this keeps "only the owner may promote/demote
// admins" airtight.
func (s *Server) handleUpdateMember(c *gin.Context) {
	info, ok := requireActiveSpace(c)
	if !ok {
		return
	}
	if !requireRole(c, info, domain.RoleOwner, domain.RoleAdmin) {
		return
	}
	if info.Role != domain.RoleOwner {
		WriteError(c, Forbidden("只有空间所有者可以调整成员角色"))
		return
	}
	targetID := strings.TrimSpace(c.Param("user_id"))
	if targetID == "" || len(targetID) > maxIDLen {
		WriteError(c, NotFound("成员不存在"))
		return
	}
	var req struct {
		Role string `json:"role"`
	}
	if !DecodeJSONLimit(c, &req, spaceBodyLimit) {
		return
	}
	newRole, aerr := memberRole(req.Role, false)
	if aerr != nil {
		WriteError(c, aerr)
		return
	}
	ctx := c.Request.Context()
	membership, err := s.store.GetMembership(ctx, info.SpaceID, targetID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			WriteError(c, NotFound("成员不存在"))
			return
		}
		WriteError(c, Internal(err))
		return
	}
	if membership == nil {
		WriteError(c, NotFound("成员不存在"))
		return
	}
	if membership.Role == domain.RoleOwner {
		WriteError(c, Forbidden("空间所有者的角色不能变更"))
		return
	}
	changed := membership.Role != newRole
	if changed {
		if err := s.store.UpdateMembershipRole(ctx, info.SpaceID, targetID, newRole); err != nil {
			switch {
			case errors.Is(err, domain.ErrNotFound):
				WriteError(c, NotFound("成员不存在"))
			case errors.Is(err, domain.ErrForbidden):
				WriteError(c, Forbidden("空间所有者的角色不能变更"))
			case errors.Is(err, domain.ErrConflict):
				WriteError(c, Conflict("", "成员角色更新冲突，请重试"))
			default:
				WriteError(c, Internal(err))
			}
			return
		}
	}
	target, err := s.store.GetUserByID(ctx, targetID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			WriteError(c, NotFound("成员不存在"))
			return
		}
		WriteError(c, Internal(err))
		return
	}
	member := domain.Member{
		UserID:    target.ID,
		Email:     target.Email,
		Name:      target.Name,
		Role:      newRole,
		CreatedAt: membership.CreatedAt,
	}
	if changed {
		s.audit(c, info, info.SpaceID, "member.update", "member", targetID, map[string]any{"role": newRole})
	}
	JSON(c, http.StatusOK, member)
}

// handleRemoveMember serves DELETE /spaces/:id/members/:user_id (204).
//
// Rules: the owner can never be removed (so a space always keeps an owner);
// admins may remove plain members only; the owner may remove admins and
// members. Removing a member takes effect immediately because every request
// re-checks membership.
func (s *Server) handleRemoveMember(c *gin.Context) {
	info, ok := requireActiveSpace(c)
	if !ok {
		return
	}
	if !requireRole(c, info, domain.RoleOwner, domain.RoleAdmin) {
		return
	}
	targetID := strings.TrimSpace(c.Param("user_id"))
	if targetID == "" || len(targetID) > maxIDLen {
		WriteError(c, NotFound("成员不存在"))
		return
	}
	ctx := c.Request.Context()
	membership, err := s.store.GetMembership(ctx, info.SpaceID, targetID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			WriteError(c, NotFound("成员不存在"))
			return
		}
		WriteError(c, Internal(err))
		return
	}
	if membership == nil {
		WriteError(c, NotFound("成员不存在"))
		return
	}
	if membership.Role == domain.RoleOwner {
		WriteError(c, Forbidden("空间所有者不能被移除"))
		return
	}
	if info.Role == domain.RoleAdmin && membership.Role != domain.RoleMember {
		WriteError(c, Forbidden("管理员只能移除普通成员"))
		return
	}
	// Best-effort target email for the audit entry; removal must not depend on it.
	targetEmail := ""
	if target, uerr := s.store.GetUserByID(ctx, targetID); uerr == nil && target != nil {
		targetEmail = target.Email
	}
	if err := s.store.RemoveMembership(ctx, info.SpaceID, targetID); err != nil {
		switch {
		case errors.Is(err, domain.ErrNotFound):
			WriteError(c, NotFound("成员不存在"))
		case errors.Is(err, domain.ErrForbidden):
			WriteError(c, Forbidden("空间所有者不能被移除"))
		case errors.Is(err, domain.ErrConflict):
			WriteError(c, Conflict("", "成员移除冲突，请重试"))
		default:
			WriteError(c, Internal(err))
		}
		return
	}
	metadata := map[string]any{"role": membership.Role}
	if targetEmail != "" {
		metadata["email"] = targetEmail
	}
	s.audit(c, info, info.SpaceID, "member.remove", "member", targetID, metadata)
	NoContent(c)
}
