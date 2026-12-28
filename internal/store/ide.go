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
	"sort"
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
	res, err := s.db.ExecContext(ctx, `
		UPDATE workspace SET name = $2, description = $3, config = $4, updated_at = now()
		WHERE id = $1`,
		w.ID, w.Name, w.Description, configJSON)
	if err != nil {
		return fmt.Errorf("update workspace %s: %w", w.ID, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteWorkspace 删除工作空间（事务内显式级联删除仓库及其文件/commit/实验运行）
func (s *pgStore) DeleteWorkspace(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin delete workspace %s: %w", id, err)
	}
	defer tx.Rollback() //nolint:errcheck // Commit 后 Rollback 为无害 no-op
	// 顺序：子表（按 repo_id 归属）→ repository → workspace；
	// 逐条 Exec 以兼容 pgx 扩展协议（单次只能执行一条带参语句）。
	steps := []string{
		`DELETE FROM experiment_run WHERE repo_id IN (SELECT id FROM repository WHERE workspace_id = $1)`,
		`DELETE FROM repo_commit WHERE repo_id IN (SELECT id FROM repository WHERE workspace_id = $1)`,
		`DELETE FROM repo_file WHERE repo_id IN (SELECT id FROM repository WHERE workspace_id = $1)`,
		`DELETE FROM repository WHERE workspace_id = $1`,
		`DELETE FROM workspace WHERE id = $1`,
	}
	for _, q := range steps {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return fmt.Errorf("delete workspace %s: %w", id, err)
		}
	}
	return tx.Commit()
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
	rows, err := s.db.QueryContext(ctx, `SELECT `+repositoryColumns+` FROM repository WHERE workspace_id = $1 ORDER BY updated_at DESC, created_at DESC LIMIT $2 OFFSET $3`, workspaceID, limit, offset)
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

// UpdateRepository 更新仓库元数据与隔离环境配置
func (s *pgStore) UpdateRepository(ctx context.Context, r *model.Repository) error {
	configJSON, _ := json.Marshal(r.Config)
	res, err := s.db.ExecContext(ctx, `
		UPDATE repository SET name = $2, description = $3, language = $4, config = $5, updated_at = now()
		WHERE id = $1`,
		r.ID, r.Name, r.Description, r.Language, configJSON)
	if err != nil {
		return fmt.Errorf("update repository %s: %w", r.ID, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteRepository 删除仓库（事务内显式级联删除文件/commit/实验运行）
func (s *pgStore) DeleteRepository(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin delete repository %s: %w", id, err)
	}
	defer tx.Rollback() //nolint:errcheck // Commit 后 Rollback 为无害 no-op
	steps := []string{
		`DELETE FROM experiment_run WHERE repo_id = $1`,
		`DELETE FROM repo_commit WHERE repo_id = $1`,
		`DELETE FROM repo_file WHERE repo_id = $1`,
		`DELETE FROM repository WHERE id = $1`,
	}
	for _, q := range steps {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return fmt.Errorf("delete repository %s: %w", id, err)
		}
	}
	return tx.Commit()
}

// ---- File ----

// SaveRepoFile 幂等保存文件/目录（path 已存在则更新内容）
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

// DeleteRepoFile 删除文件或目录（目录连同全部子路径一起删除）
func (s *pgStore) DeleteRepoFile(ctx context.Context, repoID, path string) error {
	res, err := s.db.ExecContext(ctx, `
		DELETE FROM repo_file
		WHERE repo_id = $1 AND (path = $2 OR path LIKE $2 || '/%')`, repoID, path)
	if err != nil {
		return fmt.Errorf("delete repo file %s/%s: %w", repoID, path, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// MoveRepoPath 移动/重命名文件或目录（目录会原子更新其下所有子路径）
func (s *pgStore) MoveRepoPath(ctx context.Context, repoID, oldPath, newPath string) error {
	if oldPath == newPath {
		return nil
	}
	var exists int
	err := s.db.QueryRowContext(ctx, `
		SELECT 1 FROM repo_file
		WHERE repo_id = $1 AND (path = $2 OR path LIKE $2 || '/%') LIMIT 1`,
		repoID, oldPath).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("check move source %s/%s: %w", repoID, oldPath, err)
	}
	var conflict int
	err = s.db.QueryRowContext(ctx, `
		SELECT 1 FROM repo_file
		WHERE repo_id = $1 AND (path = $3 OR path LIKE $3 || '/%') LIMIT 1`,
		repoID, oldPath, newPath).Scan(&conflict)
	if err == nil {
		return ErrPathExists
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("check move destination %s/%s: %w", repoID, newPath, err)
	}
	_, err = s.db.ExecContext(ctx, `
		UPDATE repo_file
		SET path = $3 || substring(path FROM length($2) + 1), updated_at = now()
		WHERE repo_id = $1 AND (path = $2 OR path LIKE $2 || '/%')`,
		repoID, oldPath, newPath)
	if err != nil {
		return fmt.Errorf("move repo path %s/%s -> %s: %w", repoID, oldPath, newPath, err)
	}
	return nil
}

// ---- Commit ----

func rowToCommit(scan func(dest ...any) error) (*model.RepoCommit, error) {
	c := &model.RepoCommit{}
	var filesJSON, snapshotJSON []byte
	err := scan(&c.ID, &c.RepoID, &c.Hash, &c.ParentHash, &c.Message, &c.Author, &filesJSON, &snapshotJSON, &c.CreatedAt)
	if err != nil {
		return nil, err
	}
	if len(filesJSON) > 0 {
		if err := json.Unmarshal(filesJSON, &c.Files); err != nil {
			log.Printf("unmarshal commit files: %v", err)
		}
	}
	if len(snapshotJSON) > 0 {
		if err := json.Unmarshal(snapshotJSON, &c.Snapshot); err != nil {
			log.Printf("unmarshal commit snapshot: %v", err)
		}
	}
	return c, nil
}

// buildSnapshotFromRows 将仓库文件列表转换为 path -> content 快照（忽略目录）
func buildSnapshotFromRows(files []*model.RepoFile) map[string]string {
	snapshot := make(map[string]string, len(files))
	for _, f := range files {
		if f == nil || f.IsDir {
			continue
		}
		snapshot[f.Path] = f.Content
	}
	return snapshot
}

// diffSnapshots 对比两个快照，返回 [{path, action}]（按 path 排序，保证结果稳定）
func diffSnapshots(oldSnap, newSnap map[string]string) []map[string]any {
	paths := make([]string, 0, len(oldSnap)+len(newSnap))
	seen := make(map[string]struct{}, len(oldSnap)+len(newSnap))
	for p := range oldSnap {
		seen[p] = struct{}{}
		paths = append(paths, p)
	}
	for p := range newSnap {
		if _, ok := seen[p]; !ok {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	changes := make([]map[string]any, 0)
	for _, p := range paths {
		oldContent, oldOK := oldSnap[p]
		newContent, newOK := newSnap[p]
		switch {
		case !oldOK && newOK:
			changes = append(changes, map[string]any{"path": p, "action": "added"})
		case oldOK && !newOK:
			changes = append(changes, map[string]any{"path": p, "action": "deleted"})
		case oldOK && newOK && oldContent != newContent:
			changes = append(changes, map[string]any{"path": p, "action": "modified"})
		}
	}
	return changes
}

// newCommitHash 生成 12 位 commit hash：sha256(repoID + parent + message + timestamp)。
func newCommitHash(repoID, parentHash, message string) string {
	h := sha256.New()
	h.Write([]byte(repoID + parentHash + message))
	h.Write([]byte(strconv.FormatInt(time.Now().UnixNano(), 10)))
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// CreateCommit 创建 commit 快照（兼容旧调用：自动采集当前仓库文件作为快照）
func (s *pgStore) CreateCommit(ctx context.Context, repoID, message, author string, filesChanged []map[string]any) (*model.RepoCommit, error) {
	return s.CreateCommitSnapshot(ctx, repoID, message, author, filesChanged, nil)
}

// CreateCommitSnapshot 创建带完整文件快照的 commit。
//   - snapshot 为 nil 时自动采集当前 repo_file；非 nil 时使用调用方提供的快照（逻辑层已按文件树构造）
//   - filesChanged 为空时按父快照与本次快照自动计算 added/modified/deleted；无差异返回 ErrNoChanges
func (s *pgStore) CreateCommitSnapshot(ctx context.Context, repoID, message, author string, filesChanged []map[string]any, snapshot map[string]string) (*model.RepoCommit, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin create commit: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // Commit 后 Rollback 为无害 no-op

	var parentHash string
	parentSnapshot := map[string]string{}
	err = tx.QueryRowContext(ctx, `
		SELECT hash, snapshot FROM repo_commit
		WHERE repo_id = $1 ORDER BY created_at DESC, id DESC LIMIT 1`, repoID).Scan(&parentHash, &rawJSON{target: &parentSnapshot})
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("load parent commit: %w", err)
	}
	if errors.Is(err, sql.ErrNoRows) {
		parentHash = ""
		parentSnapshot = map[string]string{}
	}

	if snapshot == nil {
		rows, err := tx.QueryContext(ctx, `SELECT path, content, is_dir FROM repo_file WHERE repo_id = $1`, repoID)
		if err != nil {
			return nil, fmt.Errorf("capture repo snapshot: %w", err)
		}
		snapshot = map[string]string{}
		for rows.Next() {
			var path, content string
			var isDir bool
			if err := rows.Scan(&path, &content, &isDir); err != nil {
				rows.Close()
				return nil, fmt.Errorf("scan repo snapshot: %w", err)
			}
			if !isDir {
				snapshot[path] = content
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	if snapshot == nil {
		snapshot = map[string]string{}
	}
	if len(filesChanged) == 0 {
		filesChanged = diffSnapshots(parentSnapshot, snapshot)
		if len(filesChanged) == 0 {
			return nil, ErrNoChanges
		}
	}
	hash := newCommitHash(repoID, parentHash, message)
	filesJSON, _ := json.Marshal(filesChanged)
	snapshotJSON, _ := json.Marshal(snapshot)
	res, err := tx.ExecContext(ctx, `
		INSERT INTO repo_commit (repo_id, hash, parent_hash, message, author, files_added, snapshot)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (repo_id, hash) DO NOTHING`,
		repoID, hash, parentHash, message, author, filesJSON, snapshotJSON)
	if err != nil {
		return nil, fmt.Errorf("create commit: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrCommitConflict // 哈希碰撞（极小概率）：拒绝而非静默返回旧数据
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit transaction: %w", err)
	}
	return &model.RepoCommit{
		RepoID:     repoID,
		Hash:       hash,
		ParentHash: parentHash,
		Message:    message,
		Author:     author,
		Files:      filesChanged,
		Snapshot:   snapshot,
		CreatedAt:  time.Now(),
	}, nil
}

// rawJSON 是 sql.Scanner 适配器：将 JSONB 列扫描到 map[string]string。
type rawJSON struct {
	target *map[string]string
}

func (r *rawJSON) Scan(src any) error {
	var data []byte
	switch v := src.(type) {
	case nil:
		return nil
	case []byte:
		data = v
	case string:
		data = []byte(v)
	default:
		return fmt.Errorf("unsupported snapshot scan type %T", src)
	}
	if len(data) == 0 {
		return nil
	}
	if r.target != nil && *r.target == nil {
		*r.target = map[string]string{}
	}
	return json.Unmarshal(data, r.target)
}

// GetCommit 按 repo+hash 查 commit（含完整快照，供 diff/回滚使用）
func (s *pgStore) GetCommit(ctx context.Context, repoID, hash string) (*model.RepoCommit, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, repo_id, hash, parent_hash, message, author, files_added, snapshot, created_at FROM repo_commit WHERE repo_id = $1 AND hash = $2`, repoID, hash)
	c, err := rowToCommit(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return c, err
}

// ListCommits 列出仓库 commit 历史（不返回完整快照，控制响应体大小）
func (s *pgStore) ListCommits(ctx context.Context, repoID string, limit, offset int) ([]*model.RepoCommit, error) {
	limit = util.NormalizeListLimit(limit)
	if offset < 0 {
		offset = 0
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, repo_id, hash, parent_hash, message, author, files_added, '{}'::jsonb, created_at
		FROM repo_commit WHERE repo_id = $1 ORDER BY created_at DESC, id DESC LIMIT $2 OFFSET $3`, repoID, limit, offset)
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
		c.Snapshot = nil
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetCommitDiff 获取 commit 声明的文件差异列表（兼容旧接口；内容级 diff 由 logic 基于快照计算）
func (s *pgStore) GetCommitDiff(ctx context.Context, repoID, hash string) ([]map[string]any, error) {
	c, err := s.GetCommit(ctx, repoID, hash)
	if err != nil {
		return nil, err
	}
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

// RollbackCommit 将仓库工作区恢复到目标 commit 快照，并追加一条新的回滚 commit（不改写历史）。
func (s *pgStore) RollbackCommit(ctx context.Context, repoID, targetHash, author string) (*model.RepoCommit, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin rollback commit: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // Commit 后 Rollback 为无害 no-op

	targetSnapshot := map[string]string{}
	err = tx.QueryRowContext(ctx, `SELECT snapshot FROM repo_commit WHERE repo_id = $1 AND hash = $2`, repoID, targetHash).Scan(&rawJSON{target: &targetSnapshot})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load rollback target snapshot: %w", err)
	}

	var currentHash string
	currentSnapshot := map[string]string{}
	err = tx.QueryRowContext(ctx, `
		SELECT hash, snapshot FROM repo_commit
		WHERE repo_id = $1 ORDER BY created_at DESC, id DESC LIMIT 1`, repoID).Scan(&currentHash, &rawJSON{target: &currentSnapshot})
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("load current commit snapshot: %w", err)
	}
	if errors.Is(err, sql.ErrNoRows) {
		currentHash = ""
		currentSnapshot = map[string]string{}
	}

	changes := diffSnapshots(currentSnapshot, targetSnapshot)
	if len(changes) == 0 {
		return nil, ErrNoChanges
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM repo_file WHERE repo_id = $1`, repoID); err != nil {
		return nil, fmt.Errorf("clear repo files for rollback: %w", err)
	}
	paths := make([]string, 0, len(targetSnapshot))
	for p := range targetSnapshot {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO repo_file (repo_id, path, content, is_dir)
			VALUES ($1, $2, $3, FALSE)`, repoID, p, targetSnapshot[p]); err != nil {
			return nil, fmt.Errorf("restore repo file %s/%s: %w", repoID, p, err)
		}
	}

	message := fmt.Sprintf("rollback to %s", targetHash)
	hash := newCommitHash(repoID, currentHash, message)
	filesJSON, _ := json.Marshal(changes)
	snapshotJSON, _ := json.Marshal(targetSnapshot)
	res, err := tx.ExecContext(ctx, `
		INSERT INTO repo_commit (repo_id, hash, parent_hash, message, author, files_added, snapshot)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (repo_id, hash) DO NOTHING`,
		repoID, hash, currentHash, message, author, filesJSON, snapshotJSON)
	if err != nil {
		return nil, fmt.Errorf("create rollback commit: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrCommitConflict
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit rollback transaction: %w", err)
	}
	return &model.RepoCommit{
		RepoID:     repoID,
		Hash:       hash,
		ParentHash: currentHash,
		Message:    message,
		Author:     author,
		Files:      changes,
		Snapshot:   targetSnapshot,
		CreatedAt:  time.Now(),
	}, nil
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
		INSERT INTO experiment_run (id, repo_id, commit_hash, type, model_weight, params, env_config, training_job_id, status, result)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (id) DO UPDATE SET type = EXCLUDED.type, model_weight = EXCLUDED.model_weight,
			params = EXCLUDED.params, env_config = EXCLUDED.env_config, training_job_id = EXCLUDED.training_job_id,
			status = EXCLUDED.status, result = EXCLUDED.result, updated_at = now()`,
		er.ID, er.RepoID, er.CommitHash, er.Type, er.ModelWeight, paramsJSON, envJSON, er.TrainingJobID, er.Status, resultJSON)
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
	res, err := s.db.ExecContext(ctx, `UPDATE experiment_run SET status = $2, result = $3, updated_at = now() WHERE id = $1`, id, status, resultJSON)
	if err != nil {
		return fmt.Errorf("update experiment run %s: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
