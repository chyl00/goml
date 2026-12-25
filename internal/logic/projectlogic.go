package logic

import (
	"context"
	"fmt"
	"log"
	"strings"

	"base/internal/model"
	"base/internal/svc"
	"base/internal/types"
)

// ProjectLogic 多租户命名空间隔离业务逻辑
type ProjectLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewProjectLogic 创建 ProjectLogic
func NewProjectLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ProjectLogic {
	return &ProjectLogic{ctx: ctx, svcCtx: svcCtx}
}

// Create 创建项目：PG 写入 + K8s namespace 自动创建（含 ResourceQuota）
func (l *ProjectLogic) Create(req types.CreateProjectReq) (*model.Project, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, fmt.Errorf("name is required")
	}
	// namespace 默认用 name
	ns := strings.TrimSpace(req.Namespace)
	if ns == "" {
		ns = name
	}
	p := &model.Project{
		ID:          req.ID,
		Name:        name,
		Namespace:   ns,
		Owner:       req.Owner,
		TokenBudget: req.TokenBudget,
		TPMLimit:    req.TPMLimit,
		CPURequest:  req.CPURequest,
		GPURequest:  req.GPURequest,
		Enabled:     req.Enabled,
	}
	// PG 幂等写入
	if err := l.svcCtx.Store.CreateProject(l.ctx, p); err != nil {
		return nil, err
	}
	// K8s namespace 自动创建（含 ResourceQuota）
	if l.svcCtx.K8s != nil {
		if err := l.svcCtx.K8s.EnsureNamespace(l.ctx, ns, p.CPURequest, p.GPURequest); err != nil {
			log.Printf("create namespace %s failed: %v (project still created in PG)", ns, err)
		}
	}
	return p, nil
}

// Get 按 id 查项目
func (l *ProjectLogic) Get(id string) (*model.Project, error) {
	return l.svcCtx.Store.GetProject(l.ctx, id)
}

// List 分页查询项目列表
func (l *ProjectLogic) List(limit, offset int) ([]*model.Project, error) {
	return l.svcCtx.Store.ListProjects(l.ctx, limit, offset)
}

// Update 更新项目（配额/启用状态等）
func (l *ProjectLogic) Update(req types.UpdateProjectReq) (*model.Project, error) {
	p, err := l.svcCtx.Store.GetProject(l.ctx, req.ID)
	if err != nil {
		return nil, err
	}
	if req.Name != "" {
		p.Name = req.Name
	}
	if req.Namespace != "" {
		p.Namespace = req.Namespace
	}
	if req.Owner != "" {
		p.Owner = req.Owner
	}
	p.TokenBudget = req.TokenBudget
	p.TPMLimit = req.TPMLimit
	p.CPURequest = req.CPURequest
	p.GPURequest = req.GPURequest
	if err := l.svcCtx.Store.UpdateProject(l.ctx, p); err != nil {
		return nil, err
	}
	// K8s ResourceQuota 更新
	if l.svcCtx.K8s != nil {
		if err := l.svcCtx.K8s.EnsureNamespace(l.ctx, p.Namespace, p.CPURequest, p.GPURequest); err != nil {
			log.Printf("update resource quota %s failed: %v", p.Namespace, err)
		}
	}
	return p, nil
}

// Delete 删除项目（逻辑删除 + K8s namespace 级联删除）
func (l *ProjectLogic) Delete(id string) error {
	p, err := l.svcCtx.Store.GetProject(l.ctx, id)
	if err != nil {
		return err
	}
	// K8s namespace 级联删除
	if l.svcCtx.K8s != nil {
		if err := l.svcCtx.K8s.DeleteNamespace(l.ctx, p.Namespace); err != nil {
			log.Printf("delete namespace %s failed: %v", p.Namespace, err)
		}
	}
	return l.svcCtx.Store.DeleteProject(l.ctx, id)
}
