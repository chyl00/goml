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

// IDEWorkspaceLogic 工作空间管理业务逻辑
type IDEWorkspaceLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewIDEWorkspaceLogic(ctx context.Context, svcCtx *svc.ServiceContext) *IDEWorkspaceLogic {
	return &IDEWorkspaceLogic{ctx: ctx, svcCtx: svcCtx}
}

// Create 创建工作空间（幂等：同 id 同用户返回已有记录；跨用户复用 id 拒绝）
func (l *IDEWorkspaceLogic) Create(req types.CreateWorkspaceReq, userID string) (*model.Workspace, error) {
	req.ID = strings.TrimSpace(req.ID)
	req.Name = strings.TrimSpace(req.Name)
	if req.ID == "" || req.Name == "" {
		return nil, fmt.Errorf("%w: id and name are required", ErrInvalidArgument)
	}
	if len(req.ID) > 128 || len(req.Name) > 120 {
		return nil, fmt.Errorf("%w: id or name too long", ErrInvalidArgument)
	}
	if existing, err := l.svcCtx.Store.GetWorkspace(l.ctx, req.ID); err == nil {
		if existing.UserID != userID && userID != "" {
			return nil, fmt.Errorf("%w: workspace id %q already exists", ErrInvalidArgument, req.ID)
		}
		return existing, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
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
	return l.svcCtx.Store.GetWorkspace(l.ctx, req.ID)
}

// ensureWorkspaceAccess 读取工作空间并校验归属（非 admin 只能访问自己的空间，审计 P1-9）。
func (l *IDEWorkspaceLogic) ensureWorkspaceAccess(id string) (*model.Workspace, error) {
	w, err := l.svcCtx.Store.GetWorkspace(l.ctx, id)
	if err != nil {
		return nil, err
	}
	if subject, admin, ok := actorIdentity(l.ctx); ok && !admin && w.UserID != subject {
		return nil, fmt.Errorf("%w: workspace %q belongs to another user", ErrForbidden, id)
	}
	return w, nil
}

// Get 按 id 查工作空间（含归属校验）
func (l *IDEWorkspaceLogic) Get(id string) (*model.Workspace, error) {
	return l.ensureWorkspaceAccess(id)
}

// List 按用户查工作空间列表
func (l *IDEWorkspaceLogic) List(userID string, limit, offset int) ([]*model.Workspace, error) {
	return l.svcCtx.Store.ListWorkspaces(l.ctx, userID, limit, offset)
}

// Update 更新工作空间
func (l *IDEWorkspaceLogic) Update(id string, req types.UpdateWorkspaceReq) (*model.Workspace, error) {
	w, err := l.ensureWorkspaceAccess(id)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalidArgument)
	}
	if len(name) > 120 {
		return nil, fmt.Errorf("%w: name too long", ErrInvalidArgument)
	}
	w.Name = name
	w.Description = req.Description
	w.Config = req.Config
	if err := l.svcCtx.Store.UpdateWorkspace(l.ctx, w); err != nil {
		return nil, err
	}
	return l.svcCtx.Store.GetWorkspace(l.ctx, w.ID)
}

// Delete 删除工作空间（含归属校验）
func (l *IDEWorkspaceLogic) Delete(id string) error {
	if _, err := l.ensureWorkspaceAccess(id); err != nil {
		return err
	}
	return l.svcCtx.Store.DeleteWorkspace(l.ctx, id)
}
