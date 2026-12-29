package logic

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"base/internal/config"
	"base/internal/provider"
	"base/internal/svc"
	"base/internal/types"
)

type fakeAIGateway struct {
	svc.GatewayClient
	models    []provider.ModelInfo
	providers []provider.ProviderInfo
	calls     []types.PlaygroundReq
	resp      *types.PlaygroundResp
	err       error
}

func (f *fakeAIGateway) ModelCatalog() []provider.ModelInfo { return f.models }

func (f *fakeAIGateway) ProviderCatalog() []provider.ProviderInfo { return f.providers }

func (f *fakeAIGateway) PlaygroundCall(_ context.Context, req types.PlaygroundReq) (*types.PlaygroundResp, error) {
	f.calls = append(f.calls, req)
	if f.err != nil {
		return nil, f.err
	}
	if f.resp == nil {
		return &types.PlaygroundResp{Content: "ok"}, nil
	}
	copied := *f.resp
	return &copied, nil
}

func newAISvc(gw svc.GatewayClient, ai config.AIConfig) *svc.ServiceContext {
	return &svc.ServiceContext{Config: config.Config{AI: ai}, Gateway: gw}
}

func defaultAIConfig() config.AIConfig {
	return config.AIConfig{
		AssistModel:             "qwen-plus",
		AssistMaxTokens:         2048,
		WebSearchEnabled:        true,
		WebSearchEndpoint:       "http://search.invalid/html/",
		WebSearchTimeoutSeconds: 2,
	}
}

func TestConfigInfo(t *testing.T) {
	t.Run("gateway nil", func(t *testing.T) {
		cfg := defaultAIConfig()
		cfg.WebSearchEndpoint = ""
		cfg.WebSearchEnabled = false
		l := NewAIAssistLogic(context.Background(), newAISvc(nil, cfg))
		resp := l.ConfigInfo()
		if resp.DefaultModel != "qwen-plus" || len(resp.Models) != 1 || resp.Models[0].ID != "qwen-plus" {
			t.Fatalf("unexpected models: %#v", resp.Models)
		}
		if resp.WebSearchEnabled || resp.WebSearchEndpoint != defaultWebSearchEndpoint {
			t.Fatalf("unexpected web search config: enabled=%v endpoint=%q", resp.WebSearchEnabled, resp.WebSearchEndpoint)
		}
		if resp.MaxCodeBytes != maxAIAssistCodeBytes || resp.MaxContextBytes != maxAIAssistContextBytes {
			t.Fatalf("unexpected limits: %#v", resp)
		}
		if resp.MaxReferenceFiles != maxAIAssistReferenceFiles || resp.MaxReferenceBytes != maxAIAssistReferenceBytes {
			t.Fatalf("unexpected reference limits: %#v", resp)
		}
		if len(resp.Skills) != 4 {
			t.Fatalf("unexpected skills: %#v", resp.Skills)
		}
		skillActions := make([]string, 0, len(resp.Skills))
		for _, skill := range resp.Skills {
			if !skill.Builtin || skill.ID == "" || skill.Name == "" || skill.Action == "" {
				t.Fatalf("builtin skill incomplete: %#v", skill)
			}
			if skill.Action == "complete" || skill.Action == "search" {
				t.Fatalf("complete/search must not be exposed as skills: %#v", skill)
			}
			skillActions = append(skillActions, skill.Action)
		}
		wantSkills := []string{"explain", "review", "fix", "generate"}
		if strings.Join(skillActions, ",") != strings.Join(wantSkills, ",") {
			t.Fatalf("skill actions = %v, want %v", skillActions, wantSkills)
		}
		if len(resp.Providers) != 0 {
			t.Fatalf("expected no providers, got %#v", resp.Providers)
		}
	})

	t.Run("gateway catalog with missing default model prepended", func(t *testing.T) {
		gw := &fakeAIGateway{
			models: []provider.ModelInfo{
				{Alias: "gpt-x", Capabilities: []string{"chat"}, ContextWindow: 128000, Providers: []string{"volcengine"}, HasLocal: false},
			},
			providers: []provider.ProviderInfo{
				{Name: "bailian", Type: "bailian", BaseURL: "https://dashscope.example", HasKey: true, Disabled: false, Healthy: true},
				{Name: "local", Type: "ollama", Disabled: true},
			},
		}
		l := NewAIAssistLogic(context.Background(), newAISvc(gw, defaultAIConfig()))
		resp := l.ConfigInfo()
		if len(resp.Models) != 2 || resp.Models[0].ID != "qwen-plus" || resp.Models[1].ID != "gpt-x" {
			t.Fatalf("unexpected models: %#v", resp.Models)
		}
		if resp.Models[1].ContextWindow != 128000 || resp.Models[1].HasLocal {
			t.Fatalf("model mapping mismatch: %#v", resp.Models[1])
		}
		if len(resp.Providers) != 2 {
			t.Fatalf("providers len = %d", len(resp.Providers))
		}
		p0 := resp.Providers[0]
		if p0.Name != "bailian" || p0.Type != "bailian" || p0.BaseURL != "https://dashscope.example" || !p0.HasKey || p0.Disabled || !p0.Healthy {
			t.Fatalf("provider mapping mismatch: %#v", p0)
		}
		if !resp.Providers[1].Disabled {
			t.Fatalf("disabled provider flag lost: %#v", resp.Providers[1])
		}
	})

	t.Run("gateway catalog containing default model not duplicated", func(t *testing.T) {
		gw := &fakeAIGateway{models: []provider.ModelInfo{{Alias: "qwen-plus"}, {Alias: "qwen-max"}}}
		l := NewAIAssistLogic(context.Background(), newAISvc(gw, defaultAIConfig()))
		resp := l.ConfigInfo()
		if len(resp.Models) != 2 || resp.Models[0].ID != "qwen-plus" || resp.Models[1].ID != "qwen-max" {
			t.Fatalf("unexpected models: %#v", resp.Models)
		}
	})
}

