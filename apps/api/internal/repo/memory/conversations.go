package memory

import (
	"context"
	"fmt"
	"sort"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo/internal/rutil"
)

func (s *Store) CreateConversation(ctx context.Context, conversation *domain.Conversation) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if conversation == nil {
		return fmt.Errorf("memory: CreateConversation: nil conversation")
	}
	rutil.FillNow(&conversation.CreatedAt)
	if conversation.UpdatedAt.IsZero() {
		conversation.UpdatedAt = conversation.CreatedAt
	} else {
		conversation.UpdatedAt = conversation.UpdatedAt.UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.conversations[conversation.ID]; ok {
		return domain.ErrConflict
	}
	if _, ok := s.spaces[conversation.SpaceID]; !ok {
		return domain.ErrNotFound
	}
	if _, ok := s.users[conversation.UserID]; !ok {
		return domain.ErrNotFound
	}
	cp := cloneConversation(conversation)
	cp.MessageCount = 0
	s.conversations[conversation.ID] = cp
	if s.messages[conversation.ID] == nil {
		s.messages[conversation.ID] = make([]*domain.Message, 0)
	}
	return nil
}

func (s *Store) GetConversation(ctx context.Context, spaceID, id string) (*domain.Conversation, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.conversations[id]
	if !ok || c.SpaceID != spaceID {
		return nil, domain.ErrNotFound
	}
	out := cloneConversation(c)
	out.MessageCount = len(s.messages[id])
	return out, nil
}

// ListConversations returns conversations owned by userID in the space,
// newest updated first, with MessageCount filled and total.
func (s *Store) ListConversations(ctx context.Context, spaceID, userID string, limit, offset int) ([]domain.Conversation, int, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, 0, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	matched := make([]*domain.Conversation, 0)
	for _, c := range s.conversations {
		if c.SpaceID == spaceID && c.UserID == userID {
			matched = append(matched, c)
		}
	}
	sort.SliceStable(matched, func(i, j int) bool {
		if !matched[i].UpdatedAt.Equal(matched[j].UpdatedAt) {
			return matched[i].UpdatedAt.After(matched[j].UpdatedAt)
		}
		return matched[i].ID < matched[j].ID
	})
	total := len(matched)
	start, end := page(total, limit, offset)
	out := make([]domain.Conversation, 0, end-start)
	for _, c := range matched[start:end] {
		cp := *c
		cp.MessageCount = len(s.messages[c.ID])
		out = append(out, cp)
	}
	return out, total, nil
}

// UpdateConversation updates title and updated_at; SpaceID/UserID/CreatedAt
// are immutable.
func (s *Store) UpdateConversation(ctx context.Context, conversation *domain.Conversation) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if conversation == nil {
		return fmt.Errorf("memory: UpdateConversation: nil conversation")
	}
	if conversation.UpdatedAt.IsZero() {
		conversation.UpdatedAt = now()
	} else {
		conversation.UpdatedAt = conversation.UpdatedAt.UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	existing, ok := s.conversations[conversation.ID]
	if !ok || existing.SpaceID != conversation.SpaceID {
		return domain.ErrNotFound
	}
	existing.Title = conversation.Title
	existing.UpdatedAt = conversation.UpdatedAt
	return nil
}

// DeleteConversation removes a conversation and its messages scoped to space;
// runs pointing at it lose their conversation link.
func (s *Store) DeleteConversation(ctx context.Context, spaceID, id string) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.conversations[id]
	if !ok || c.SpaceID != spaceID {
		return domain.ErrNotFound
	}
	delete(s.conversations, id)
	delete(s.messages, id)
	for _, r := range s.runs {
		if r.ConversationID == id {
			r.ConversationID = ""
		}
	}
	return nil
}

// CreateMessage inserts a message and touches the conversation's updated_at
// to the message's CreatedAt (or now when zero), atomically. Citations are
// always stored as a non-nil array.
func (s *Store) CreateMessage(ctx context.Context, message *domain.Message) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	if message == nil {
		return fmt.Errorf("memory: CreateMessage: nil message")
	}
	rutil.FillNow(&message.CreatedAt)
	message.Citations = normCitations(message.Citations)
	if !validMessageRole(message.Role) {
		return domain.ErrConflict
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	conv, ok := s.conversations[message.ConversationID]
	if !ok {
		return domain.ErrNotFound
	}
	// Message ids are globally unique (messages.id is the primary key).
	for _, list := range s.messages {
		for _, existing := range list {
			if existing.ID == message.ID {
				return domain.ErrConflict
			}
		}
	}
	s.messages[message.ConversationID] = append(s.messages[message.ConversationID], cloneMessage(message))
	conv.UpdatedAt = message.CreatedAt
	return nil
}

// ListMessages returns messages ascending by created_at (id as tie-break).
func (s *Store) ListMessages(ctx context.Context, conversationID string) ([]domain.Message, error) {
	if err := ctxErr(ctx); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	msgs := make([]*domain.Message, 0, len(s.messages[conversationID]))
	msgs = append(msgs, s.messages[conversationID]...)
	sort.SliceStable(msgs, func(i, j int) bool {
		if !msgs[i].CreatedAt.Equal(msgs[j].CreatedAt) {
			return msgs[i].CreatedAt.Before(msgs[j].CreatedAt)
		}
		return msgs[i].ID < msgs[j].ID
	})
	out := make([]domain.Message, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, *cloneMessage(m))
	}
	return out, nil
}
