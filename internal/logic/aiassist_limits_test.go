package logic

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"base/internal/auth"
	"base/internal/config"
	"base/internal/provider"
	"base/internal/types"
)

func userCtx(username string) context.Context {
	return auth.WithClaims(context.Background(), &auth.Claims{Subject: username})
}

func freeAIConfig() config.AIConfig {
	return config.AIConfig{
		AssistModel:             "qwen-7b",
		AllowedModels:           []string{"qwen-7b"},
		AssistMaxTokens:         2048,
		PerUserRPM:              20,
		PerUserConcurrency:      2,
		PerUserDailyTokens:      200000,
		RequestTimeoutSeconds:   90,
		WebSearchEnabled:        false,
		WebSearchTimeoutSeconds: 2,
	}
}

func TestFreeAIWhitelistAndConfigInfo(t *testing.T) {
	aiAssistGuardDefault.reset()
	t.Cleanup(aiAssistGuardDefault.reset)

	gw := &fakeAIGateway{
		models: []provider.ModelInfo{
			{Alias: "qwen-7b", Providers: []string{"vllm"}, HasLocal: true},
			{Alias: "qwen-plus", Providers: []string{"bailian"}},
		},
	}
	svc := newAISvc(gw, freeAIConfig())
	l := NewAIAssistLogic(context.Background(), svc)
	cfg := l.ConfigInfo()
	if cfg.DefaultModel != "qwen-7b" || len(cfg.Models) != 1 || cfg.Models[0].ID != "qwen-7b" {
		t.Fatalf("whitelist should expose only free model, got %#v", cfg.Models)
	}
	if cfg.PerUserRPM != 20 || cfg.PerUserConcurrency != 2 || cfg.PerUserDailyTokens != 200000 || cfg.RequestTimeoutSec != 90 {
		t.Fatalf("limits not exposed in config response: %#v", cfg)
	}

	// 白名单外模型（即使网关目录存在）必须拒绝，且不调用上游
	_, err := l.Assist(types.AIAssistReq{Action: "chat", Prompt: "hi", Model: "qwen-plus"})
	if !errors.Is(err, ErrInvalidArgument) || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("expected not allowed error, got %v", err)
	}
	if len(gw.calls) != 0 {
		t.Fatalf("disallowed model must not reach gateway: %#v", gw.calls)
	}

	// 缺省模型走免费本地 qwen-7b
	if _, err := l.Assist(types.AIAssistReq{Action: "chat", Prompt: "hi"}); err != nil {
		t.Fatalf("free model call failed: %v", err)
	}
	if len(gw.calls) != 1 || gw.calls[0].Model != "qwen-7b" {
		t.Fatalf("default model should be qwen-7b, got %#v", gw.calls)
	}
}

func TestFreeAIQuotaPerUserIsolation(t *testing.T) {
	aiAssistGuardDefault.reset()
	t.Cleanup(aiAssistGuardDefault.reset)

	cfg := freeAIConfig()
	cfg.PerUserRPM = 2
	cfg.PerUserConcurrency = 2
	cfg.PerUserDailyTokens = 0
	gw := &fakeAIGateway{models: []provider.ModelInfo{{Alias: "qwen-7b"}}}
	svc := newAISvc(gw, cfg)
	aliceLogic := NewAIAssistLogic(userCtx("alice"), svc)

	for i := 0; i < 2; i++ {
		if _, err := aliceLogic.Assist(types.AIAssistReq{Action: "chat", Prompt: "hi"}); err != nil {
			t.Fatalf("call %d should pass: %v", i+1, err)
		}
	}
	_, err := aliceLogic.Assist(types.AIAssistReq{Action: "chat", Prompt: "hi"})
	if !errors.Is(err, ErrAIQuotaExceeded) || !strings.Contains(err.Error(), "rate limit") {
		t.Fatalf("3rd call should hit per-user RPM, got %v", err)
	}
	// 用户隔离：bob 不受 alice 限额影响
	bobLogic := NewAIAssistLogic(userCtx("bob"), svc)
	if _, err := bobLogic.Assist(types.AIAssistReq{Action: "chat", Prompt: "hi"}); err != nil {
		t.Fatalf("other user should not be blocked: %v", err)
	}
}

func TestFreeAIDailyTokenBudget(t *testing.T) {
	aiAssistGuardDefault.reset()
	t.Cleanup(aiAssistGuardDefault.reset)

	cfg := freeAIConfig()
	cfg.PerUserRPM = 0
	cfg.PerUserConcurrency = 0
	cfg.PerUserDailyTokens = 100
	gw := &fakeAIGateway{
		models: []provider.ModelInfo{{Alias: "qwen-7b"}},
		resp:   &types.PlaygroundResp{Content: "ok", Model: "qwen-7b", Provider: "vllm", PromptTokens: 40, CompletionTokens: 40},
	}
	l := NewAIAssistLogic(userCtx("carol"), newAISvc(gw, cfg))
	if _, err := l.Assist(types.AIAssistReq{Action: "chat", Prompt: "hi"}); err != nil {
		t.Fatalf("first call: %v", err)
	}
	// 80 < 100，第二次仍放行，记账后达到 160 超出预算
	if _, err := l.Assist(types.AIAssistReq{Action: "chat", Prompt: "hi"}); err != nil {
		t.Fatalf("second call: %v", err)
	}
	_, err := l.Assist(types.AIAssistReq{Action: "chat", Prompt: "hi"})
	if !errors.Is(err, ErrAIQuotaExceeded) || !strings.Contains(err.Error(), "daily token budget") {
		t.Fatalf("third call should hit daily budget, got %v", err)
	}
}

func TestFreeAIConcurrencyGuard(t *testing.T) {
	g := newAIAssistGuard()
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	if reason := g.acquire("alice", 10, 1, 0, now); reason != "" {
		t.Fatalf("first acquire should pass, got %s", reason)
	}
	if reason := g.acquire("alice", 10, 1, 0, now); reason != "concurrency_limit" {
		t.Fatalf("second concurrent acquire should be rejected, got %q", reason)
	}
	if reason := g.acquire("bob", 10, 1, 0, now); reason != "" {
		t.Fatalf("other user should pass, got %s", reason)
	}
	g.release("alice")
	if reason := g.acquire("alice", 10, 1, 0, now); reason != "" {
		t.Fatalf("after release should pass, got %s", reason)
	}
}

func TestAIUnavailableWrapsGatewayFailure(t *testing.T) {
	aiAssistGuardDefault.reset()
	t.Cleanup(aiAssistGuardDefault.reset)
	gw := &fakeAIGateway{models: []provider.ModelInfo{{Alias: "qwen-7b"}}, err: errors.New("upstream unreachable: connection refused")}
	l := NewAIAssistLogic(userCtx("alice"), newAISvc(gw, freeAIConfig()))
	_, err := l.Assist(types.AIAssistReq{Action: "chat", Prompt: "hi"})
	if !errors.Is(err, ErrAIUnavailable) {
		t.Fatalf("gateway failure should map to ErrAIUnavailable (503), got %v", err)
	}
	if !strings.Contains(err.Error(), "AI assist call failed") {
		t.Fatalf("error should preserve failure context for logs: %v", err)
	}
}
