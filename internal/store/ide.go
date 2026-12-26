package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"time"

	"base/internal/model"
	"base/internal/util"
)

// ---- Workspace ----

const workspaceColumns = `id, user_id, name, description, config, created_at, updated_at`

func rowToWorkspace(scan func(dest ...any) error) (*model.Workspace, error) {
	w := &model.Workspace{}
	var configJSON []byte
	err := scan(&w.ID, &w.UserID, &w.Name, &w.Description, &configJSON, &w.CreatedAt, &w.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if len(configJSON) > 0 {
		if err := json.Unmarshal(configJSON, &w.Config); err != nil {
			log.Printf("unmarshal workspace config: %v", err)
		}
	}
	return w, nil
}

// CreateWorkspace 幂等创建工作空间
func (s *pgStore) CreateWorkspace(ctx context.Context, w *model.Workspace) error {
	configJSON, _ := json.Marshal(w.Config)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO workspace (id, user_id, name, description, config)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (id) DO NOTHING`,
		w.ID, w.UserID, w.Name, w.Description, configJSON)
	if err != nil {
		return fmt.Errorf("create workspace %s: %w", w.ID, err)
	}
	return nil
}

// GetWorkspace 按 id 查工作空间
func (s *pgStore) GetWorkspace(ctx context.Context, id string) (*model.Workspace, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+workspaceColumns+` FROM workspace WHERE id = $1`, id)
	w, err := rowToWorkspace(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return w, err
}

// ListWorkspaces 按用户查工作空间列表
func (s *pgStore) ListWorkspaces(ctx context.Context, userID string, limit, offset int) ([]*model.Workspace, error) {
	limit = util.NormalizeListLimit(limit)
	if offset < 0 {
		offset = 0
	}
	q := `SELECT ` + workspaceColumns + ` FROM workspace`
	args := []any{}
	if userID != "" {
		q += ` WHERE user_id = $1`
		args = append(args, userID)
	}
	q += ` ORDER BY created_at DESC LIMIT $` + fmt.Sprint(len(args)+1) + ` OFFSET $` + fmt.Sprint(len(args)+2)
	args = append(args, limit, offset)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list workspaces: %w", err)
	}
	defer rows.Close()
	var out []*model.Workspace
	for rows.Next() {
		w, err := rowToWorkspace(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// UpdateWorkspace 更新工作空间
func (s *pgStore) UpdateWorkspace(ctx context.Context, w *model.Workspace) error {
	configJSON, _ := json.Marshal(w.Config)
	_, err := s.db.ExecContext(ctx, `
		UPDATE workspace SET name = $2, description = $3, config = $4, updated_at = now()
		WHERE id = $1`,
		w.ID, w.Name, w.Description, configJSON)
	if err != nil {
		return fmt.Errorf("update workspace %s: %w", w.ID, err)
	}
	return nil
}

// DeleteWorkspace 删除工作空间（级联删除仓库）
func (s *pgStore) DeleteWorkspace(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM workspace WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete workspace %s: %w", id, err)
	}
	return nil
}

// ---- Repository ----

const repositoryColumns = `id, workspace_id, name, description, language, config, created_at, updated_at`

func rowToRepository(scan func(dest ...any) error) (*model.Repository, error) {
	r := &model.Repository{}
	var configJSON []byte
	err := scan(&r.ID, &r.WorkspaceID, &r.Name, &r.Description, &r.Language, &configJSON, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if len(configJSON) > 0 {
		if err := json.Unmarshal(configJSON, &r.Config); err != nil {
			log.Printf("unmarshal repository config: %v", err)
		}
	}
	return r, nil
}

// CreateRepository 幂等创建仓库
func (s *pgStore) CreateRepository(ctx context.Context, r *model.Repository) error {
	configJSON, _ := json.Marshal(r.Config)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO repository (id, workspace_id, name, description, language, config)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (id) DO NOTHING`,
		r.ID, r.WorkspaceID, r.Name, r.Description, r.Language, configJSON)
	if err != nil {
		return fmt.Errorf("create repository %s: %w", r.ID, err)
	}
	return nil
}

// GetRepository 按 id 查仓库
func (s *pgStore) GetRepository(ctx context.Context, id string) (*model.Repository, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+repositoryColumns+` FROM repository WHERE id = $1`, id)
	r, err := rowToRepository(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return r, err
}

