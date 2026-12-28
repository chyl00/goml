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

// TestEveryDomainRoleOwnsBusinessRoutes 确认 7 个领域服务拆分后都不是空壳服务。
func TestEveryDomainRoleOwnsBusinessRoutes(t *testing.T) {
	routes := businessRoutes(&svc.ServiceContext{}, nil)
	counts := map[string]int{}
	for _, r := range routes {
		counts[routing.RouteOwner(r.Method, r.Path)]++
	}
	for _, role := range routing.DomainRoles {
		if counts[role] == 0 {
			t.Errorf("领域服务 %q 没有任何业务路由", role)
		}
	}
	if counts[routing.RoleIdentity] == 0 || counts[routing.RoleTask] == 0 || counts[routing.RoleInference] == 0 {
		t.Errorf("核心领域路由归属异常: %+v", counts)
	}
}

// TestPublicAuthAndGatewayRoles 确认免鉴权认证接口只注册在 identity，推理数据面只注册在 gateway。
func TestPublicAuthAndGatewayRoles(t *testing.T) {
	for _, p := range []string{"/api/v1/auth/login", "/api/v1/auth/register", "/api/v1/auth/forgot-password", "/api/v1/auth/reset-password"} {
		if got := routing.RouteOwner("POST", p); got != routing.RoleIdentity {
			t.Errorf("public route %s owner=%q, want identity", p, got)
		}
	}
	for _, p := range []string{"/v1/chat/completions", "/v1/models", "/v2/models/qwen/infer"} {
		if got := routing.RouteOwner("POST", p); got != routing.RoleGateway {
			t.Errorf("gateway route %s owner=%q, want gateway", p, got)
		}
	}
}
