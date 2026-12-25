package store

import (
	"context"
	"database/sql"
	"fmt"

	"base/internal/model"
	"base/internal/util"
)

// projectColumns SELECT 列清单（顺序与 rowToProject 的 Scan 严格对应）
const projectColumns = `id, name, namespace, owner, token_budget_daily, tpm_limit,
	cpu_request, gpu_request, enabled, created_at, updated_at`

func rowToProject(scan func(dest ...any) error) (*model.Project, error) {
	p := &model.Project{}
	var enabled bool
	err := scan(
		&p.ID, &p.Name, &p.Namespace, &p.Owner,
		&p.TokenBudget, &p.TPMLimit, &p.CPURequest, &p.GPURequest,
		&enabled, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	p.Enabled = enabled
	return p, nil
}

// CreateProject 幂等创建项目（id 已存在则直接返回）
func (s *pgStore) CreateProject(ctx context.Context, p *model.Project) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO project (id, name, namespace, owner, token_budget_daily, tpm_limit, cpu_request, gpu_request, enabled)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (id) DO NOTHING`,
		p.ID, p.Name, p.Namespace, p.Owner,
		p.TokenBudget, p.TPMLimit, p.CPURequest, p.GPURequest, p.Enabled)
	if err != nil {
		return fmt.Errorf("create project %s: %w", p.ID, err)
	}
	return nil
}

// GetProject 按 id 查项目：未命中返回 ErrNotFound
func (s *pgStore) GetProject(ctx context.Context, id string) (*model.Project, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+projectColumns+` FROM project WHERE id = $1`, id)
	p, err := rowToProject(row.Scan)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	return p, err
}

// GetProjectByName 按名称查项目（创建 namespace 前去重检查）
func (s *pgStore) GetProjectByName(ctx context.Context, name string) (*model.Project, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+projectColumns+` FROM project WHERE name = $1`, name)
	p, err := rowToProject(row.Scan)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	return p, err
}

// ListProjects 分页查询项目列表
func (s *pgStore) ListProjects(ctx context.Context, limit, offset int) ([]*model.Project, error) {
	limit = util.NormalizeListLimit(limit)
	rows, err := s.db.QueryContext(ctx, `SELECT `+projectColumns+` FROM project ORDER BY created_at DESC LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	defer rows.Close()
	var out []*model.Project
	for rows.Next() {
		p, err := rowToProject(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// UpdateProject 更新项目可变字段（配额/启用状态等）
func (s *pgStore) UpdateProject(ctx context.Context, p *model.Project) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE project SET name = $2, namespace = $3, owner = $4,
		    token_budget_daily = $5, tpm_limit = $6, cpu_request = $7, gpu_request = $8,
		    enabled = $9, updated_at = now()
		WHERE id = $1`,
		p.ID, p.Name, p.Namespace, p.Owner,
		p.TokenBudget, p.TPMLimit, p.CPURequest, p.GPURequest, p.Enabled)
	if err != nil {
		return fmt.Errorf("update project %s: %w", p.ID, err)
	}
	return nil
}

// DeleteProject 删除项目（逻辑删除：置 enabled=false，保留审计记录）
func (s *pgStore) DeleteProject(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE project SET enabled = FALSE, updated_at = now() WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete project %s: %w", id, err)
	}
	return nil
}
