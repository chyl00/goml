package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// AIProviderRow 用户接入的 OpenAI 兼容 API 模型配置（API Key 加密存储）。
type AIProviderRow struct {
	ID        int64     `json:"id"`
	Owner     string    `json:"owner"`
	Name      string    `json:"name"`
	BaseURL   string    `json:"baseUrl"`
	Model     string    `json:"model"`
	APIKeyEnc string    `json:"-"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// AIProviderStore 用户自定义 AI 模型仓储（按 owner 强隔离）。
type AIProviderStore interface {
	ListAIProviders(ctx context.Context, owner string) ([]AIProviderRow, error)
	GetAIProvider(ctx context.Context, id int64, owner string) (*AIProviderRow, error)
	CreateAIProvider(ctx context.Context, p *AIProviderRow) error
	UpdateAIProvider(ctx context.Context, p *AIProviderRow) error
	DeleteAIProvider(ctx context.Context, id int64, owner string) error
}

type pgAIProviderStore struct{ db *sql.DB }

// NewAIProviderStore 创建用户自定义 AI 模型仓储。
func NewAIProviderStore(db *sql.DB) AIProviderStore { return &pgAIProviderStore{db: db} }

func (s *pgAIProviderStore) ListAIProviders(ctx context.Context, owner string) ([]AIProviderRow, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, owner, name, base_url, model, api_key_enc, enabled, created_at, updated_at
		FROM user_ai_provider WHERE owner = $1 ORDER BY created_at ASC, id ASC`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AIProviderRow, 0)
	for rows.Next() {
		var p AIProviderRow
		if err := rows.Scan(&p.ID, &p.Owner, &p.Name, &p.BaseURL, &p.Model, &p.APIKeyEnc, &p.Enabled, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *pgAIProviderStore) GetAIProvider(ctx context.Context, id int64, owner string) (*AIProviderRow, error) {
	var p AIProviderRow
	err := s.db.QueryRowContext(ctx, `
		SELECT id, owner, name, base_url, model, api_key_enc, enabled, created_at, updated_at
		FROM user_ai_provider WHERE id = $1 AND owner = $2`, id, owner).Scan(
		&p.ID, &p.Owner, &p.Name, &p.BaseURL, &p.Model, &p.APIKeyEnc, &p.Enabled, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (s *pgAIProviderStore) CreateAIProvider(ctx context.Context, p *AIProviderRow) error {
	return s.db.QueryRowContext(ctx, `
		INSERT INTO user_ai_provider (owner, name, base_url, model, api_key_enc, enabled)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, created_at, updated_at`,
		p.Owner, p.Name, p.BaseURL, p.Model, p.APIKeyEnc, p.Enabled).Scan(&p.ID, &p.CreatedAt, &p.UpdatedAt)
}

func (s *pgAIProviderStore) UpdateAIProvider(ctx context.Context, p *AIProviderRow) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE user_ai_provider
		SET name = $1, base_url = $2, model = $3, api_key_enc = $4, enabled = $5, updated_at = now()
		WHERE id = $6 AND owner = $7`,
		p.Name, p.BaseURL, p.Model, p.APIKeyEnc, p.Enabled, p.ID, p.Owner)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *pgAIProviderStore) DeleteAIProvider(ctx context.Context, id int64, owner string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM user_ai_provider WHERE id = $1 AND owner = $2`, id, owner)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
