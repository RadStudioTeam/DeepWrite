package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo/internal/rutil"
)

func (s *Store) CreateConversation(ctx context.Context, conversation *domain.Conversation) error {
	if conversation == nil {
		return fmt.Errorf("postgres: CreateConversation: nil conversation")
	}
	rutil.FillNow(&conversation.CreatedAt)
	if conversation.UpdatedAt.IsZero() {
		conversation.UpdatedAt = conversation.CreatedAt
	} else {
		conversation.UpdatedAt = conversation.UpdatedAt.UTC()
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO conversations (id, space_id, user_id, title, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		conversation.ID, conversation.SpaceID, conversation.UserID, conversation.Title,
		conversation.CreatedAt, conversation.UpdatedAt)
	return mapErr(err)
}

func (s *Store) GetConversation(ctx context.Context, spaceID, id string) (*domain.Conversation, error) {
	var c domain.Conversation
	var created, updated time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT c.id, c.space_id, c.user_id, c.title, c.created_at, c.updated_at,
		       (SELECT count(*) FROM messages m WHERE m.conversation_id = c.id)
		FROM conversations c
		WHERE c.id = $1 AND c.space_id = $2`, id, spaceID).
		Scan(&c.ID, &c.SpaceID, &c.UserID, &c.Title, &created, &updated, &c.MessageCount)
	if err != nil {
		return nil, mapErr(err)
	}
	c.CreatedAt = utc(created)
	c.UpdatedAt = utc(updated)
	return &c, nil
}

// ListConversations returns conversations owned by userID in the space, newest
// updated first (id tie-break), with MessageCount filled and total.
func (s *Store) ListConversations(ctx context.Context, spaceID, userID string, limit, offset int) ([]domain.Conversation, int, error) {
	total, err := s.count(ctx,
		`SELECT count(*) FROM conversations WHERE space_id = $1 AND user_id = $2`, spaceID, userID)
	if err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.space_id, c.user_id, c.title, c.created_at, c.updated_at,
		       (SELECT count(*) FROM messages m WHERE m.conversation_id = c.id)
		FROM conversations c
		WHERE c.space_id = $1 AND c.user_id = $2
		ORDER BY c.updated_at DESC, c.id ASC
		LIMIT NULLIF($3::int, 0) OFFSET $4::int`,
		spaceID, userID, clampLimit(limit), clampOffset(offset))
	if err != nil {
		return nil, 0, mapErr(err)
	}
	defer rows.Close()
	out := make([]domain.Conversation, 0)
	for rows.Next() {
		var c domain.Conversation
		var created, updated time.Time
		if err := rows.Scan(&c.ID, &c.SpaceID, &c.UserID, &c.Title, &created, &updated, &c.MessageCount); err != nil {
			return nil, 0, mapErr(err)
		}
		c.CreatedAt = utc(created)
		c.UpdatedAt = utc(updated)
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, mapErr(err)
	}
	return out, total, nil
}

// UpdateConversation updates title and updated_at; SpaceID/UserID/CreatedAt
// are immutable.
func (s *Store) UpdateConversation(ctx context.Context, conversation *domain.Conversation) error {
	if conversation == nil {
		return fmt.Errorf("postgres: UpdateConversation: nil conversation")
	}
	if conversation.UpdatedAt.IsZero() {
		conversation.UpdatedAt = nowUTC()
	} else {
		conversation.UpdatedAt = conversation.UpdatedAt.UTC()
	}
	tag, err := s.pool.Exec(ctx,
		`UPDATE conversations SET title = $3, updated_at = $4 WHERE id = $1 AND space_id = $2`,
		conversation.ID, conversation.SpaceID, conversation.Title, conversation.UpdatedAt)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// DeleteConversation removes a conversation and its messages (FK cascade)
// scoped to space; runs.conversation_id is set null.
func (s *Store) DeleteConversation(ctx context.Context, spaceID, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM conversations WHERE id = $1 AND space_id = $2`, id, spaceID)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// CreateMessage inserts a message and touches the conversation's updated_at to
// the message's CreatedAt (or now when zero), atomically. Citations are always
// stored as a JSON array.
func (s *Store) CreateMessage(ctx context.Context, message *domain.Message) error {
	if message == nil {
		return fmt.Errorf("postgres: CreateMessage: nil message")
	}
	rutil.FillNow(&message.CreatedAt)
	citations := message.Citations
	if citations == nil {
		citations = []domain.Citation{}
	}
	citJSON, err := json.Marshal(citations)
	if err != nil {
		return fmt.Errorf("postgres: CreateMessage: encode citations: %w", err)
	}
	message.Citations = citations

	return s.withTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO messages (id, conversation_id, role, content, citations, run_id, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			message.ID, message.ConversationID, message.Role, message.Content, string(citJSON),
			message.RunID, message.CreatedAt); err != nil {
			return mapErr(err)
		}
		if _, err := tx.Exec(ctx,
			`UPDATE conversations SET updated_at = $2 WHERE id = $1`,
			message.ConversationID, message.CreatedAt); err != nil {
			return mapErr(err)
		}
		return nil
	})
}

// ListMessages returns messages ascending by created_at (id tie-break).
func (s *Store) ListMessages(ctx context.Context, conversationID string) ([]domain.Message, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, conversation_id, role, content, citations, run_id, created_at
		FROM messages
		WHERE conversation_id = $1
		ORDER BY created_at ASC, id ASC`, conversationID)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := make([]domain.Message, 0)
	for rows.Next() {
		var m domain.Message
		var citRaw []byte
		var created time.Time
		if err := rows.Scan(&m.ID, &m.ConversationID, &m.Role, &m.Content, &citRaw, &m.RunID, &created); err != nil {
			return nil, mapErr(err)
		}
		m.Citations = []domain.Citation{}
		if len(citRaw) > 0 {
			var cits []domain.Citation
			if err := json.Unmarshal(citRaw, &cits); err != nil {
				return nil, fmt.Errorf("postgres: ListMessages: decode citations: %w", err)
			}
			if cits != nil {
				m.Citations = cits
			}
		}
		m.CreatedAt = utc(created)
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}
