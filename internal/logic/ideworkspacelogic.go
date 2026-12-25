package logic

import (
	"context"
	"fmt"

	"base/internal/model"
	"base/internal/svc"
	"base/internal/types"
)

// IDEWorkspaceLogic 工作空间管理业务逻辑
type IDEWorkspaceLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewIDEWorkspaceLogic(ctx context.Context, svcCtx *svc.ServiceContext) *IDEWorkspaceLogic {
	return &IDEWorkspaceLogic{ctx: ctx, svcCtx: svcCtx}
}

// Create 创建工作空间
func (l *IDEWorkspaceLogic) Create(req types.CreateWorkspaceReq, userID string) (*model.Workspace, error) {
	if req.ID == "" || req.Name == "" {
		return nil, fmt.Errorf("id and name are required")
	}
	w := &model.Workspace{
		ID:          req.ID,
		UserID:      userID,
		Name:        req.Name,
		Description: req.Description,
		Config:      req.Config,
	}
	if err := l.svcCtx.Store.CreateWorkspace(l.ctx, w); err != nil {
		return nil, err
	}
	return w, nil
}

// Get 按 id 查工作空间
func (l *IDEWorkspaceLogic) Get(id string) (*model.Workspace, error) {
	return l.svcCtx.Store.GetWorkspace(l.ctx, id)
}

// List 按用户查工作空间列表
func (l *IDEWorkspaceLogic) List(userID string, limit, offset int) ([]*model.Workspace, error) {
	return l.svcCtx.Store.ListWorkspaces(l.ctx, userID, limit, offset)
}

// Update 更新工作空间
func (l *IDEWorkspaceLogic) Update(req types.CreateWorkspaceReq) (*model.Workspace, error) {
	w, err := l.svcCtx.Store.GetWorkspace(l.ctx, req.ID)
	if err != nil {
		return nil, err
	}
	w.Name = req.Name
	w.Description = req.Description
	w.Config = req.Config
	if err := l.svcCtx.Store.UpdateWorkspace(l.ctx, w); err != nil {
		return nil, err
	}
	return w, nil
}

// Delete 删除工作空间
func (l *IDEWorkspaceLogic) Delete(id string) error {
	return l.svcCtx.Store.DeleteWorkspace(l.ctx, id)
}

// toWorkspaceResp 转换为响应 DTO
func toWorkspaceResp(w *model.Workspace) *types.WorkspaceResp {
	return &types.WorkspaceResp{
		ID:          w.ID,
		UserID:      w.UserID,
		Name:        w.Name,
		Description: w.Description,
		Config:      w.Config,
		CreatedAt:   w.CreatedAt,
		UpdatedAt:   w.UpdatedAt,
	}
}
