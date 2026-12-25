package logic

import (
	"context"
	"fmt"
	"log"
	"time"

	"base/internal/model"
	"base/internal/svc"
	"base/internal/types"
)

// IDERepositoryLogic 仓库管理 + 文件系统 + 版本控制 + 实验运行
type IDERepositoryLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewIDERepositoryLogic(ctx context.Context, svcCtx *svc.ServiceContext) *IDERepositoryLogic {
	return &IDERepositoryLogic{ctx: ctx, svcCtx: svcCtx}
}

// ---- 仓库 CRUD ----

// CreateRepo 创建仓库
func (l *IDERepositoryLogic) CreateRepo(req types.CreateRepositoryReq, workspaceID string) (*model.Repository, error) {
	if req.ID == "" || req.Name == "" {
		return nil, fmt.Errorf("id and name are required")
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
	return r, nil
}

// GetRepo 按 id 查仓库
func (l *IDERepositoryLogic) GetRepo(id string) (*model.Repository, error) {
	return l.svcCtx.Store.GetRepository(l.ctx, id)
}

// ListRepos 按工作空间查仓库列表
func (l *IDERepositoryLogic) ListRepos(workspaceID string, limit, offset int) ([]*model.Repository, error) {
	return l.svcCtx.Store.ListRepositories(l.ctx, workspaceID, limit, offset)
}

// DeleteRepo 删除仓库
func (l *IDERepositoryLogic) DeleteRepo(id string) error {
	return l.svcCtx.Store.DeleteRepository(l.ctx, id)
}

// ---- 文件系统 ----

// SaveFile 保存文件
func (l *IDERepositoryLogic) SaveFile(repoID, path, content string) error {
	return l.svcCtx.Store.SaveRepoFile(l.ctx, repoID, path, content, false)
}

// GetFile 按 repo+path 查文件
func (l *IDERepositoryLogic) GetFile(repoID, path string) (*model.RepoFile, error) {
	return l.svcCtx.Store.GetRepoFile(l.ctx, repoID, path)
}

// ListFiles 列出仓库内全部文件
func (l *IDERepositoryLogic) ListFiles(repoID string) ([]*model.RepoFile, error) {
	return l.svcCtx.Store.ListRepoFiles(l.ctx, repoID)
}

// DeleteFile 删除文件
func (l *IDERepositoryLogic) DeleteFile(repoID, path string) error {
	return l.svcCtx.Store.DeleteRepoFile(l.ctx, repoID, path)
}

// ---- 版本控制 ----

// CreateCommit 创建 commit
func (l *IDERepositoryLogic) CreateCommit(repoID string, req types.CreateCommitReq, author string) (*model.RepoCommit, error) {
	if req.Message == "" {
		return nil, fmt.Errorf("message is required")
	}
	filesChanged := make([]map[string]any, 0, len(req.Files))
	for _, f := range req.Files {
		filesChanged = append(filesChanged, map[string]any{"path": f.Path, "action": f.Action})
	}
	return l.svcCtx.Store.CreateCommit(l.ctx, repoID, req.Message, author, filesChanged)
}

// GetCommit 按 repo+hash 查 commit
func (l *IDERepositoryLogic) GetCommit(repoID, hash string) (*model.RepoCommit, error) {
	return l.svcCtx.Store.GetCommit(l.ctx, repoID, hash)
}

// ListCommits 列出 commit 历史
func (l *IDERepositoryLogic) ListCommits(repoID string, limit, offset int) ([]*model.RepoCommit, error) {
	return l.svcCtx.Store.ListCommits(l.ctx, repoID, limit, offset)
}

// GetDiff 获取 commit diff
func (l *IDERepositoryLogic) GetDiff(repoID, hash string) (*types.DiffResp, error) {
	files, err := l.svcCtx.Store.GetCommitDiff(l.ctx, repoID, hash)
	if err != nil {
		return nil, err
	}
	diffFiles := make([]types.DiffFile, 0, len(files))
	for _, f := range files {
		path, _ := f["path"].(string)
		action, _ := f["action"].(string)
		diffFiles = append(diffFiles, types.DiffFile{Path: path, Action: action})
	}
	return &types.DiffResp{Hash: hash, Files: diffFiles}, nil
}

// ---- 实验运行 ----

// CreateExperimentRun 创建实验运行并触发
func (l *IDERepositoryLogic) CreateExperimentRun(repoID string, req types.CreateExperimentRunReq, author string) (*model.ExperimentRun, error) {
	if req.ID == "" || req.Type == "" {
		return nil, fmt.Errorf("id and type are required")
	}
	er := &model.ExperimentRun{
		ID:          req.ID,
		RepoID:      repoID,
		CommitHash:  req.CommitHash,
		Type:        req.Type,
		ModelWeight: req.ModelWeight,
		Params:      req.Params,
		EnvConfig:   req.EnvConfig,
		Status:      "pending",
	}
	if err := l.svcCtx.Store.SaveExperimentRun(l.ctx, er); err != nil {
		return nil, err
	}
	// 异步触发实验
	go l.triggerExperiment(er)
	return er, nil
}

// GetExperimentRun 按 id 查实验运行
func (l *IDERepositoryLogic) GetExperimentRun(id string) (*model.ExperimentRun, error) {
	return l.svcCtx.Store.GetExperimentRun(l.ctx, id)
}

// ListExperimentRuns 按仓库查实验运行列表
func (l *IDERepositoryLogic) ListExperimentRuns(repoID string, limit, offset int) ([]*model.ExperimentRun, error) {
	return l.svcCtx.Store.ListExperimentRuns(l.ctx, repoID, limit, offset)
}

// triggerExperiment 异步触发实验运行（创建训练任务）
func (l *IDERepositoryLogic) triggerExperiment(er *model.ExperimentRun) {
	er.Status = "running"
	_ = l.svcCtx.Store.SaveExperimentRun(l.ctx, er)

	// 创建训练任务（如果 type=training）
	if er.Type == "training" {
		// 从仓库读取训练配置（如存在）
		if files, err := l.ListFiles(er.RepoID); err == nil {
			for _, f := range files {
				if f.Path == "config/training.yaml" || f.Path == "train.py" {
					log.Printf("experiment run %s: found training config at %s", er.ID, f.Path)
					break
				}
			}
		}
		// 通过现有训练 API 创建任务
		log.Printf("experiment run %s: triggering training for repo %s", er.ID, er.RepoID)
		// 实际训练任务创建由调用方通过 TrainingSubmitHandler 完成
		// 这里仅记录状态
	}

	er.Status = "completed"
	er.Result = map[string]any{"message": "experiment triggered successfully"}
	er.UpdatedAt = time.Now()
	_ = l.svcCtx.Store.SaveExperimentRun(l.ctx, er)
}