// ListRepositories 按工作空间查仓库列表
func (s *pgStore) ListRepositories(ctx context.Context, workspaceID string, limit, offset int) ([]*model.Repository, error) {
	limit = util.NormalizeListLimit(limit)
	if offset < 0 {
		offset = 0
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+repositoryColumns+` FROM repository WHERE workspace_id = $1 ORDER BY created_at DESC LIMIT $2 OFFSET $3`, workspaceID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list repositories: %w", err)
	}
	defer rows.Close()
	var out []*model.Repository
	for rows.Next() {
		r, err := rowToRepository(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteRepository 删除仓库（级联删除文件/commit）
func (s *pgStore) DeleteRepository(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM repository WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete repository %s: %w", id, err)
	}
	return nil
}

// ---- File ----

// SaveRepoFile 幂等保存文件（path 已存在则更新内容）
func (s *pgStore) SaveRepoFile(ctx context.Context, repoID, path, content string, isDir bool) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO repo_file (repo_id, path, content, is_dir)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (repo_id, path) DO UPDATE SET content = EXCLUDED.content, is_dir = EXCLUDED.is_dir, updated_at = now()`,
		repoID, path, content, isDir)
	if err != nil {
		return fmt.Errorf("save repo file %s/%s: %w", repoID, path, err)
	}
	return nil
}

// GetRepoFile 按 repo+path 查文件
func (s *pgStore) GetRepoFile(ctx context.Context, repoID, path string) (*model.RepoFile, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, repo_id, path, content, is_dir, created_at, updated_at FROM repo_file WHERE repo_id = $1 AND path = $2`, repoID, path)
	f := &model.RepoFile{}
	err := row.Scan(&f.ID, &f.RepoID, &f.Path, &f.Content, &f.IsDir, &f.CreatedAt, &f.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return f, err
}

// ListRepoFiles 列出仓库内全部文件（目录树）
func (s *pgStore) ListRepoFiles(ctx context.Context, repoID string) ([]*model.RepoFile, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, repo_id, path, content, is_dir, created_at, updated_at FROM repo_file WHERE repo_id = $1 ORDER BY path`, repoID)
	if err != nil {
		return nil, fmt.Errorf("list repo files: %w", err)
	}
	defer rows.Close()
	var out []*model.RepoFile
	for rows.Next() {
		f := &model.RepoFile{}
		if err := rows.Scan(&f.ID, &f.RepoID, &f.Path, &f.Content, &f.IsDir, &f.CreatedAt, &f.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// DeleteRepoFile 删除文件
func (s *pgStore) DeleteRepoFile(ctx context.Context, repoID, path string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM repo_file WHERE repo_id = $1 AND path = $2`, repoID, path)
	if err != nil {
		return fmt.Errorf("delete repo file %s/%s: %w", repoID, path, err)
	}
	return nil
}

// ---- Commit ----

func rowToCommit(scan func(dest ...any) error) (*model.RepoCommit, error) {
	c := &model.RepoCommit{}
	var filesJSON []byte
	err := scan(&c.ID, &c.RepoID, &c.Hash, &c.ParentHash, &c.Message, &c.Author, &filesJSON, &c.CreatedAt)
	if err != nil {
		return nil, err
	}
	if len(filesJSON) > 0 {
		if err := json.Unmarshal(filesJSON, &c.Files); err != nil {
			log.Printf("unmarshal commit files: %v", err)
		}
	}
	return c, nil
}

// CreateCommit 创建 commit 快照（返回 commit）
func (s *pgStore) CreateCommit(ctx context.Context, repoID, message, author string, filesChanged []map[string]any) (*model.RepoCommit, error) {
	// 获取当前最新 commit 作为 parent
	var parentHash string
	_ = s.db.QueryRowContext(ctx, `SELECT hash FROM repo_commit WHERE repo_id = $1 ORDER BY created_at DESC LIMIT 1`, repoID).Scan(&parentHash)

	// 生成 hash：sha256(repoID + parentHash + message + timestamp)。
	// timestamp 必须纳入哈希——否则同一 parent 下两条相同 message 的 commit
	// 生成相同 hash，第二条被 ON CONFLICT DO NOTHING 静默丢弃（返回第一条的旧数据）。
	h := sha256.New()
	h.Write([]byte(repoID + parentHash + message))
	h.Write([]byte(strconv.FormatInt(time.Now().UnixNano(), 10)))
	hash := hex.EncodeToString(h.Sum(nil))[:12]

	filesJSON, _ := json.Marshal(filesChanged)
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO repo_commit (repo_id, hash, parent_hash, message, author, files_added)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (repo_id, hash) DO NOTHING`,
		repoID, hash, parentHash, message, author, filesJSON)
	if err != nil {
		return nil, fmt.Errorf("create commit: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrCommitConflict // 哈希碰撞（极小概率）：拒绝而非静默返回旧数据
	}
	return &model.RepoCommit{
		RepoID:     repoID,
		Hash:       hash,
		ParentHash: parentHash,
		Message:    message,
		Author:     author,
		Files:      filesChanged,
	}, nil
}

// GetCommit 按 repo+hash 查 commit
func (s *pgStore) GetCommit(ctx context.Context, repoID, hash string) (*model.RepoCommit, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, repo_id, hash, parent_hash, message, author, files_added, created_at FROM repo_commit WHERE repo_id = $1 AND hash = $2`, repoID, hash)
	c, err := rowToCommit(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return c, err
}

