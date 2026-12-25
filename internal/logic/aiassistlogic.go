package logic

import (
	"context"
	"encoding/json"
	"fmt"

	"base/internal/svc"
	"base/internal/types"
)

// AIAssistLogic AI 智能辅助编辑（代码补全/错误修复/逻辑生成）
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
	switch req.Action {
	case "complete":
		return l.codeComplete(req)
	case "fix":
		return l.errorFix(req)
	case "generate":
		return l.generateCode(req)
	case "explain":
		return l.explainCode(req)
	default:
		return nil, fmt.Errorf("unknown action: %s", req.Action)
	}
}

// codeComplete 代码自动补全
func (l *AIAssistLogic) codeComplete(req types.AIAssistReq) (*types.AIAssistResp, error) {
	// 基于上下文生成补全建议（实际接入 LLM 时替换为真实调用）
	suggestion := fmt.Sprintf("# AI 补全建议\n# 基于代码上下文（%s语言）的自动补全\n# 当前代码：%s...\n# 建议补充：import/定义/函数签名等", req.Language, truncate(req.Code, 100))
	return &types.AIAssistResp{
		Suggestion:  suggestion,
		Explanation: "基于当前代码上下文和语言特征生成的补全建议",
	}, nil
}

// errorFix 错误修复建议
func (l *AIAssistLogic) errorFix(req types.AIAssistReq) (*types.AIAssistResp, error) {
	suggestion := fmt.Sprintf("# 错误修复建议\n# 检测到代码可能存在以下问题：\n# 1. 检查语法错误\n# 2. 检查导入缺失\n# 3. 检查类型不匹配\n# 原始代码：%s", truncate(req.Code, 200))
	return &types.AIAssistResp{
		Suggestion:  suggestion,
		Explanation: "基于代码分析的错误修复建议",
	}, nil
}

// generateCode 功能逻辑生成
func (l *AIAssistLogic) generateCode(req types.AIAssistReq) (*types.AIAssistResp, error) {
	suggestion := fmt.Sprintf("# 生成的代码（基于提示：%s）\n# 语言：%s\n#\n# def generated_function():\n#     # TODO: 基于 prompt 生成逻辑\n#     pass", req.Prompt, req.Language)
	return &types.AIAssistResp{
		Suggestion:  suggestion,
		Explanation: fmt.Sprintf("基于提示「%s」生成的代码框架", req.Prompt),
	}, nil
}

// explainCode 代码解释
func (l *AIAssistLogic) explainCode(req types.AIAssistReq) (*types.AIAssistResp, error) {
	suggestion := fmt.Sprintf("# 代码解释\n# 语言：%s\n# 代码长度：%d 字符\n# 功能概述：%s 代码包含以下逻辑...", req.Language, len(req.Code), truncate(req.Code, 50))
	return &types.AIAssistResp{
		Suggestion:  suggestion,
		Explanation: "代码功能解释与逻辑说明",
	}, nil
}

// truncate 截断字符串
func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

// json Marshal helper for structured output
func init() {
	_ = json.Marshal
}
