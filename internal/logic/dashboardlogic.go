package logic

import (
	"context"
	"fmt"

	"base/internal/auth"
	"base/internal/model"
	"base/internal/svc"
	"base/internal/types"
)

// DashboardLogic 自定义仪表盘业务逻辑（F9，对标 Grafana Dashboard）
type DashboardLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewDashboardLogic 创建 DashboardLogic
func NewDashboardLogic(ctx context.Context, svcCtx *svc.ServiceContext) *DashboardLogic {
	return &DashboardLogic{ctx: ctx, svcCtx: svcCtx}
}

// Create 创建仪表盘：owner 取自 JWT subject（多租户隔离）
func (l *DashboardLogic) Create(req types.DashboardReq) (*model.Dashboard, error) {
	if req.ID == "" {
		return nil, fmt.Errorf("id is required")
	}
	if req.Name == "" {
		return nil, fmt.Errorf("name is required")
	}
	d := &model.Dashboard{
		ID:     req.ID,
		Name:   req.Name,
		Config: req.Config,
		UserID: l.userID(),
	}
	if err := l.svcCtx.Store.CreateDashboard(l.ctx, d); err != nil {
		return nil, err
	}
	return d, nil
}

// Get 按 id 查仪表盘
func (l *DashboardLogic) Get(id string) (*model.Dashboard, error) {
	return l.svcCtx.Store.GetDashboard(l.ctx, id)
}

// List 分页查询仪表盘列表（按当前用户过滤）
func (l *DashboardLogic) List(limit, offset int) ([]*model.Dashboard, error) {
	return l.svcCtx.Store.ListDashboards(l.ctx, l.userID(), limit, offset)
}

// Delete 删除仪表盘
func (l *DashboardLogic) Delete(id string) error {
	return l.svcCtx.Store.DeleteDashboard(l.ctx, id)
}

// userID 从 JWT 声明取当前用户（dev 模式回退 "dev"）
func (l *DashboardLogic) userID() string {
	if claims := auth.FromContext(l.ctx); claims != nil && claims.Subject != "" {
		return claims.Subject
	}
	return "dev"
}
