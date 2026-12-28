package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAuthMiddlewareTokenVersionRevocation(t *testing.T) {
	svc := New("test-secret", time.Hour)
	if svc == nil {
		t.Fatal("expected non-nil auth service")
	}
	currentVersion := 1
	var checkerErr error
	svc.SetTokenVersionChecker(func(ctx context.Context, username string) (int, error) {
		return currentVersion, checkerErr
	})

	handler := svc.AuthMiddleware([]string{"viewer"})(func(w http.ResponseWriter, r *http.Request) {
		if c := FromContext(r.Context()); c == nil || c.Subject != "alice" {
			t.Errorf("claims missing in context: %+v", c)
		}
		w.WriteHeader(http.StatusOK)
	})

	token, err := svc.IssueWithVersion("alice", []string{"viewer"}, 1)
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	do := func(tok string) int {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		handler(rec, req)
		return rec.Code
	}

	if code := do(token); code != http.StatusOK {
		t.Fatalf("valid token rejected: %d", code)
	}

	// 改角色/改密后版本自增：旧 token 立即失效
	currentVersion = 2
	if code := do(token); code != http.StatusUnauthorized {
		t.Fatalf("revoked token status = %d, want 401", code)
	}

	// 校验器查询失败：fail-closed 返回 401
	currentVersion = 1
	checkerErr = errors.New("db down")
	if code := do(token); code != http.StatusUnauthorized {
		t.Fatalf("checker error status = %d, want 401", code)
	}
	checkerErr = nil

	// 新版本签发的 token 放行
	newToken, err := svc.IssueWithVersion("alice", []string{"viewer"}, 2)
	if err != nil {
		t.Fatalf("issue new token: %v", err)
	}
	currentVersion = 2
	if code := do(newToken); code != http.StatusOK {
		t.Fatalf("new token rejected: %d", code)
	}
}
