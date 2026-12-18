package aiapi

import (
	"context"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/httpapi"
)

const (
	maxConversationTitleRunes = 160
	defaultConversationTitle  = "新对话"
)

// registerConversationRoutes mounts /conversations.
func (m *Module) registerConversationRoutes(auth *gin.RouterGroup) {
	g := auth.Group("/conversations")
	g.GET("", m.listConversations)
	g.POST("", m.createConversation)
	g.GET("/:id", m.getConversation)
	g.PATCH("/:id", m.updateConversation)
	g.DELETE("/:id", m.deleteConversation)
}

type createConversationRequest struct {
	Title *string `json:"title"`
}

type updateConversationRequest struct {
	Title *string `json:"title"`
}

// conversationDetail is the GET /conversations/:id payload.
type conversationDetail struct {
	domain.Conversation
	Messages []domain.Message `json:"messages"`
}

// loadOwnConversation returns a conversation owned by the caller. Other users'
// conversations in the same space are reported as 404 to avoid leaking
// existence.
func (m *Module) loadOwnConversation(c *gin.Context, auth httpapi.AuthInfo, id string) (*domain.Conversation, bool) {
	conv, err := m.store.GetConversation(c.Request.Context(), auth.SpaceID, id)
	if err != nil {
		httpapi.WriteError(c, err)
		return nil, false
	}
	if conv.UserID != auth.UserID {
		httpapi.WriteError(c, httpapi.NotFound(""))
		return nil, false
	}
	return conv, true
}

func validateConversationTitle(raw string) (string, error) {
	title := strings.Join(strings.Fields(raw), " ")
	if title == "" {
		return "", fieldError("title", "标题不能为空")
	}
	if utf8.RuneCountInString(title) > maxConversationTitleRunes {
		return "", fieldError("title", "标题不能超过 160 个字符")
	}
	return title, nil
}

// listConversations handles GET /conversations?limit=&offset= — only the
// caller's conversations in the active space, newest updated first.
func (m *Module) listConversations(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	limit, offset := httpapi.Pagination(c)
	items, total, err := m.store.ListConversations(c.Request.Context(), auth.SpaceID, auth.UserID, limit, offset)
	if err != nil {
		httpapi.WriteError(c, err)
		return
	}
	if items == nil {
		items = []domain.Conversation{}
	}
	httpapi.JSON(c, http.StatusOK, httpapi.List{Items: items, Total: total, Limit: limit, Offset: offset})
}

// createConversation handles POST /conversations.
func (m *Module) createConversation(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	var req createConversationRequest
	if !httpapi.DecodeJSON(c, &req) {
		return
	}
	title := defaultConversationTitle
	if req.Title != nil {
		t, err := validateConversationTitle(*req.Title)
		if err != nil {
			m.writeServiceError(c, err)
			return
		}
		title = t
	}
	now := nowUTC()
	conv := &domain.Conversation{
		ID:        uuid.NewString(),
		SpaceID:   auth.SpaceID,
		UserID:    auth.UserID,
		Title:     title,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := m.store.CreateConversation(c.Request.Context(), conv); err != nil {
		httpapi.WriteError(c, err)
		return
	}
	httpapi.JSON(c, http.StatusCreated, conv)
}

// getConversation handles GET /conversations/:id (conversation + messages
// ascending).
func (m *Module) getConversation(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	conv, ok := m.loadOwnConversation(c, auth, c.Param("id"))
	if !ok {
		return
	}
	msgs, err := m.store.ListMessages(c.Request.Context(), conv.ID)
	if err != nil {
		httpapi.WriteError(c, err)
		return
	}
	if msgs == nil {
		msgs = []domain.Message{}
	}
	for i := range msgs {
		if msgs[i].Citations == nil {
			msgs[i].Citations = []domain.Citation{}
		}
	}
	httpapi.JSON(c, http.StatusOK, conversationDetail{Conversation: *conv, Messages: msgs})
}

// updateConversation handles PATCH /conversations/:id {title}.
func (m *Module) updateConversation(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	var req updateConversationRequest
	if !httpapi.DecodeJSON(c, &req) {
		return
	}
	if req.Title == nil {
		badRequest(c, "title", "请输入对话标题")
		return
	}
	title, err := validateConversationTitle(*req.Title)
	if err != nil {
		m.writeServiceError(c, err)
		return
	}
	conv, ok := m.loadOwnConversation(c, auth, c.Param("id"))
	if !ok {
		return
	}
	conv.Title = title
	conv.UpdatedAt = nowUTC()
	if err := m.store.UpdateConversation(c.Request.Context(), conv); err != nil {
		httpapi.WriteError(c, err)
		return
	}
	if fresh, gerr := m.store.GetConversation(c.Request.Context(), auth.SpaceID, conv.ID); gerr == nil {
		conv = fresh
	}
	httpapi.JSON(c, http.StatusOK, conv)
}

// deleteConversation handles DELETE /conversations/:id.
func (m *Module) deleteConversation(c *gin.Context) {
	auth, ok := m.auth(c)
	if !ok {
		return
	}
	conv, ok := m.loadOwnConversation(c, auth, c.Param("id"))
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 10*time.Second)
	defer cancel()
	if err := m.store.DeleteConversation(ctx, auth.SpaceID, conv.ID); err != nil {
		httpapi.WriteError(c, err)
		return
	}
	httpapi.NoContent(c)
}