// ListCommits 列出仓库 commit 历史
func (s *pgStore) ListCommits(ctx context.Context, repoID string, limit, offset int) ([]*model.RepoCommit, error) {
	limit = util.NormalizeListLimit(limit)
	if offset < 0 {
		offset = 0
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, repo_id, hash, parent_hash, message, author, files_added, created_at FROM repo_commit WHERE repo_id = $1 ORDER BY created_at DESC LIMIT $2 OFFSET $3`, repoID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list commits: %w", err)
	}
	defer rows.Close()
	var out []*model.RepoCommit
	for rows.Next() {
		c, err := rowToCommit(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetCommitDiff 获取 commit 与父 commit 的文件差异
func (s *pgStore) GetCommitDiff(ctx context.Context, repoID, hash string) ([]map[string]any, error) {
	c, err := s.GetCommit(ctx, repoID, hash)
	if err != nil {
		return nil, err
	}
	// 返回 commit 中的文件变更列表作为 diff
	files, ok := c.Files.([]any)
	if !ok || len(files) == 0 {
		return []map[string]any{}, nil
	}
	out := make([]map[string]any, 0, len(files))
	for _, f := range files {
		if m, ok := f.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out, nil
}

// ---- Experiment Run ----

const experimentRunColumns = `id, repo_id, commit_hash, type, model_weight, params, env_config, training_job_id, status, result, created_at, updated_at`

func rowToExperimentRun(scan func(dest ...any) error) (*model.ExperimentRun, error) {
	er := &model.ExperimentRun{}
	var paramsJSON, envJSON, resultJSON []byte
	err := scan(&er.ID, &er.RepoID, &er.CommitHash, &er.Type, &er.ModelWeight,
		&paramsJSON, &envJSON, &er.TrainingJobID, &er.Status, &resultJSON, &er.CreatedAt, &er.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if len(paramsJSON) > 0 {
		if err := json.Unmarshal(paramsJSON, &er.Params); err != nil {
			log.Printf("unmarshal experiment run params: %v", err)
		}
	}
	if len(envJSON) > 0 {
		if err := json.Unmarshal(envJSON, &er.EnvConfig); err != nil {
			log.Printf("unmarshal experiment run env: %v", err)
		}
	}
	if len(resultJSON) > 0 {
		if err := json.Unmarshal(resultJSON, &er.Result); err != nil {
			log.Printf("unmarshal experiment run result: %v", err)
		}
	}
	return er, nil
}

// SaveExperimentRun 幂等保存实验运行记录
func (s *pgStore) SaveExperimentRun(ctx context.Context, er *model.ExperimentRun) error {
	paramsJSON, _ := json.Marshal(er.Params)
	envJSON, _ := json.Marshal(er.EnvConfig)
	resultJSON, _ := json.Marshal(er.Result)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO experiment_run (id, repo_id, commit_hash, type, model_weight, params, env_config, status, result)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (id) DO UPDATE SET type = EXCLUDED.type, model_weight = EXCLUDED.model_weight,
			params = EXCLUDED.params, env_config = EXCLUDED.env_config, status = EXCLUDED.status,
			result = EXCLUDED.result, updated_at = now()`,
		er.ID, er.RepoID, er.CommitHash, er.Type, er.ModelWeight, paramsJSON, envJSON, er.Status, resultJSON)
	if err != nil {
		return fmt.Errorf("save experiment run %s: %w", er.ID, err)
	}
	return nil
}

// GetExperimentRun 按 id 查实验运行
func (s *pgStore) GetExperimentRun(ctx context.Context, id string) (*model.ExperimentRun, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+experimentRunColumns+` FROM experiment_run WHERE id = $1`, id)
	er, err := rowToExperimentRun(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return er, err
}

// ListExperimentRuns 按仓库查实验运行列表
func (s *pgStore) ListExperimentRuns(ctx context.Context, repoID string, limit, offset int) ([]*model.ExperimentRun, error) {
	limit = util.NormalizeListLimit(limit)
	if offset < 0 {
		offset = 0
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+experimentRunColumns+` FROM experiment_run WHERE repo_id = $1 ORDER BY created_at DESC LIMIT $2 OFFSET $3`, repoID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list experiment runs: %w", err)
	}
	defer rows.Close()
	var out []*model.ExperimentRun
	for rows.Next() {
		er, err := rowToExperimentRun(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, er)
	}
	return out, rows.Err()
}

// UpdateExperimentRunStatus 更新实验运行状态
func (s *pgStore) UpdateExperimentRunStatus(ctx context.Context, id, status string, result any) error {
	resultJSON, _ := json.Marshal(result)
	_, err := s.db.ExecContext(ctx, `UPDATE experiment_run SET status = $2, result = $3, updated_at = now() WHERE id = $1`, id, status, resultJSON)
	if err != nil {
		return fmt.Errorf("update experiment run %s: %w", id, err)
	}
	return nil
}
