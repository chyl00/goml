package handler

import (
	"strings"
	"testing"

	"base/internal/auth"
	"base/internal/svc"
	"base/internal/swagger"
)

// TestRouteRoleCatalogConsistency 保证三处路由契约声明不漂移：
// 1) businessRoutes（实际注册）↔ RoleTable（RBAC 角色表）
// 2) businessRoutes ↔ swagger.Catalog（对外 OpenAPI 文档）且 Role 一致
// 3) Catalog 无重复 METHOD+PATH
func TestRouteRoleCatalogConsistency(t *testing.T) {
	routes := businessRoutes(&svc.ServiceContext{}, nil)
	if len(routes) < 100 {
		t.Fatalf("businessRoutes 数量异常: %d", len(routes))
	}

	routeOps := make(map[string]bool, len(routes))
	for _, r := range routes {
		key := r.Method + " " + r.Path
		if routeOps[key] {
			t.Errorf("businessRoutes 重复注册: %s", key)
		}
		routeOps[key] = true
		if r.Handler == nil {
			t.Errorf("路由 %s 缺少 handler", key)
		}
		roles, ok := RoleTable[key]
		if !ok {
			t.Errorf("路由 %s 未在 RoleTable 登记（RBAC fail-closed 将导致非 admin 请求 403）", key)
			continue
		}
		if len(roles) == 0 {
			t.Errorf("路由 %s 的 RoleTable 角色列表为空", key)
		}
		perms, pok := auth.RoutePermissions[key]
		if !pok || len(perms) == 0 {
			t.Errorf("路由 %s 未在 RoutePermissions 登记（动态 RBAC fail-closed 将拒绝非 admin 请求）", key)
		}
		for _, perm := range perms {
			if perm == "*" {
				continue // 保留通配符：仅要求已登录
			}
			if !auth.ValidPermission(perm) {
				t.Errorf("路由 %s 引用了权限目录中不存在的权限码 %q", key, perm)
			}
		}
	}
	for key := range RoleTable {
		if !routeOps[key] {
			t.Errorf("RoleTable 存在未注册路由: %s", key)
		}
	}
	for key := range auth.RoutePermissions {
		if !routeOps[key] {
			t.Errorf("RoutePermissions 存在未注册路由: %s", key)
		}
	}

	catalogOps := map[string]swagger.Route{}
	for _, r := range swagger.Catalog {
		key := r.Method + " " + r.Path
		if _, dup := catalogOps[key]; dup {
			t.Errorf("swagger.Catalog 重复操作: %s", key)
		}
		catalogOps[key] = r
	}

	for _, r := range routes {
		key := r.Method + " " + r.Path
		doc, ok := catalogOps[key]
		if !ok {
			t.Errorf("路由 %s 未登记到 swagger.Catalog（/api/v1/openapi.json 将缺失该接口）", key)
			continue
		}
		if len(RoleTable[key]) == 0 {
			continue
		}
		if doc.Role == "" {
			t.Errorf("Catalog %s 缺少 Role 元数据", key)
		} else if doc.Role != RoleTable[key][0] {
			t.Errorf("Catalog %s Role=%q 与 RoleTable=%v 不一致", key, doc.Role, RoleTable[key])
		}
		if doc.Summary == "" {
			t.Errorf("Catalog %s 缺少 Summary", key)
		}
	}

	// Catalog 中的 /api/v1 业务接口必须都能在实际路由中找到；公开鉴权入口除外。
	publicAuth := map[string]bool{
		"POST /api/v1/auth/login":           true,
		"POST /api/v1/auth/register":        true,
		"POST /api/v1/auth/forgot-password": true,
		"POST /api/v1/auth/reset-password":  true,
	}
	for key, doc := range catalogOps {
		if !strings.HasPrefix(doc.Path, "/api/v1/") {
			continue // OpenAI 兼容网关使用 API Key 独立鉴权，不在 businessRoutes/RoleTable
		}
		if publicAuth[key] {
			continue
		}
		if !routeOps[key] {
			t.Errorf("Catalog 记载了未注册的业务路由: %s", key)
		}
	}
}
