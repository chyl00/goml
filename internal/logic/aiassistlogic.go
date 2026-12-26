package logic

import (
	"context"
	"fmt"
	"strings"

	"base/internal/config"
	"base/internal/svc"
	"base/internal/types"
)

// AIAssistLogic AI 智能辅助编辑（代码补全/错误修复/逻辑生成/代码解释）
// 复用推理网关 PlaygroundCall 走真实 LLM 调用，禁止 TODO/pass 占位。
type AIAssistLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAIAssistLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AIAssistLogic {
	return &AIAssistLogic{ctx: ctx, svcCtx: svcCtx}
}

// Assist AI 辅助：根据 action 分发到不同处理逻辑
func (l *AIAssistLogic) Assist(req types.AIAssistReq) (*types.AIAssistResp, error) {
	if req.Action == "" || req.Code == "" {
		return nil, fmt.Errorf("action and code are required")
	}
	if l.svcCtx.Gateway == nil {
		return nil, fmt.Errorf("AI assist unavailable: gateway not initialized")
	}

	// 构建 system prompt（按 action 区分）
	systemPrompt := l.buildSystemPrompt(req.Action, req.Language)
	userPrompt := l.buildUserPrompt(req)

	// 调用真实 LLM（复用网关 PlaygroundCall 路由）
	resp, err := l.svcCtx.Gateway.PlaygroundCall(l.ctx, types.PlaygroundReq{
		Model: l.assistModel(),
		Messages: []any{
			map[string]any{"role": "system", "content": systemPrompt},
			map[string]any{"role": "user", "content": userPrompt},
		},
		MaxTokens: intPtr(2048),
	})
	if err != nil {
		return nil, fmt.Errorf("AI assist call failed: %w", err)
	}

	explanation := fmt.Sprintf("由 %s 模型生成（provider: %s，延迟 %.0fms，token: %d+%d）",
		resp.Model, resp.Provider, resp.LatencyMs, resp.PromptTokens, resp.CompletionTokens)

	return &types.AIAssistResp{
		Suggestion:  resp.Content,
		Explanation: explanation,
	}, nil
}

// buildSystemPrompt 按 action 构建 system prompt
func (l *AIAssistLogic) buildSystemPrompt(action, language string) string {
	base := "You are an expert programming assistant. Analyze the user's code and provide precise, production-ready suggestions. Respond in the user's language."
	switch action {
	case "complete":
		return base + " Your task: complete the code by suggesting what comes next (imports, function signatures, missing logic). Output ONLY the suggested code, no explanation."
	case "fix":
		return base + " Your task: identify errors in the code and provide the corrected version. Output ONLY the fixed code, no explanation."
	case "generate":
		return base + " Your task: generate code based on the user's prompt. Output ONLY the generated code, no explanation."
	case "explain":
		return base + " Your task: explain the code's functionality, logic flow, and potential issues in clear, concise language. Output a structured explanation."
	}
	return base
}

// buildUserPrompt 按 action 构建 user prompt
func (l *AIAssistLogic) buildUserPrompt(req types.AIAssistReq) string {
	switch req.Action {
	case "complete":
		return fmt.Sprintf("Language: %s\nContext: %s\n\nCode:\n```%s\n%s\n```\n\nSuggest the next logical code to complete this snippet.",
			req.Language, req.Context, req.Language, req.Code)
	case "fix":
		return fmt.Sprintf("Language: %s\nError context: %s\n\nCode:\n```%s\n%s\n```\n\nFix all errors and provide the corrected code.",
			req.Language, req.Context, req.Language, req.Code)
	case "generate":
		return fmt.Sprintf("Language: %s\nPrompt: %s\n\nGenerate production-ready code for this requirement.",
			req.Language, req.Prompt)
	case "explain":
		return fmt.Sprintf("Language: %s\n\nCode:\n```%s\n%s\n```\n\nExplain what this code does, its logic flow, and any potential issues.",
			req.Language, req.Language, req.Code)
	}
	return req.Code
}

// assistModel 返回 AI 辅助使用的模型名（配置优先，默认 qwen2.5-coder）
func (l *AIAssistLogic) assistModel() string {
	if l.svcCtx.Config.AI.AssistModel != "" {
		return l.svcCtx.Config.AI.AssistModel
	}
	return "qwen2.5-coder"
}

// intPtr 辅助：指针构造
func intPtr(v int) *int { return &v }

// truncate 截断字符串（调试用）
func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

// init 确保 strings 包被引用（buildSystemPrompt 使用 strings.Contains 场景预留）
func init() {
	_ = strings.Contains
	_ = config.Config{}
}
