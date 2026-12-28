package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"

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
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return p, err
}

// GetProjectByName 按名称查项目（创建 namespace 前去重检查）
func (s *pgStore) GetProjectByName(ctx context.Context, name string) (*model.Project, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+projectColumns+` FROM project WHERE name = $1`, name)
	p, err := rowToProject(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return p, err
}

// GetProjectByNamespace 按 namespace 查询启用中的项目（namespace 唯一冲突检查）。
// 逻辑删除的项目 enabled=false 不参与，允许 namespace 在 K8s 清理后复用。
func (s *pgStore) GetProjectByNamespace(ctx context.Context, namespace string) (*model.Project, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+projectColumns+` FROM project WHERE namespace = $1 AND enabled = TRUE ORDER BY created_at DESC LIMIT 1`, namespace)
	p, err := rowToProject(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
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

// ListProjectsByOwner 按 owner 分页查询项目列表（多租户隔离：非 admin 只看到自己的项目）
func (s *pgStore) ListProjectsByOwner(ctx context.Context, owner string, limit, offset int) ([]*model.Project, error) {
	limit = util.NormalizeListLimit(limit)
	if offset < 0 {
		offset = 0
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+projectColumns+` FROM project WHERE owner = $1 ORDER BY created_at DESC LIMIT $2 OFFSET $3`,
		owner, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list projects by owner: %w", err)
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

// ListProjectsForUser 返回用户作为 owner 或项目成员可访问的项目（分页，按创建时间倒序）。
// DISTINCT 保证用户既是 owner 又是成员时只返回一次，成员能看到被共享的项目。
func (s *pgStore) ListProjectsForUser(ctx context.Context, username string, limit, offset int) ([]*model.Project, error) {
	limit = util.NormalizeListLimit(limit)
	if offset < 0 {
		offset = 0
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT DISTINCT p.id, p.name, p.namespace, p.owner, p.token_budget_daily, p.tpm_limit,
		        p.cpu_request, p.gpu_request, p.enabled, p.created_at, p.updated_at
		 FROM project p
		 LEFT JOIN project_members m ON m.project_id = p.id AND m.username = $1
		 WHERE p.owner = $1 OR m.username IS NOT NULL
		 ORDER BY p.created_at DESC LIMIT $2 OFFSET $3`,
		username, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list projects for user: %w", err)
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

// ---- S-05：项目成员关系（多租户域授权基础数据模型）----

// AddProjectMember 新增或更新项目成员角色（项目不存在时由外键约束报错）。
func (s *pgStore) AddProjectMember(ctx context.Context, projectID, username, role string) error {
	if projectID == "" || username == "" {
		return fmt.Errorf("project_id and username are required")
	}
	if role == "" {
		role = "developer"
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO project_members (project_id, username, role)
		VALUES ($1, $2, $3)
		ON CONFLICT (project_id, username) DO UPDATE SET role = EXCLUDED.role, updated_at = now()`,
		projectID, username, role)
	if err != nil {
		return fmt.Errorf("add project member %s/%s: %w", projectID, username, err)
	}
	return nil
}

// RemoveProjectMember 移除项目成员（不存在视为幂等成功）。
func (s *pgStore) RemoveProjectMember(ctx context.Context, projectID, username string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM project_members WHERE project_id = $1 AND username = $2`, projectID, username)
	if err != nil {
		return fmt.Errorf("remove project member %s/%s: %w", projectID, username, err)
	}
	return nil
}

// ListProjectMembers 按项目列出成员（创建时间升序）。
func (s *pgStore) ListProjectMembers(ctx context.Context, projectID string) ([]*model.ProjectMember, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT project_id, username, role, created_at, updated_at
		FROM project_members WHERE project_id = $1 ORDER BY created_at ASC, username ASC`, projectID)
	if err != nil {
		return nil, fmt.Errorf("list project members %s: %w", projectID, err)
	}
	defer rows.Close()
	var out []*model.ProjectMember
	for rows.Next() {
		m := &model.ProjectMember{}
		if err := rows.Scan(&m.ProjectID, &m.Username, &m.Role, &m.CreatedAt, &m.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// IsProjectMember 判断用户是否为指定项目成员。
func (s *pgStore) IsProjectMember(ctx context.Context, projectID, username string) (bool, error) {
	if projectID == "" || username == "" {
		return false, nil
	}
	var exists bool
	err := s.db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM project_members WHERE project_id = $1 AND username = $2)`,
		projectID, username).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check project member %s/%s: %w", projectID, username, err)
	}
	return exists, nil
}

// GetProjectMemberRole 返回项目成员角色；非成员返回 ErrNotFound。
func (s *pgStore) GetProjectMemberRole(ctx context.Context, projectID, username string) (string, error) {
	if projectID == "" || username == "" {
		return "", ErrNotFound
	}
	var role string
	err := s.db.QueryRowContext(ctx, `
		SELECT role FROM project_members WHERE project_id = $1 AND username = $2`,
		projectID, username).Scan(&role)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("get project member role %s/%s: %w", projectID, username, err)
	}
	return role, nil
}

// ---- F9：自定义仪表盘（对标 Grafana Dashboard）----

// dashboardColumns SELECT 列清单（顺序与 rowToDashboard 的 Scan 严格对应）
const dashboardColumns = `id, name, config, user_id, created_at`

func rowToDashboard(scan func(dest ...any) error) (*model.Dashboard, error) {
	d := &model.Dashboard{}
	var configJSON []byte // JSONB 列扫描为 []byte 再 Unmarshal
	err := scan(&d.ID, &d.Name, &configJSON, &d.UserID, &d.CreatedAt)
	if err != nil {
		return nil, err
	}
	if len(configJSON) > 0 {
		if err := json.Unmarshal(configJSON, &d.Config); err != nil {
			log.Printf("unmarshal dashboard config: %v", err)
		}
	}
	return d, nil
}

// CreateDashboard 幂等创建仪表盘（id 已存在则直接返回）
func (s *pgStore) CreateDashboard(ctx context.Context, d *model.Dashboard) error {
	configJSON, _ := json.Marshal(d.Config)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO dashboard (id, name, config, user_id)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (id) DO NOTHING`,
		d.ID, d.Name, configJSON, d.UserID)
	if err != nil {
		return fmt.Errorf("create dashboard %s: %w", d.ID, err)
	}
	return nil
}

// GetDashboard 按 id 查仪表盘：未命中返回 ErrNotFound
func (s *pgStore) GetDashboard(ctx context.Context, id string) (*model.Dashboard, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+dashboardColumns+` FROM dashboard WHERE id = $1`, id)
	d, err := rowToDashboard(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return d, err
}

// ListDashboards 分页查询仪表盘列表（userID 非空时按用户过滤）
func (s *pgStore) ListDashboards(ctx context.Context, userID string, limit, offset int) ([]*model.Dashboard, error) {
	limit = util.NormalizeListLimit(limit)
	if offset < 0 {
		offset = 0
	}
	q := `SELECT ` + dashboardColumns + ` FROM dashboard`
	args := []any{}
	if userID != "" {
		q += ` WHERE user_id = $1`
		args = append(args, userID)
	}
	q += ` ORDER BY created_at DESC LIMIT $` + fmt.Sprint(len(args)+1) + ` OFFSET $` + fmt.Sprint(len(args)+2)
	args = append(args, limit, offset)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list dashboards: %w", err)
	}
	defer rows.Close()
	var out []*model.Dashboard
	for rows.Next() {
		d, err := rowToDashboard(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DeleteDashboard 删除仪表盘
func (s *pgStore) DeleteDashboard(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM dashboard WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete dashboard %s: %w", id, err)
	}
	return nil
}

// ---- F12：收藏与快捷访问（对标 Grafana 收藏夹）----

// favoriteColumns SELECT 列清单（顺序与 rowToFavorite 的 Scan 严格对应）
const favoriteColumns = `id, user_id, type, spec, created_at`

func rowToFavorite(scan func(dest ...any) error) (*model.Favorite, error) {
	f := &model.Favorite{}
	var specJSON []byte // JSONB 列扫描为 []byte 再 Unmarshal
	err := scan(&f.ID, &f.UserID, &f.Type, &specJSON, &f.CreatedAt)
	if err != nil {
		return nil, err
	}
	if len(specJSON) > 0 {
		if err := json.Unmarshal(specJSON, &f.Spec); err != nil {
			log.Printf("unmarshal favorite spec: %v", err)
		}
	}
	return f, nil
}

// CreateFavorite 幂等创建收藏（id 已存在则返回 inserted=false）
func (s *pgStore) CreateFavorite(ctx context.Context, f *model.Favorite) (bool, error) {
	specJSON, _ := json.Marshal(f.Spec)
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO favorite (id, user_id, type, spec)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (id) DO NOTHING`,
		f.ID, f.UserID, f.Type, specJSON)
	if err != nil {
		return false, fmt.Errorf("create favorite %s: %w", f.ID, err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ListFavorites 分页查询用户收藏列表（userID 为空返回全部）
func (s *pgStore) ListFavorites(ctx context.Context, userID string, limit, offset int) ([]*model.Favorite, error) {
	limit = util.NormalizeListLimit(limit)
	if offset < 0 {
		offset = 0
	}
	q := `SELECT ` + favoriteColumns + ` FROM favorite`
	args := []any{}
	if userID != "" {
		q += ` WHERE user_id = $1`
		args = append(args, userID)
	}
	q += ` ORDER BY created_at DESC LIMIT $` + fmt.Sprint(len(args)+1) + ` OFFSET $` + fmt.Sprint(len(args)+2)
	args = append(args, limit, offset)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list favorites: %w", err)
	}
	defer rows.Close()
	var out []*model.Favorite
	for rows.Next() {
		f, err := rowToFavorite(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// DeleteFavorite 删除收藏（仅允许删除自己的，避免越权）
func (s *pgStore) DeleteFavorite(ctx context.Context, userID, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM favorite WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return fmt.Errorf("delete favorite %s: %w", id, err)
	}
	return nil
}

// ---- F5：批量推理 API ----

// SaveBatchInference 幂等保存批量推理任务（id 已存在则更新 items/status）
func (s *pgStore) SaveBatchInference(ctx context.Context, b *model.BatchInference) error {
	items := b.Items
	if len(items) == 0 {
		items = json.RawMessage("[]")
	}
	results := b.Results
	if len(results) == 0 {
		results = json.RawMessage("[]")
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO batch_inference (id, items, status, results, owner, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, now(), now())
		ON CONFLICT (id) DO UPDATE SET items = EXCLUDED.items, status = EXCLUDED.status,
			results = EXCLUDED.results, updated_at = now()`,
		b.ID, items, b.Status, results, b.Owner)
	if err != nil {
		return fmt.Errorf("save batch inference %s: %w", b.ID, err)
	}
	return nil
}

// CompleteBatchInference 回写批量推理状态与结果，保留创建时的 items 不被覆盖。
func (s *pgStore) CompleteBatchInference(ctx context.Context, id, status string, results json.RawMessage) error {
	if len(results) == 0 {
		results = json.RawMessage("[]")
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE batch_inference SET status = $2, results = $3, updated_at = now()
		WHERE id = $1`, id, status, results)
	if err != nil {
		return fmt.Errorf("complete batch inference %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("complete batch inference %s rows affected: %w", id, err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// GetBatchInference 按 id 查批量推理任务
func (s *pgStore) GetBatchInference(ctx context.Context, id string) (*model.BatchInference, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, items, status, results, owner, created_at, updated_at
		FROM batch_inference WHERE id = $1`, id)
	var b model.BatchInference
	var items, results []byte
	err := row.Scan(&b.ID, &items, &b.Status, &results, &b.Owner, &b.CreatedAt, &b.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get batch inference %s: %w", id, err)
	}
	b.Items = json.RawMessage(items)
	b.Results = json.RawMessage(results)
	return &b, nil
}

// ---- F11：Webhook 模板库 ----

// SaveWebhookTemplate 幂等保存 Webhook 模板（id 已存在则更新）
func (s *pgStore) SaveWebhookTemplate(ctx context.Context, t *model.WebhookTemplate) error {
	payload, err := json.Marshal(t.PayloadTemplate)
	if err != nil {
		return fmt.Errorf("marshal webhook payload template: %w", err)
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO webhook_template (id, name, event_type, url_template, payload_template, created_at)
		VALUES ($1, $2, $3, $4, $5, now())
		ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name, event_type = EXCLUDED.event_type,
			url_template = EXCLUDED.url_template, payload_template = EXCLUDED.payload_template`,
		t.ID, t.Name, t.EventType, t.URLTemplate, payload)
	if err != nil {
		return fmt.Errorf("save webhook template %s: %w", t.ID, err)
	}
	return nil
}

// ListWebhookTemplates 列出全部 Webhook 模板
func (s *pgStore) ListWebhookTemplates(ctx context.Context) ([]*model.WebhookTemplate, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, event_type, url_template, payload_template, created_at
		FROM webhook_template ORDER BY created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list webhook templates: %w", err)
	}
	defer rows.Close()
	var out []*model.WebhookTemplate
	for rows.Next() {
		var t model.WebhookTemplate
		var payload []byte
		if err := rows.Scan(&t.ID, &t.Name, &t.EventType, &t.URLTemplate, &payload, &t.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(payload, &t.PayloadTemplate)
		out = append(out, &t)
	}
	return out, rows.Err()
}
