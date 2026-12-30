package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// AIConversationRow AI 助手会话（按 owner + repo_id 隔离）。
type AIConversationRow struct {
	ID        string    `json:"id"`
	Owner     string    `json:"-"`
	RepoID    string    `json:"repoId"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// AIMessageRow AI 助手会话消息。
type AIMessageRow struct {
	ID             int64           `json:"id"`
	ConversationID string          `json:"conversationId,omitempty"`
	Role           string          `json:"role"`
	Content        string          `json:"content"`
	Meta           json.RawMessage `json:"meta"`
	CreatedAt      time.Time       `json:"createdAt"`
}

// AIConversationStore AI 助手多会话仓储（会话与消息强归属当前用户）。
type AIConversationStore interface {
	CreateAIConversation(ctx context.Context, conv *AIConversationRow, messages []AIMessageRow) error
	GetAIConversation(ctx context.Context, id, owner string) (*AIConversationRow, error)
	ListAIConversations(ctx context.Context, owner, repoID string, limit int) ([]AIConversationRow, error)
	RenameAIConversation(ctx context.Context, id, owner, title string) (*AIConversationRow, error)
	DeleteAIConversation(ctx context.Context, id, owner string) error
	AppendAIMessages(ctx context.Context, id, owner string, messages []AIMessageRow) error
	ListAIMessages(ctx context.Context, id, owner string) ([]AIMessageRow, error)
}

type pgAIConversationStore struct{ db *sql.DB }

// NewAIConversationStore 创建 AI 助手多会话仓储。
func NewAIConversationStore(db *sql.DB) AIConversationStore { return &pgAIConversationStore{db: db} }

func normalizeAIMessageMeta(meta json.RawMessage) string {
	if len(meta) == 0 {
		return "{}"
	}
	return string(meta)
}

func (s *pgAIConversationStore) CreateAIConversation(ctx context.Context, conv *AIConversationRow, messages []AIMessageRow) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := tx.QueryRowContext(ctx, `
		INSERT INTO ai_conversations (id, owner, repo_id, title)
		VALUES ($1, $2, $3, $4)
		RETURNING created_at, updated_at`,
		conv.ID, conv.Owner, conv.RepoID, conv.Title).Scan(&conv.CreatedAt, &conv.UpdatedAt); err != nil {
		return err
	}
	for i := range messages {
		msg := &messages[i]
		if err := tx.QueryRowContext(ctx, `
			INSERT INTO ai_messages (conversation_id, role, content, meta)
			VALUES ($1, $2, $3, $4::jsonb)
			RETURNING id, created_at`,
			conv.ID, msg.Role, msg.Content, normalizeAIMessageMeta(msg.Meta)).Scan(&msg.ID, &msg.CreatedAt); err != nil {
			return err
		}
		msg.ConversationID = conv.ID
	}
	return tx.Commit()
}

func (s *pgAIConversationStore) GetAIConversation(ctx context.Context, id, owner string) (*AIConversationRow, error) {
	var c AIConversationRow
	err := s.db.QueryRowContext(ctx, `
		SELECT id, owner, repo_id, title, created_at, updated_at
		FROM ai_conversations WHERE id = $1 AND owner = $2`, id, owner).Scan(
		&c.ID, &c.Owner, &c.RepoID, &c.Title, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *pgAIConversationStore) ListAIConversations(ctx context.Context, owner, repoID string, limit int) ([]AIConversationRow, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	q := `SELECT id, owner, repo_id, title, created_at, updated_at FROM ai_conversations WHERE owner = $1`
	args := []any{owner}
	idx := 2
	if repoID != "" {
		q += ` AND repo_id = $2`
		args = append(args, repoID)
		idx = 3
	}
	q += fmt.Sprintf(` ORDER BY updated_at DESC, created_at DESC, id DESC LIMIT $%d`, idx)
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AIConversationRow, 0)
	for rows.Next() {
		var c AIConversationRow
		if err := rows.Scan(&c.ID, &c.Owner, &c.RepoID, &c.Title, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *pgAIConversationStore) RenameAIConversation(ctx context.Context, id, owner, title string) (*AIConversationRow, error) {
	var c AIConversationRow
	err := s.db.QueryRowContext(ctx, `
		UPDATE ai_conversations SET title = $1 WHERE id = $2 AND owner = $3
		RETURNING id, owner, repo_id, title, created_at, updated_at`, title, id, owner).Scan(
		&c.ID, &c.Owner, &c.RepoID, &c.Title, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *pgAIConversationStore) DeleteAIConversation(ctx context.Context, id, owner string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM ai_conversations WHERE id = $1 AND owner = $2`, id, owner)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *pgAIConversationStore) AppendAIMessages(ctx context.Context, id, owner string, messages []AIMessageRow) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	tag, err := tx.ExecContext(ctx, `UPDATE ai_conversations SET updated_at = now() WHERE id = $1 AND owner = $2`, id, owner)
	if err != nil {
		return err
	}
	if n, _ := tag.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	for i := range messages {
		msg := &messages[i]
		if err := tx.QueryRowContext(ctx, `
			INSERT INTO ai_messages (conversation_id, role, content, meta)
			VALUES ($1, $2, $3, $4::jsonb)
			RETURNING id, created_at`,
			id, msg.Role, msg.Content, normalizeAIMessageMeta(msg.Meta)).Scan(&msg.ID, &msg.CreatedAt); err != nil {
			return err
		}
		msg.ConversationID = id
	}
	return tx.Commit()
}

func (s *pgAIConversationStore) ListAIMessages(ctx context.Context, id, owner string) ([]AIMessageRow, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT m.id, m.conversation_id, m.role, m.content, m.meta, m.created_at
		FROM ai_messages m
		JOIN ai_conversations c ON c.id = m.conversation_id
		WHERE m.conversation_id = $1 AND c.owner = $2
		ORDER BY m.id ASC`, id, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AIMessageRow, 0)
	for rows.Next() {
		var m AIMessageRow
		var meta []byte
		if err := rows.Scan(&m.ID, &m.ConversationID, &m.Role, &m.Content, &meta, &m.CreatedAt); err != nil {
			return nil, err
		}
		m.Meta = append(json.RawMessage(nil), meta...)
		out = append(out, m)
	}
	return out, rows.Err()
}