func TestAssistValidation(t *testing.T) {
	temp := 0.0
	okTemp := -1.0
	badHigh := 2.01
	cases := []struct {
		name string
		req  types.AIAssistReq
	}{
		{"unsupported action", types.AIAssistReq{Action: "delete", Code: "x"}},
		{"complete missing code", types.AIAssistReq{Action: "complete"}},
		{"fix missing code", types.AIAssistReq{Action: "fix", Code: "  "}},
		{"search missing prompt and context", types.AIAssistReq{Action: "search"}},
		{"code too large", types.AIAssistReq{Action: "explain", Code: strings.Repeat("a", maxAIAssistCodeBytes+1)}},
		{"context too large", types.AIAssistReq{Action: "chat", Prompt: "hi", Context: strings.Repeat("c", maxAIAssistContextBytes+1)}},
		{"prompt too large", types.AIAssistReq{Action: "generate", Prompt: strings.Repeat("p", maxAIAssistContextBytes+1)}},
		{"language too long", types.AIAssistReq{Action: "chat", Prompt: "hi", Language: strings.Repeat("l", 33)}},
		{"fileName too long", types.AIAssistReq{Action: "chat", Prompt: "hi", FileName: strings.Repeat("f", 257)}},
		{"model too long", types.AIAssistReq{Action: "chat", Prompt: "hi", Model: strings.Repeat("m", 65)}},
		{"temperature too low", types.AIAssistReq{Action: "chat", Prompt: "hi", Temperature: &okTemp}},
		{"temperature too high", types.AIAssistReq{Action: "chat", Prompt: "hi", Temperature: &badHigh}},
		{"max tokens too high", types.AIAssistReq{Action: "chat", Prompt: "hi", MaxTokens: maxAIAssistTokens + 1}},
		{"max tokens negative", types.AIAssistReq{Action: "chat", Prompt: "hi", MaxTokens: -1}},
		{"history invalid role", types.AIAssistReq{Action: "chat", Prompt: "hi", History: []types.ChatMessage{{Role: "system", Content: "x"}}}},
		{"too many references", types.AIAssistReq{Action: "chat", Prompt: "hi", References: func() []types.AIReference {
			out := make([]types.AIReference, 0, maxAIAssistReferenceFiles+1)
			for i := 0; i <= maxAIAssistReferenceFiles; i++ {
				out = append(out, types.AIReference{Path: fmt.Sprintf("f%d.py", i), Content: "x"})
			}
			return out
		}()}},
		{"reference missing path", types.AIAssistReq{Action: "chat", Prompt: "hi", References: []types.AIReference{{Content: "x"}}}},
		{"reference path too long", types.AIAssistReq{Action: "chat", Prompt: "hi", References: []types.AIReference{{Path: strings.Repeat("p", maxAIAssistReferencePath+1), Content: "x"}}}},
		{"reference language too long", types.AIAssistReq{Action: "chat", Prompt: "hi", References: []types.AIReference{{Path: "a.py", Content: "x", Language: strings.Repeat("l", 33)}}}},
		{"references too large", types.AIAssistReq{Action: "chat", Prompt: "hi", References: []types.AIReference{{Path: "a.py", Content: strings.Repeat("a", maxAIAssistReferenceBytes/2+1)}, {Path: "b.py", Content: strings.Repeat("b", maxAIAssistReferenceBytes/2+1)}}}},
		{"history too large", types.AIAssistReq{Action: "chat", Prompt: "hi", History: func() []types.ChatMessage {
			out := make([]types.ChatMessage, 9)
			for i := range out {
				out[i] = types.ChatMessage{Role: "user", Content: strings.Repeat("h", 4000)}
			}
			return out
		}()}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gw := &fakeAIGateway{}
			l := NewAIAssistLogic(context.Background(), newAISvc(gw, defaultAIConfig()))
			_, err := l.Assist(tc.req)
			if !errors.Is(err, ErrInvalidArgument) {
				t.Fatalf("expected ErrInvalidArgument, got %v", err)
			}
			if len(gw.calls) != 0 {
				t.Fatalf("gateway must not be called on invalid request")
			}
		})
	}

	// 边界：temperature 0 与 2 合法、generate/search 允许 code 为空
	for _, req := range []types.AIAssistReq{
		{Action: "chat", Prompt: "hi", Temperature: &temp},
		{Action: "generate", Prompt: "write a function"},
		{Action: "search", Prompt: "latest docs"},
		{Action: "explain", References: []types.AIReference{{Path: "a.py", Content: "print(1)", Language: "python"}}},
	} {
		gw := &fakeAIGateway{resp: &types.PlaygroundResp{Content: "ok", Model: "qwen-plus", Provider: "p"}}
		l := NewAIAssistLogic(context.Background(), newAISvc(gw, defaultAIConfig()))
		if _, err := l.Assist(req); err != nil {
			t.Fatalf("request %#v should be valid, got %v", req.Action, err)
		}
	}
}

