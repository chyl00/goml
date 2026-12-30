package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAuthMiddlewareWithPermission(t *testing.T) {
	svc := New("test-secret", time.Hour)
	permsByRole := map[string][]string{
		"operator": {"tasks:view"},
		"empty":    {},
	}
	svc.SetPermissionResolver(func(_ context.Context, roles []string) ([]string, error) {
		if len(roles) == 1 && roles[0] == "broken" {
			return nil, errors.New("db down")
		}
		out := []string{}
		for _, r := range roles {
			out = append(out, permsByRole[r]...)
		}
		return out, nil
	})

	okHandler := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }

	call := func(tok string, required []string) int {
		handler := svc.AuthMiddlewareWithPermission(required, []string{"viewer"})(okHandler)
		req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil)
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		rec := httptest.NewRecorder()
		handler(rec, req)
		return rec.Code
	}

	opToken, _ := svc.Issue("alice", []string{"operator"})
	failToken, _ := svc.Issue("eve", []string{"empty"})

	if code := call(opToken, []string{"tasks:view"}); code != http.StatusOK {
		t.Fatalf("operator with tasks:view rejected: %d", code)
	}
	if code := call(opToken, []string{"tasks:write"}); code != http.StatusForbidden {
		t.Fatalf("operator without tasks:write status=%d, want 403", code)
	}
	if code := call(failToken, []string{"tasks:view"}); code != http.StatusForbidden {
		t.Fatalf("empty permission custom role status=%d, want 403", code)
	}
	// "*" 仅要求已登录（零权限用户也能读取 /auth/me）
	if code := call(failToken, []string{"*"}); code != http.StatusOK {
		t.Fatalf("authenticated wildcard route status=%d, want 200", code)
	}
	// admin 角色始终放行（不受权限解析结果影响）
	adminToken, _ := svc.Issue("root", []string{"admin"})
	if code := call(adminToken, []string{"roles:write"}); code != http.StatusOK {
		t.Fatalf("admin should bypass permission check, got %d", code)
	}
	// 权限解析器出错时 fail-closed
	brokenToken, _ := svc.Issue("broken-user", []string{"broken"})
	if code := call(brokenToken, []string{"tasks:view"}); code != http.StatusForbidden {
		t.Fatalf("resolver error status=%d, want 403", code)
	}
	// 缺少 token 仍返回 401
	if code := call("", []string{"tasks:view"}); code != http.StatusUnauthorized {
		t.Fatalf("missing token status=%d, want 401", code)
	}
}

func TestAuthMiddlewareWithoutResolverFallsBackToRoles(t *testing.T) {
	svc := New("test-secret", time.Hour)
	handler := svc.AuthMiddlewareWithPermission([]string{"tasks:view"}, []string{"viewer"})(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	token, _ := svc.Issue("alice", []string{"viewer"})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("fallback role check status=%d, want 200", rec.Code)
	}
}

func TestResolvePermissions(t *testing.T) {
	svc := New("test-secret", time.Hour)
	adminPerms, err := svc.ResolvePermissions(context.Background(), []string{"admin"})
	if err != nil {
		t.Fatalf("admin resolve: %v", err)
	}
	if len(adminPerms) != len(PermissionCatalog) {
		t.Fatalf("admin perms=%d, want catalog size %d", len(adminPerms), len(PermissionCatalog))
	}
	var nilSvc *Service
	perms, err := nilSvc.ResolvePermissions(context.Background(), []string{"viewer"})
	if err != nil || len(perms) != 0 {
		t.Fatalf("dev/nil service perms=%v err=%v, want empty", perms, err)
	}
}

func TestPermissionCatalogAndRoutePermissions(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range PermissionCatalog {
		if p.Key == "" || p.Label == "" || p.Group == "" {
			t.Errorf("incomplete permission definition: %+v", p)
		}
		if seen[p.Key] {
			t.Errorf("duplicate permission key: %s", p.Key)
		}
		seen[p.Key] = true
	}
	for route, perms := range RoutePermissions {
		if len(perms) == 0 {
			t.Errorf("route %s has empty permission requirement", route)
		}
		for _, p := range perms {
			if p != "*" && !ValidPermission(p) {
				t.Errorf("route %s references unknown permission %q", route, p)
			}
		}
	}
}

// TestPermissionCatalogGroupsAlignedWithMenu 权限目录分组名必须与前端侧边栏分组一致，
// 避免管理员在角色权限页看到“机器学习/推理服务”等与菜单对不上的分组名。
func TestPermissionCatalogGroupsAlignedWithMenu(t *testing.T) {
	allowedGroups := map[string]bool{
		"开始": true, "核心流程": true, "开发环境": true, "扩展模块": true, "系统管理": true,
	}
	for _, p := range PermissionCatalog {
		if !allowedGroups[p.Group] {
			t.Errorf("permission %s uses unknown group %q (must match sidebar group label)", p.Key, p.Group)
		}
	}
	expected := map[string]string{
		"dashboard:view":  "开始",
		"datasets:admin":  "核心流程",
		"datasets:view":   "核心流程",
		"models:view":     "核心流程",
		"training:view":   "核心流程",
		"inference:view":  "核心流程",
		"tasks:view":      "扩展模块",
		"playground:view": "扩展模块",
		"ide:view":        "开发环境",
		"apikeys:view":    "核心流程",
		"gateway:view":    "核心流程",
		"audit:view":      "系统管理",
		"users:view":      "系统管理",
	}
	for key, wantGroup := range expected {
		def, ok := permissionIndex[key]
		if !ok {
			t.Fatalf("permission %s missing from catalog", key)
		}
		if def.Group != wantGroup {
			t.Errorf("permission %s group = %q, want %q", key, def.Group, wantGroup)
		}
	}
}

// TestAuthMiddlewareFailsClosedWhenRoutePermissionMissing 回归：
// 权限模式下路由未登记 RoutePermissions 时必须拒绝，不能回退旧 RoleTable 放行。
func TestAuthMiddlewareFailsClosedWhenRoutePermissionMissing(t *testing.T) {
	svc := New("test-secret", time.Hour)
	handler := svc.AuthMiddlewareWithPermission(nil, []string{"viewer"})(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	token, _ := svc.Issue("alice", []string{"viewer"})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/unregistered", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("missing RoutePermissions status=%d, want 403", rec.Code)
	}
}
