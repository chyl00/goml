package handler

import (
	"testing"

	"base/internal/routing"
	"base/internal/svc"
)

// TestBusinessRoutesHaveServiceOwner 保证每条业务路由都能被 BFF 唯一归类到一个领域服务，
// 避免新增路由后微服务网关无法代理或归属漂移。
func TestBusinessRoutesHaveServiceOwner(t *testing.T) {
	routes := businessRoutes(&svc.ServiceContext{}, nil)
	for _, r := range routes {
		owner := routing.RouteOwner(r.Method, r.Path)
		if owner == "" {
			t.Errorf("路由 %s %s 未归类到任何微服务角色（internal/routing）", r.Method, r.Path)
			continue
		}
		if owner == routing.RoleBFF || owner == routing.RoleAll || owner == routing.RoleWorker {
			t.Errorf("路由 %s %s 归类到非法业务角色 %q", r.Method, r.Path, owner)
		}
		if !routing.IsValidRole(owner) {
			t.Errorf("路由 %s %s 归类到未知角色 %q", r.Method, r.Path, owner)
		}
	}
}