func TestAssistGatewayErrors(t *testing.T) {
	t.Run("gateway nil", func(t *testing.T) {
		l := NewAIAssistLogic(context.Background(), newAISvc(nil, defaultAIConfig()))
		_, err := l.Assist(types.AIAssistReq{Action: "chat", Prompt: "hi"})
		if err == nil || !strings.Contains(err.Error(), "gateway not initialized") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("unknown model rejected when catalog is non-empty", func(t *testing.T) {
		gw := &fakeAIGateway{models: []provider.ModelInfo{{Alias: "qwen-plus"}, {Alias: "gpt-x"}}}
		l := NewAIAssistLogic(context.Background(), newAISvc(gw, defaultAIConfig()))
		_, err := l.Assist(types.AIAssistReq{Action: "chat", Prompt: "hi", Model: "nope"})
		if !errors.Is(err, ErrInvalidArgument) || !strings.Contains(err.Error(), "unknown model") {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(err.Error(), "qwen-plus") || !strings.Contains(err.Error(), "gpt-x") {
			t.Fatalf("error should list available models: %v", err)
		}
		if len(gw.calls) != 0 {
			t.Fatalf("gateway PlaygroundCall should not be called")
		}
	})

	t.Run("playground call failure propagated", func(t *testing.T) {
		gw := &fakeAIGateway{err: errors.New("provider timeout")}
		l := NewAIAssistLogic(context.Background(), newAISvc(gw, defaultAIConfig()))
		_, err := l.Assist(types.AIAssistReq{Action: "chat", Prompt: "hi"})
		if err == nil || !strings.Contains(err.Error(), "AI assist call failed") || !strings.Contains(err.Error(), "provider timeout") {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

func TestAssistSuccessBuildsMessagesAndUsesConfig(t *testing.T) {
	gw := &fakeAIGateway{
		models: []provider.ModelInfo{{Alias: "qwen-plus"}, {Alias: "gpt-x"}},
		resp: &types.PlaygroundResp{
			Content: "def f():\n    return 1", Model: "qwen-plus", Provider: "bailian",
			LatencyMs: 123.4, PromptTokens: 10, CompletionTokens: 20, TotalCost: 0.01,
		},
	}
	l := NewAIAssistLogic(context.Background(), newAISvc(gw, defaultAIConfig()))
	resp, err := l.Assist(types.AIAssistReq{
		Action:   "complete",
		Code:     "def f():\n    pass",
		Language: "python",
		Context:  "missing return",
		FileName: "train.py",
		History: []types.ChatMessage{
			{Role: "User", Content: " hi "},
			{Role: "assistant", Content: "hello"},
		},
	})
	if err != nil {
		t.Fatalf("Assist error: %v", err)
	}
	if resp.Action != "complete" || resp.Suggestion != "def f():\n    return 1" {
		t.Fatalf("unexpected resp: %#v", resp)
	}
	if resp.Model != "qwen-plus" || resp.Provider != "bailian" || resp.LatencyMs != 123.4 || resp.PromptTokens != 10 || resp.CompletionTokens != 20 || resp.TotalCost != 0.01 {
		t.Fatalf("meta mismatch: %#v", resp)
	}
	if !strings.Contains(resp.Explanation, "qwen-plus") || !strings.Contains(resp.Explanation, "bailian") || strings.Contains(resp.Explanation, "已检索") {
		t.Fatalf("explanation mismatch: %q", resp.Explanation)
	}
	if len(resp.Sources) != 0 || len(resp.Warnings) != 0 {
		t.Fatalf("unexpected sources/warnings: %#v %#v", resp.Sources, resp.Warnings)
	}
	if len(gw.calls) != 1 {
		t.Fatalf("gateway calls = %d", len(gw.calls))
	}
	call := gw.calls[0]
	if call.Model != "qwen-plus" {
		t.Fatalf("call model = %q", call.Model)
	}
	if call.MaxTokens == nil || *call.MaxTokens != 2048 {
		t.Fatalf("default max tokens = %v, want 2048", call.MaxTokens)
	}
	if call.Temperature != nil {
		t.Fatalf("temperature should remain nil, got %v", *call.Temperature)
	}
	if len(call.Messages) != 4 {
		t.Fatalf("messages len = %d, want system+2 history+user: %#v", len(call.Messages), call.Messages)
	}
	if call.Messages[0].Role != "system" || !strings.Contains(call.Messages[0].Content, "补全接下来的代码") {
		t.Fatalf("system prompt mismatch: %#v", call.Messages[0])
	}
	if call.Messages[1].Role != "user" || call.Messages[1].Content != "hi" {
		t.Fatalf("history[0] mismatch: %#v", call.Messages[1])
	}
	if call.Messages[2].Role != "assistant" || call.Messages[2].Content != "hello" {
		t.Fatalf("history[1] mismatch: %#v", call.Messages[2])
	}
	last := call.Messages[3]
	if last.Role != "user" || !strings.Contains(last.Content, "文件: train.py") || !strings.Contains(last.Content, "语言: python") ||
		!strings.Contains(last.Content, "上下文: missing return") || !strings.Contains(last.Content, "def f():") {
		t.Fatalf("user prompt mismatch: %#v", last)
	}
}

func TestAssistGenerateAndExplicitOptions(t *testing.T) {
	gw := &fakeAIGateway{
		models: []provider.ModelInfo{{Alias: "qwen-plus"}, {Alias: "gpt-x"}},
		resp:   &types.PlaygroundResp{Content: "print('hi')", Model: "gpt-x", Provider: "volcengine", PromptTokens: 5, CompletionTokens: 3},
	}
	l := NewAIAssistLogic(context.Background(), newAISvc(gw, defaultAIConfig()))
	temp := 0.5
	resp, err := l.Assist(types.AIAssistReq{
		Action:      "generate",
		Model:       "gpt-x",
		Prompt:      "make a script",
		Code:        "print(1)",
		Context:     "keep it short",
		Language:    "python",
		Temperature: &temp,
		MaxTokens:   1024,
	})
	if err != nil {
		t.Fatalf("Assist error: %v", err)
	}
	if resp.Model != "gpt-x" || resp.Provider != "volcengine" {
		t.Fatalf("unexpected routed meta: %#v", resp)
	}
	call := gw.calls[0]
	if call.Model != "gpt-x" || call.MaxTokens == nil || *call.MaxTokens != 1024 {
		t.Fatalf("unexpected call options: %#v", call)
	}
	if call.Temperature == nil || *call.Temperature != 0.5 {
		t.Fatalf("temperature not propagated: %#v", call.Temperature)
	}
	prompt := call.Messages[len(call.Messages)-1].Content
	for _, want := range []string{"需求: make a script", "上下文: keep it short", "已有代码:", "print(1)"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("generate prompt missing %q:\n%s", want, prompt)
		}
	}
}

func TestAssistModelAndTokenDefaults(t *testing.T) {
	t.Run("empty config tokens fallback 2048 and empty model fallback qwen-7b local", func(t *testing.T) {
		aiAssistGuardDefault.reset()
		t.Cleanup(aiAssistGuardDefault.reset)
		cfg := defaultAIConfig()
		cfg.AssistModel = ""
		cfg.AssistMaxTokens = 0
		gw := &fakeAIGateway{}
		l := NewAIAssistLogic(context.Background(), newAISvc(gw, cfg))
		if _, err := l.Assist(types.AIAssistReq{Action: "chat", Prompt: "hi"}); err != nil {
			t.Fatalf("Assist error: %v", err)
		}
		if gw.calls[0].Model != defaultAIAssistModel || gw.calls[0].MaxTokens == nil || *gw.calls[0].MaxTokens != defaultAIAssistTokens {
			t.Fatalf("unexpected defaults: %#v", gw.calls[0])
		}
	})

	t.Run("configured tokens used", func(t *testing.T) {
		cfg := defaultAIConfig()
		cfg.AssistMaxTokens = 4096
		gw := &fakeAIGateway{}
		l := NewAIAssistLogic(context.Background(), newAISvc(gw, cfg))
		if _, err := l.Assist(types.AIAssistReq{Action: "chat", Prompt: "hi"}); err != nil {
			t.Fatalf("Assist error: %v", err)
		}
		if gw.calls[0].MaxTokens == nil || *gw.calls[0].MaxTokens != 4096 {
			t.Fatalf("configured tokens not used: %#v", gw.calls[0].MaxTokens)
		}
	})

	t.Run("empty catalog accepts requested model", func(t *testing.T) {
		gw := &fakeAIGateway{resp: &types.PlaygroundResp{Content: "ok", Model: "custom-model", Provider: "local"}}
		l := NewAIAssistLogic(context.Background(), newAISvc(gw, defaultAIConfig()))
		if _, err := l.Assist(types.AIAssistReq{Action: "chat", Prompt: "hi", Model: "custom-model"}); err != nil {
			t.Fatalf("Assist error: %v", err)
		}
		if gw.calls[0].Model != "custom-model" {
			t.Fatalf("call model = %q", gw.calls[0].Model)
		}
	})
}

func TestAssistWebSearchInjectionAndDegrade(t *testing.T) {
	orig := webSearchFunc
	defer func() { webSearchFunc = orig }()

	t.Run("search success injects sources with citation numbers", func(t *testing.T) {
		var gotEndpoint, gotQuery string
		webSearchFunc = func(_ context.Context, endpoint, query string, maxResults int) ([]types.AISource, error) {
			gotEndpoint, gotQuery = endpoint, query
			if maxResults != defaultWebSearchResults {
				t.Errorf("maxResults = %d", maxResults)
			}
			return []types.AISource{{Title: "PyTorch Docs", URL: "https://pytorch.org/docs", Snippet: "weights_only tip"}}, nil
		}
		gw := &fakeAIGateway{resp: &types.PlaygroundResp{Content: "answer [1]", Model: "qwen-plus", Provider: "bailian"}}
		l := NewAIAssistLogic(context.Background(), newAISvc(gw, defaultAIConfig()))
		resp, err := l.Assist(types.AIAssistReq{Action: "search", Prompt: "torch load weights_only"})
		if err != nil {
			t.Fatalf("Assist error: %v", err)
		}
		if gotEndpoint != "http://search.invalid/html/" || gotQuery != "torch load weights_only" {
			t.Fatalf("search call endpoint=%q query=%q", gotEndpoint, gotQuery)
		}
		if len(resp.Sources) != 1 || resp.Sources[0].URL != "https://pytorch.org/docs" {
			t.Fatalf("sources mismatch: %#v", resp.Sources)
		}
		if !strings.Contains(resp.Explanation, "已检索 1 条网络资料") {
			t.Fatalf("explanation missing source count: %q", resp.Explanation)
		}
		system := gw.calls[0].Messages[0].Content
		for _, want := range []string{"参考资料", "[1] PyTorch Docs", "URL: https://pytorch.org/docs", "weights_only tip"} {
			if !strings.Contains(system, want) {
				t.Errorf("system prompt missing %q:\n%s", want, system)
			}
		}
		if len(resp.Warnings) != 0 {
			t.Fatalf("unexpected warnings: %#v", resp.Warnings)
		}
	})

	t.Run("webSearch flag on chat triggers search and injects sources into model input", func(t *testing.T) {
		called := 0
		var gotQuery string
		webSearchFunc = func(_ context.Context, _, query string, _ int) ([]types.AISource, error) {
			called++
			gotQuery = query
			return []types.AISource{{Title: "T", URL: "https://e.com", Snippet: "s"}}, nil
		}
		gw := &fakeAIGateway{resp: &types.PlaygroundResp{Content: "ok", Model: "qwen-plus", Provider: "p"}}
		l := NewAIAssistLogic(context.Background(), newAISvc(gw, defaultAIConfig()))
		resp, err := l.Assist(types.AIAssistReq{Action: "chat", Prompt: "what is new", Code: "print(1)", WebSearch: true})
		if err != nil {
			t.Fatalf("Assist error: %v", err)
		}
		if called != 1 || len(resp.Sources) != 1 {
			t.Fatalf("expected web search called once with sources: called=%d sources=%#v", called, resp.Sources)
		}
		if gotQuery != "what is new" {
			t.Fatalf("search query = %q, want chat prompt", gotQuery)
		}
		system := gw.calls[0].Messages[0].Content
		for _, want := range []string{"参考资料", "[1] T", "URL: https://e.com"} {
			if !strings.Contains(system, want) {
				t.Errorf("system prompt missing %q:\n%s", want, system)
			}
		}
	})

	t.Run("webSearch off sends chat input without search or reference sources", func(t *testing.T) {
		called := 0
		webSearchFunc = func(_ context.Context, _, _ string, _ int) ([]types.AISource, error) {
			called++
			return []types.AISource{{Title: "SHOULD_NOT_APPEAR", URL: "https://e.com", Snippet: "s"}}, nil
		}
		gw := &fakeAIGateway{resp: &types.PlaygroundResp{Content: "ok", Model: "qwen-plus", Provider: "p"}}
		l := NewAIAssistLogic(context.Background(), newAISvc(gw, defaultAIConfig()))
		resp, err := l.Assist(types.AIAssistReq{Action: "chat", Prompt: "直接使用聊天框内容", WebSearch: false})
		if err != nil {
			t.Fatalf("Assist error: %v", err)
		}
		if called != 0 || len(resp.Sources) != 0 {
			t.Fatalf("web search must be skipped when disabled: called=%d sources=%#v", called, resp.Sources)
		}
		system := gw.calls[0].Messages[0].Content
		if strings.Contains(system, "参考资料") || strings.Contains(system, "SHOULD_NOT_APPEAR") {
			t.Fatalf("sources must not be injected when webSearch is off: %s", system)
		}
		userPrompt := gw.calls[0].Messages[len(gw.calls[0].Messages)-1].Content
		if !strings.Contains(userPrompt, "直接使用聊天框内容") {
			t.Fatalf("chat input missing from user prompt: %s", userPrompt)
		}
	})

	t.Run("disabled by config adds warning and skips HTTP search", func(t *testing.T) {
		called := 0
		webSearchFunc = func(_ context.Context, _, _ string, _ int) ([]types.AISource, error) {
			called++
			return nil, nil
		}
		cfg := defaultAIConfig()
		cfg.WebSearchEnabled = false
		gw := &fakeAIGateway{resp: &types.PlaygroundResp{Content: "ok", Model: "qwen-plus", Provider: "p"}}
		l := NewAIAssistLogic(context.Background(), newAISvc(gw, cfg))
		resp, err := l.Assist(types.AIAssistReq{Action: "search", Prompt: "q"})
		if err != nil {
			t.Fatalf("Assist error: %v", err)
		}
		if called != 0 || len(resp.Sources) != 0 {
			t.Fatalf("search should be skipped: called=%d sources=%#v", called, resp.Sources)
		}
		if len(resp.Warnings) != 1 || !strings.Contains(resp.Warnings[0], "禁用") {
			t.Fatalf("warnings mismatch: %#v", resp.Warnings)
		}
		if len(gw.calls) != 1 {
			t.Fatalf("playground should still be called once")
		}
	})

	t.Run("search failure degrades to warning", func(t *testing.T) {
		webSearchFunc = func(_ context.Context, _, _ string, _ int) ([]types.AISource, error) {
			return nil, fmt.Errorf("network down")
		}
		cfg := defaultAIConfig()
		cfg.WebSearchTimeoutSeconds = 0 // 走默认 8s 超时分支
		gw := &fakeAIGateway{resp: &types.PlaygroundResp{Content: "ok", Model: "qwen-plus", Provider: "p"}}
		l := NewAIAssistLogic(context.Background(), newAISvc(gw, cfg))
		resp, err := l.Assist(types.AIAssistReq{Action: "search", Prompt: "q"})
		if err != nil {
			t.Fatalf("Assist error: %v", err)
		}
		if len(resp.Sources) != 0 || len(resp.Warnings) != 1 || !strings.Contains(resp.Warnings[0], "降级") || !strings.Contains(resp.Warnings[0], "network down") {
			t.Fatalf("unexpected degrade result: sources=%#v warnings=%#v", resp.Sources, resp.Warnings)
		}
		if len(gw.calls) != 1 || resp.Suggestion != "ok" {
			t.Fatalf("playground result should still be returned")
		}
	})

	t.Run("empty results degrades to warning", func(t *testing.T) {
		webSearchFunc = func(_ context.Context, _, _ string, _ int) ([]types.AISource, error) {
			return []types.AISource{}, nil
		}
		gw := &fakeAIGateway{resp: &types.PlaygroundResp{Content: "ok", Model: "qwen-plus", Provider: "p"}}
		l := NewAIAssistLogic(context.Background(), newAISvc(gw, defaultAIConfig()))
		resp, err := l.Assist(types.AIAssistReq{Action: "search", Prompt: "q"})
		if err != nil {
			t.Fatalf("Assist error: %v", err)
		}
		if len(resp.Warnings) != 1 || !strings.Contains(resp.Warnings[0], "未返回结果") {
			t.Fatalf("warnings mismatch: %#v", resp.Warnings)
		}
	})

	t.Run("long query truncated to 300 runes", func(t *testing.T) {
		var gotQuery string
		webSearchFunc = func(_ context.Context, _, query string, _ int) ([]types.AISource, error) {
			gotQuery = query
			return []types.AISource{{Title: "T", URL: "https://e.com", Snippet: "s"}}, nil
		}
		gw := &fakeAIGateway{resp: &types.PlaygroundResp{Content: "ok", Model: "qwen-plus", Provider: "p"}}
		l := NewAIAssistLogic(context.Background(), newAISvc(gw, defaultAIConfig()))
		if _, err := l.Assist(types.AIAssistReq{Action: "search", Prompt: strings.Repeat("问", 350)}); err != nil {
			t.Fatalf("Assist error: %v", err)
		}
		if n := len([]rune(gotQuery)); n != 300 {
			t.Fatalf("query rune length = %d, want 300", n)
		}
	})
}

func TestAssistReferencesPromptInjection(t *testing.T) {
	gw := &fakeAIGateway{resp: &types.PlaygroundResp{Content: "ok", Model: "qwen-plus", Provider: "p"}}
	l := NewAIAssistLogic(context.Background(), newAISvc(gw, defaultAIConfig()))
	_, err := l.Assist(types.AIAssistReq{
		Action: "explain",
		References: []types.AIReference{
			{Path: "utils.py", Content: "def helper():\n    return 1", Language: "python"},
			{Path: "config.yaml", Content: "lr: 0.001"},
		},
	})
	if err != nil {
		t.Fatalf("Assist error: %v", err)
	}
	if len(gw.calls) != 1 {
		t.Fatalf("gateway calls = %d, want 1", len(gw.calls))
	}
	userPrompt := gw.calls[0].Messages[len(gw.calls[0].Messages)-1].Content
	for _, want := range []string{
		"以下是用户引用的代码文件",
		"文件: utils.py",
		"def helper():",
		"文件: config.yaml",
		"lr: 0.001",
	} {
		if !strings.Contains(userPrompt, want) {
			t.Errorf("user prompt missing %q:\n%s", want, userPrompt)
		}
	}
	if strings.Contains(userPrompt, "代码:\n```python\n\n```") {
		t.Fatalf("empty code block should be omitted when only references are provided:\n%s", userPrompt)
	}
}

func TestValidateAssistHistory(t *testing.T) {
	t.Run("truncates to last 12 and normalizes", func(t *testing.T) {
		history := make([]types.ChatMessage, 14)
		history[0] = types.ChatMessage{Role: "user", Content: strings.Repeat("x", 40000)}
		for i := 1; i < 14; i++ {
			role := "user"
			if i%2 == 0 {
				role = "Assistant"
			}
			history[i] = types.ChatMessage{Role: role, Content: "  msg-" + fmt.Sprint(i) + "  "}
		}
		out, err := validateAssistHistory(history)
		if err != nil {
			t.Fatalf("validateAssistHistory error: %v", err)
		}
		if len(out) != 12 {
			t.Fatalf("len(out) = %d, want 12", len(out))
		}
		if out[0].Content != "msg-2" || out[0].Role != "assistant" {
			t.Fatalf("first kept message mismatch: %#v", out[0])
		}
		if out[11].Content != "msg-13" || out[11].Role != "user" {
			t.Fatalf("last kept message mismatch: %#v", out[11])
		}
	})

	t.Run("skips empty content", func(t *testing.T) {
		out, err := validateAssistHistory([]types.ChatMessage{
			{Role: "user", Content: "  "},
			{Role: "assistant", Content: "answer"},
		})
		if err != nil || len(out) != 1 || out[0].Content != "answer" {
			t.Fatalf("unexpected result: %#v err=%v", out, err)
		}
	})

	t.Run("invalid role and oversized history rejected", func(t *testing.T) {
		if _, err := validateAssistHistory([]types.ChatMessage{{Role: "tool", Content: "x"}}); !errors.Is(err, ErrInvalidArgument) {
			t.Fatalf("invalid role error = %v", err)
		}
		big := make([]types.ChatMessage, 0, 9)
		for i := 0; i < 9; i++ {
			big = append(big, types.ChatMessage{Role: "user", Content: strings.Repeat("y", 4000)})
		}
		if _, err := validateAssistHistory(big); !errors.Is(err, ErrInvalidArgument) {
			t.Fatalf("oversized history error = %v", err)
		}
	})
}
