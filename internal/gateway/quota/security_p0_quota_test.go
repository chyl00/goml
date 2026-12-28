package quota

import (
	"net/http"
	"testing"
	"time"

	"base/internal/config"
	gwauth "base/internal/gateway/auth"
)

// TestP0StaticKeyNotExemptFromQuota 回归：静态 env Key 不再跳过 RPM 限流、Token 记账与项目预算。
func TestP0StaticKeyNotExemptFromQuota(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	static := gwauth.Identity{
		APIKeyID: "env-static",
		Project:  "default",
		Static:   true,
		RPMLimit: 1,
	}

	q := New(nil, nil)
	if code, msg := q.AllowRequest("env-static", static, now); code != 0 {
		t.Fatalf("first static request should pass, got %d %q", code, msg)
	}
	if code, _ := q.AllowRequest("env-static", static, now.Add(time.Second)); code != http.StatusTooManyRequests {
		t.Fatalf("static key must be RPM-limited: want 429, got %d", code)
	}

	q.Record("env-static", 10, 5, 0.25, now)
	tokens, cost := q.UsageSnapshot("env-static")
	if tokens != 15 || cost != 0.25 {
		t.Fatalf("static key usage must be recorded: got tokens=%d cost=%v", tokens, cost)
	}

	// 匿名 dev 身份同样不允许跳过记录
	q.Record("dev", 7, 0, 0, now)
	if devTokens, _ := q.UsageSnapshot("dev"); devTokens != 7 {
		t.Fatalf("anonymous dev usage must be recorded: got %d", devTokens)
	}
}

// TestP0StaticKeyHonorsProjectDailyBudget 回归：静态 Key 也受项目级日 Token 预算约束。
func TestP0StaticKeyHonorsProjectDailyBudget(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	q := New(map[string]config.ProjectQuotaConfig{
		"default": {TokenBudgetDaily: 2, TPMLimit: 100},
	}, nil)
	static := gwauth.Identity{APIKeyID: "env-static", Project: "default", Static: true}
	if code, msg := q.Check("env-static", static, now); code != 0 {
		t.Fatalf("first check should pass, got %d %q", code, msg)
	}
	// 第一次 Check 预扣 1 token；预算 2 时第二次预留会达到上限被拒
	if code, _ := q.Check("env-static", static, now); code != http.StatusTooManyRequests {
		t.Fatalf("static key must honor project daily budget: want 429, got %d", code)
	}
}
