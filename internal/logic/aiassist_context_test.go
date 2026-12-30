package logic

import (
	"context"
	"errors"
	"strings"
	"testing"

	"base/internal/provider"
	"base/internal/types"
)

func TestAssistContextBudgetCompression(t *testing.T) {
	gw := &fakeAIGateway{
		models: []provider.ModelInfo{{Alias: "qwen-7b", ContextWindow: 8192, MaxOutput: 2048}},
		resp:   &types.PlaygroundResp{Content: "ok", Model: "qwen-7b", Provider: "vllm"},
	}
	cfg := defaultAIConfig()
	cfg.AssistModel = "qwen-7b"
	l := NewAIAssistLogic(context.Background(), newAISvc(gw, cfg))
	history := []types.ChatMessage{
		{Role: "user", Content: strings.Repeat("问", 1000)},
		{Role: "assistant", Content: "```go\n" + strings.Repeat("x", 5000) + "\n```\n结论"},
		{Role: "user", Content: strings.Repeat("问", 1000)},
		{Role: "assistant", Content: strings.Repeat("答", 1000)},
		{Role: "user", Content: "最近一轮问题"},
		{Role: "assistant", Content: "最近一轮回答"},
	}
	resp, err := l.Assist(types.AIAssistReq{
		Action:  "chat",
		Prompt:  "分析这些代码",
		Context: strings.Repeat("c", 1000),
		Code:    strings.Repeat("a", 50000),
		References: []types.AIReference{
			{Path: "a.go", Content: strings.Repeat("b", 20000)},
			{Path: "b.go", Content: strings.Repeat("d", 20000)},
		},
		History:   history,
		MaxTokens: 2048,
	})
	if err != nil {
		t.Fatalf("Assist error: %v", err)
	}
	if len(gw.calls) != 1 {
		t.Fatalf("gateway calls = %d, want 1", len(gw.calls))
	}
	call := gw.calls[0]
	if call.MaxTokens == nil || *call.MaxTokens < aiMinOutputTokens {
		t.Fatalf("invalid max tokens: %v", call.MaxTokens)
	}
	promptTokens := estimateAssistChatTokens(call.Messages)
	if promptTokens+*call.MaxTokens > 8192-aiContextSafetyTokens {
		t.Fatalf("budget exceeded: prompt=%d maxTokens=%d", promptTokens, *call.MaxTokens)
	}
	if len(resp.Warnings) == 0 {
		t.Fatal("expected context compression warnings")
	}
	joined := strings.Join(resp.Warnings, "；")
	for _, want := range []string{"自动压缩", "截断"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("warnings missing %q: %v", want, resp.Warnings)
		}
	}
	lastUser := call.Messages[len(call.Messages)-1].Content
	if !strings.Contains(lastUser, "…（已截断）…") {
		t.Fatalf("expected truncation marker in user prompt, got: %s", lastUser[:min(len(lastUser), 200)])
	}
}

func TestAssistContextBudgetClampsMaxTokens(t *testing.T) {
	gw := &fakeAIGateway{
		models: []provider.ModelInfo{{Alias: "qwen-7b", ContextWindow: 4096, MaxOutput: 2048}},
		resp:   &types.PlaygroundResp{Content: "ok", Model: "qwen-7b", Provider: "vllm"},
	}
	cfg := defaultAIConfig()
	cfg.AssistModel = "qwen-7b"
	l := NewAIAssistLogic(context.Background(), newAISvc(gw, cfg))
	resp, err := l.Assist(types.AIAssistReq{
		Action:    "chat",
		Prompt:    strings.Repeat("问", 800),
		MaxTokens: 4096,
	})
	if err != nil {
		t.Fatalf("Assist error: %v", err)
	}
	call := gw.calls[0]
	if call.MaxTokens == nil || *call.MaxTokens >= 4096 {
		t.Fatalf("maxTokens should be clamped below requested 4096, got %v", call.MaxTokens)
	}
	promptTokens := estimateAssistChatTokens(call.Messages)
	if promptTokens+*call.MaxTokens > 4096-aiContextSafetyTokens {
		t.Fatalf("budget exceeded: prompt=%d maxTokens=%d", promptTokens, *call.MaxTokens)
	}
	if len(resp.Warnings) == 0 || !strings.Contains(strings.Join(resp.Warnings, "；"), "最大输出 token") {
		t.Fatalf("expected maxTokens clamp warning: %v", resp.Warnings)
	}
}

func TestAssistContextLengthErrorMapping(t *testing.T) {
	gw := &fakeAIGateway{
		models: []provider.ModelInfo{{Alias: "qwen-7b", ContextWindow: 8192, MaxOutput: 2048}},
		err:    errors.New("upstream status 500: This model's maximum context length is 8192 tokens. However, you requested 12000 tokens."),
	}
	cfg := defaultAIConfig()
	cfg.AssistModel = "qwen-7b"
	l := NewAIAssistLogic(context.Background(), newAISvc(gw, cfg))
	_, err := l.Assist(types.AIAssistReq{Action: "chat", Prompt: "hi"})
	if !errors.Is(err, ErrAIContextExceeded) {
		t.Fatalf("expected ErrAIContextExceeded, got %v", err)
	}
	if !strings.Contains(err.Error(), "输入内容超过模型上下文窗口") {
		t.Fatalf("expected actionable Chinese detail, got %v", err)
	}
}
