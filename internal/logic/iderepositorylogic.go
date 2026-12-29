package logic

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"base/internal/model"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
)

const maxRepoFileBytes = 1024 * 1024 // 单文件 1MB 上限，防止仓库表被超大文件拖垮

// IDERepositoryLogic 仓库管理 + 文件系统 + 版本控制 + 实验运行
type IDERepositoryLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewIDERepositoryLogic(ctx context.Context, svcCtx *svc.ServiceContext) *IDERepositoryLogic {
	return &IDERepositoryLogic{ctx: ctx, svcCtx: svcCtx}
}

// ---- 仓库 CRUD ----

// ensureWorkspaceAccess 校验工作空间存在且归属当前用户（多租户隔离，审计 P1-9）。
func (l *IDERepositoryLogic) ensureWorkspaceAccess(workspaceID string) (*model.Workspace, error) {
	w, err := l.svcCtx.Store.GetWorkspace(l.ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	if subject, admin, ok := actorIdentity(l.ctx); ok && !admin && w.UserID != subject {
		return nil, fmt.Errorf("%w: workspace %q belongs to another user", ErrForbidden, workspaceID)
	}
	return w, nil
}

// ensureRepoAccess 读取仓库并沿 workspace 校验归属。
func (l *IDERepositoryLogic) ensureRepoAccess(repoID string) (*model.Repository, error) {
	r, err := l.svcCtx.Store.GetRepository(l.ctx, repoID)
	if err != nil {
		return nil, err
	}
	if _, err := l.ensureWorkspaceAccess(r.WorkspaceID); err != nil {
		return nil, err
	}
	return r, nil
}

// CreateRepo 创建仓库（校验所属工作空间归属与同名冲突）
func (l *IDERepositoryLogic) CreateRepo(req types.CreateRepositoryReq, workspaceID string) (*model.Repository, error) {
	req.ID = strings.TrimSpace(req.ID)
	req.Name = strings.TrimSpace(req.Name)
	if req.ID == "" || req.Name == "" {
		return nil, fmt.Errorf("%w: id and name are required", ErrInvalidArgument)
	}
	if len(req.ID) > 128 || len(req.Name) > 120 {
		return nil, fmt.Errorf("%w: id or name too long", ErrInvalidArgument)
	}
	if _, err := l.ensureWorkspaceAccess(workspaceID); err != nil {
		return nil, err
	}
	if existing, err := l.svcCtx.Store.GetRepository(l.ctx, req.ID); err == nil {
		if existing.WorkspaceID != workspaceID {
			return nil, fmt.Errorf("%w: repository id %q already exists in another workspace", ErrInvalidArgument, req.ID)
		}
		return existing, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	existingRepos, err := l.svcCtx.Store.ListRepositories(l.ctx, workspaceID, 200, 0)
	if err != nil {
		return nil, err
	}
	for _, r := range existingRepos {
		if r.Name == req.Name {
			return nil, fmt.Errorf("%w: repository name %q already exists in this workspace", ErrInvalidArgument, req.Name)
		}
	}
	if strings.TrimSpace(req.Language) == "" {
		req.Language = "python"
	}
	r := &model.Repository{
		ID:          req.ID,
		WorkspaceID: workspaceID,
		Name:        req.Name,
		Description: req.Description,
		Language:    req.Language,
		Config:      req.Config,
	}
	if err := l.svcCtx.Store.CreateRepository(l.ctx, r); err != nil {
		return nil, err
	}
	return l.svcCtx.Store.GetRepository(l.ctx, req.ID)
}

// UpdateRepo 更新仓库元数据与独立环境/依赖配置
func (l *IDERepositoryLogic) UpdateRepo(id string, req types.UpdateRepositoryReq) (*model.Repository, error) {
	r, err := l.ensureRepoAccess(id)
	if err != nil {
		return nil, err
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalidArgument)
	}
	if len(req.Name) > 120 {
		return nil, fmt.Errorf("%w: name too long", ErrInvalidArgument)
	}
	repos, err := l.svcCtx.Store.ListRepositories(l.ctx, r.WorkspaceID, 200, 0)
	if err != nil {
		return nil, err
	}
	for _, other := range repos {
		if other.ID != r.ID && other.Name == req.Name {
			return nil, fmt.Errorf("%w: repository name %q already exists in this workspace", ErrInvalidArgument, req.Name)
		}
	}
	r.Name = req.Name
	r.Description = req.Description
	if strings.TrimSpace(req.Language) != "" {
		r.Language = req.Language
	}
	r.Config = req.Config
	if err := l.svcCtx.Store.UpdateRepository(l.ctx, r); err != nil {
		return nil, err
	}
	return l.svcCtx.Store.GetRepository(l.ctx, r.ID)
}

// GetRepo 按 id 查仓库（含归属校验）
func (l *IDERepositoryLogic) GetRepo(id string) (*model.Repository, error) {
	return l.ensureRepoAccess(id)
}

// ListRepos 按工作空间查仓库列表（含归属校验）
func (l *IDERepositoryLogic) ListRepos(workspaceID string, limit, offset int) ([]*model.Repository, error) {
	if _, err := l.ensureWorkspaceAccess(workspaceID); err != nil {
		return nil, err
	}
	return l.svcCtx.Store.ListRepositories(l.ctx, workspaceID, limit, offset)
}

// DeleteRepo 删除仓库（含归属校验）
func (l *IDERepositoryLogic) DeleteRepo(id string) error {
	if _, err := l.ensureRepoAccess(id); err != nil {
		return err
	}
	return l.svcCtx.Store.DeleteRepository(l.ctx, id)
}

// ---- 文件系统 ----

// SaveFile 保存文件（兼容旧签名：路径校验 + 归属校验）
func (l *IDERepositoryLogic) SaveFile(repoID, rawPath, content string) error {
	_, err := l.SaveFileAt(repoID, rawPath, content)
	return err
}

// SaveFileAt 保存文件并返回规范化后的路径
func (l *IDERepositoryLogic) SaveFileAt(repoID, rawPath, content string) (string, error) {
	if _, err := l.ensureRepoAccess(repoID); err != nil {
		return "", err
	}
	clean, err := normalizeRepoPath(rawPath)
	if err != nil {
		return "", err
	}
	if len(content) > maxRepoFileBytes {
		return "", fmt.Errorf("%w: file exceeds %d bytes", ErrInvalidArgument, maxRepoFileBytes)
	}
	if err := l.svcCtx.Store.SaveRepoFile(l.ctx, repoID, clean, content, false); err != nil {
		return "", err
	}
	return clean, nil
}

// CreateDir 创建目录（幂等）
func (l *IDERepositoryLogic) CreateDir(repoID, rawPath string) (string, error) {
	if _, err := l.ensureRepoAccess(repoID); err != nil {
		return "", err
	}
	clean, err := normalizeRepoPath(rawPath)
	if err != nil {
		return "", err
	}
	if err := l.svcCtx.Store.SaveRepoFile(l.ctx, repoID, clean, "", true); err != nil {
		return "", err
	}
	return clean, nil
}

// MovePath 重命名/移动文件或目录
func (l *IDERepositoryLogic) MovePath(repoID, rawFrom, rawTo string) (string, string, error) {
	if _, err := l.ensureRepoAccess(repoID); err != nil {
		return "", "", err
	}
	from, err := normalizeRepoPath(rawFrom)
	if err != nil {
		return "", "", err
	}
	to, err := normalizeRepoPath(rawTo)
	if err != nil {
		return "", "", err
	}
	if from == to {
		return "", "", fmt.Errorf("%w: source and destination are identical", ErrInvalidArgument)
	}
	if strings.HasPrefix(to, from+"/") {
		return "", "", fmt.Errorf("%w: cannot move a directory into itself", ErrInvalidArgument)
	}
	if err := l.svcCtx.Store.MoveRepoPath(l.ctx, repoID, from, to); err != nil {
		if errors.Is(err, store.ErrPathExists) {
			return "", "", fmt.Errorf("%w: destination path %q already exists", ErrInvalidArgument, to)
		}
		return "", "", err
	}
	return from, to, nil
}

// GetFile 按 repo+path 查文件（含归属校验）
func (l *IDERepositoryLogic) GetFile(repoID, rawPath string) (*model.RepoFile, error) {
	if _, err := l.ensureRepoAccess(repoID); err != nil {
		return nil, err
	}
	clean, err := normalizeRepoPath(rawPath)
	if err != nil {
		return nil, err
	}
	return l.svcCtx.Store.GetRepoFile(l.ctx, repoID, clean)
}

// ListFiles 列出仓库内全部文件（含归属校验）
func (l *IDERepositoryLogic) ListFiles(repoID string) ([]*model.RepoFile, error) {
	if _, err := l.ensureRepoAccess(repoID); err != nil {
		return nil, err
	}
	return l.svcCtx.Store.ListRepoFiles(l.ctx, repoID)
}

// DeleteFile 删除文件/目录（含归属校验）
func (l *IDERepositoryLogic) DeleteFile(repoID, rawPath string) error {
	if _, err := l.ensureRepoAccess(repoID); err != nil {
		return err
	}
	clean, err := normalizeRepoPath(rawPath)
	if err != nil {
		return err
	}
	return l.svcCtx.Store.DeleteRepoFile(l.ctx, repoID, clean)
}

// ---- 版本控制 ----

// CreateCommit 创建 commit 快照（自动捕获全部文件并计算 added/modified/deleted）
func (l *IDERepositoryLogic) CreateCommit(repoID string, req types.CreateCommitReq, author string) (*model.RepoCommit, error) {
	if _, err := l.ensureRepoAccess(repoID); err != nil {
		return nil, err
	}
	message := strings.TrimSpace(req.Message)
	if message == "" {
		return nil, fmt.Errorf("%w: commit message is required", ErrInvalidArgument)
	}
	if len(message) > 500 {
		return nil, fmt.Errorf("%w: commit message too long (max 500)", ErrInvalidArgument)
	}
	files, err := l.svcCtx.Store.ListRepoFiles(l.ctx, repoID)
	if err != nil {
		return nil, err
	}
	snapshot := mergeRepoSnapshot(files)
	commit, err := l.svcCtx.Store.CreateCommitSnapshot(l.ctx, repoID, message, author, nil, snapshot)
	if err != nil {
		if errors.Is(err, store.ErrNoChanges) {
			return nil, fmt.Errorf("%w: no file changes to commit", ErrInvalidArgument)
		}
		return nil, err
	}
	return commit, nil
}

// GetCommit 按 repo+hash 查 commit（含归属校验）
func (l *IDERepositoryLogic) GetCommit(repoID, hash string) (*model.RepoCommit, error) {
	if _, err := l.ensureRepoAccess(repoID); err != nil {
		return nil, err
	}
	hash = strings.TrimSpace(hash)
	if hash == "" {
		return nil, fmt.Errorf("%w: commit hash is required", ErrInvalidArgument)
	}
	return l.svcCtx.Store.GetCommit(l.ctx, repoID, hash)
}

// ListCommits 列出 commit 历史（含归属校验）
func (l *IDERepositoryLogic) ListCommits(repoID string, limit, offset int) ([]*model.RepoCommit, error) {
	if _, err := l.ensureRepoAccess(repoID); err != nil {
		return nil, err
	}
	return l.svcCtx.Store.ListCommits(l.ctx, repoID, limit, offset)
}

// GetDiff 计算 commit 与父 commit 的真实内容级差异（含逐行 diff 与统计）
func (l *IDERepositoryLogic) GetDiff(repoID, hash string) (*types.DiffResp, error) {
	if _, err := l.ensureRepoAccess(repoID); err != nil {
		return nil, err
	}
	commit, err := l.svcCtx.Store.GetCommit(l.ctx, repoID, hash)
	if err != nil {
		return nil, err
	}
	oldSnap := map[string]string{}
	if commit.ParentHash != "" {
		parent, err := l.svcCtx.Store.GetCommit(l.ctx, repoID, commit.ParentHash)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		if parent != nil && parent.Snapshot != nil {
			oldSnap = parent.Snapshot
		}
	}
	newSnap := commit.Snapshot
	if newSnap == nil {
		newSnap = map[string]string{}
	}
	declared := make([]map[string]any, 0)
	if raw, ok := commit.Files.([]any); ok {
		for _, item := range raw {
			if m, ok := item.(map[string]any); ok {
				declared = append(declared, m)
			}
		}
	}
	declaredAction := make(map[string]string, len(declared))
	for _, f := range declared {
		p, _ := f["path"].(string)
		a, _ := f["action"].(string)
		if p != "" {
			declaredAction[p] = a
		}
	}
	paths := collectChangedPaths(declared, oldSnap, newSnap)
	resp := &types.DiffResp{
		Hash:       commit.Hash,
		ParentHash: commit.ParentHash,
		Message:    commit.Message,
		Author:     commit.Author,
		CreatedAt:  commit.CreatedAt,
		Files:      make([]types.DiffFile, 0, len(paths)),
	}
	for _, p := range paths {
		action := actionForSnapshotPath(p, oldSnap, newSnap, declaredAction[p])
		if action == "" {
			continue
		}
		fileDiff := buildFileDiff(p, action, oldSnap[p], newSnap[p])
		resp.Files = append(resp.Files, fileDiff)
		resp.Stats.FilesChanged++
		resp.Stats.Additions += fileDiff.Additions
		resp.Stats.Deletions += fileDiff.Deletions
	}
	return resp, nil
}

// RollbackCommit 将仓库文件恢复到目标版本，并追加新 commit（不改写历史）
func (l *IDERepositoryLogic) RollbackCommit(repoID, hash, author string) (*model.RepoCommit, error) {
	if _, err := l.ensureRepoAccess(repoID); err != nil {
		return nil, err
	}
	hash = strings.TrimSpace(hash)
	if hash == "" {
		return nil, fmt.Errorf("%w: commit hash is required", ErrInvalidArgument)
	}
	commit, err := l.svcCtx.Store.RollbackCommit(l.ctx, repoID, hash, author)
	if err != nil {
		if errors.Is(err, store.ErrNoChanges) {
			return nil, fmt.Errorf("%w: target version already matches current files", ErrInvalidArgument)
		}
		return nil, err
	}
	return commit, nil
}

// ---- 实验运行 ----

// CreateExperimentRun 提交实验运行：保存代码快照并真实提交 TrainingJob，回填 training_job_id。
func (l *IDERepositoryLogic) CreateExperimentRun(repoID string, req types.CreateExperimentRunReq, author string) (*model.ExperimentRun, error) {
	repo, err := l.ensureRepoAccess(repoID)
	if err != nil {
		return nil, err
	}
	runID, err := sanitizeExperimentID(req.ID)
	if err != nil {
		return nil, err
	}
	runType := strings.ToLower(strings.TrimSpace(req.Type))
	if runType != "training" && runType != "inference" {
		return nil, fmt.Errorf("%w: type must be training or inference", ErrInvalidArgument)
	}
	// 幂等：同一 run id 重试直接返回既有记录并同步最新状态
	if existing, err := l.svcCtx.Store.GetExperimentRun(l.ctx, runID); err == nil {
		if existing.RepoID != repoID {
			return nil, fmt.Errorf("%w: experiment run id %q belongs to another repository", ErrForbidden, runID)
		}
		l.syncExperimentRun(existing)
		return existing, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}

	// 代码快照：指定 commit 时使用该历史版本，否则使用当前工作区文件
	commitHash := strings.TrimSpace(req.CommitHash)
	snapshot := map[string]string{}
	if commitHash != "" {
		commit, err := l.svcCtx.Store.GetCommit(l.ctx, repoID, commitHash)
		if err != nil {
			return nil, err
		}
		if commit.Snapshot != nil {
			snapshot = commit.Snapshot
		}
		if len(snapshot) == 0 {
			files, err := l.svcCtx.Store.ListRepoFiles(l.ctx, repoID)
			if err != nil {
				return nil, err
			}
			snapshot = mergeRepoSnapshot(files)
		}
	} else {
		files, err := l.svcCtx.Store.ListRepoFiles(l.ctx, repoID)
		if err != nil {
			return nil, err
		}
		snapshot = mergeRepoSnapshot(files)
		if latest, err := l.svcCtx.Store.ListCommits(l.ctx, repoID, 1, 0); err == nil && len(latest) > 0 {
			commitHash = latest[0].Hash
		}
	}

	params := asStringMap(req.Params)
	if runName := strings.TrimSpace(req.Name); runName != "" {
		params["name"] = runName
	}
	er := &model.ExperimentRun{
		ID:          runID,
		RepoID:      repoID,
		CommitHash:  commitHash,
		Type:        runType,
		ModelWeight: strings.TrimSpace(req.ModelWeight),
		Params:      params,
		EnvConfig:   req.EnvConfig,
		Status:      "pending",
		Result:      map[string]any{},
	}
	launch, err := buildExperimentLaunch(er, repo, snapshot, author)
	if err != nil {
		return nil, err
	}
	if launch.Req.GPUPerWorker > 0 && launch.Req.Workers > 0 {
		if cap, capErr := GetClusterGPUCapacity(l.ctx, l.svcCtx); capErr == nil && cap.Supported {
			need := launch.Req.GPUPerWorker * launch.Req.Workers
			if need > cap.MyRemainingGPUs {
				return nil, fmt.Errorf("%w: requested %d GPUs (%d workers x %d) exceeds available quota %d", ErrInvalidArgument, need, launch.Req.Workers, launch.Req.GPUPerWorker, cap.MyRemainingGPUs)
			}
		}
	}
	result := asStringMap(er.Result)
	result["command"] = launch.DisplayCommand
	result["entrypoint"] = launch.Entrypoint
	result["codeFiles"] = launch.CodeFiles
	result["codeBytes"] = launch.CodeBytes
	er.Result = result
	if err := l.svcCtx.Store.SaveExperimentRun(l.ctx, er); err != nil {
		return nil, err
	}

	trainingLogic := NewTrainingLogic(l.ctx, l.svcCtx)
	job, _, submitErr := trainingLogic.Submit(launch.Req)
	result["trainingJobId"] = launch.Req.ID
	if submitErr != nil {
		er.Status = "failed"
		result["error"] = submitErr.Error()
		result["jobPhase"] = "SubmitFailed"
		er.Result = result
		if saveErr := l.svcCtx.Store.SaveExperimentRun(l.ctx, er); saveErr != nil {
			return nil, saveErr
		}
		return er, nil
	}
	er.TrainingJobID = job.ID
	er.Status = mapTrainingPhaseToRunStatus(job.Phase)
	result["jobPhase"] = job.Phase
	if job.JobName != "" {
		result["jobName"] = job.JobName
	}
	if job.Message != "" {
		result["message"] = job.Message
	}
	if job.MLflowRunID != "" {
		result["mlflowRunId"] = job.MLflowRunID
	}
	er.Result = result
	if err := l.svcCtx.Store.SaveExperimentRun(l.ctx, er); err != nil {
		return nil, err
	}
	return er, nil
}

// GetExperimentRun 按 id 查实验运行（含归属校验与训练任务状态同步）
func (l *IDERepositoryLogic) GetExperimentRun(id string) (*model.ExperimentRun, error) {
	er, err := l.svcCtx.Store.GetExperimentRun(l.ctx, id)
	if err != nil {
		return nil, err
	}
	if _, err := l.ensureRepoAccess(er.RepoID); err != nil {
		if errors.Is(err, ErrForbidden) {
			return nil, err
		}
		return nil, store.ErrNotFound
	}
	l.syncExperimentRun(er)
	redactExperimentRunEnv(er)
	return er, nil
}

// GetExperimentRunByRepo 按 repo + run 查实验运行
func (l *IDERepositoryLogic) GetExperimentRunByRepo(repoID, runID string) (*model.ExperimentRun, error) {
	if _, err := l.ensureRepoAccess(repoID); err != nil {
		return nil, err
	}
	er, err := l.svcCtx.Store.GetExperimentRun(l.ctx, runID)
	if err != nil {
		return nil, err
	}
	if er.RepoID != repoID {
		return nil, store.ErrNotFound
	}
	l.syncExperimentRun(er)
	redactExperimentRunEnv(er)
	return er, nil
}

// ListExperimentRuns 按仓库查实验运行列表（含归属校验与状态同步）
func (l *IDERepositoryLogic) ListExperimentRuns(repoID string, limit, offset int) ([]*model.ExperimentRun, error) {
	if _, err := l.ensureRepoAccess(repoID); err != nil {
		return nil, err
	}
	runs, err := l.svcCtx.Store.ListExperimentRuns(l.ctx, repoID, limit, offset)
	if err != nil {
		return nil, err
	}
	for _, er := range runs {
		l.syncExperimentRun(er)
	}
	return runs, nil
}

// CancelExperimentRun 取消关联的训练任务并同步运行状态
func (l *IDERepositoryLogic) CancelExperimentRun(repoID, runID string) (*model.ExperimentRun, error) {
	er, err := l.GetExperimentRunByRepo(repoID, runID)
	if err != nil {
		return nil, err
	}
	if er.TrainingJobID == "" {
		return nil, fmt.Errorf("%w: run has no linked training job", ErrInvalidArgument)
	}
	if _, err := NewTrainingLogic(l.ctx, l.svcCtx).CancelTrainingJob(er.TrainingJobID); err != nil {
		return nil, err
	}
	l.syncExperimentRun(er)
	return er, nil
}

// syncExperimentRun 从关联训练任务同步阶段/诊断结果，仅在状态或 jobPhase 变化时落库。
func (l *IDERepositoryLogic) syncExperimentRun(er *model.ExperimentRun) {
	if er == nil || er.TrainingJobID == "" {
		return
	}
	job, err := l.svcCtx.Store.GetTrainingJob(l.ctx, er.TrainingJobID)
	if err != nil {
		return
	}
	newStatus := mapTrainingPhaseToRunStatus(string(job.Phase))
	result := asStringMap(er.Result)
	prevPhase, _ := result["jobPhase"].(string)
	changed := er.Status != newStatus || prevPhase != string(job.Phase)
	result["jobPhase"] = string(job.Phase)
	if job.Message != "" {
		result["message"] = job.Message
	} else {
		delete(result, "message")
	}
	if job.JobName != "" {
		result["jobName"] = job.JobName
	}
	if job.MLflowRunID != "" {
		result["mlflowRunId"] = job.MLflowRunID
	}
	if job.Attempt > 0 {
		result["attempt"] = job.Attempt
	}
	er.Status = newStatus
	er.Result = result
	if changed {
		if err := l.svcCtx.Store.UpdateExperimentRunStatus(l.ctx, er.ID, er.Status, er.Result); err != nil {
			// 状态同步失败不影响读取；下次轮询会重试
			_ = err
		}
	}
}
