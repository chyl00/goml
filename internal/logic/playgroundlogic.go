package logic

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"base/internal/types"
	"base/internal/util"
)

const defaultChineseSystemPrompt = "你是一个专业的 AI 助手。除非用户明确要求使用其他语言，否则请始终使用简体中文回答；代码、命令和专有名词可保留英文。"

// ensureDefaultSystemPrompt 在调用方未显式传入 system 消息时注入默认中文提示词，
// 避免本地开源模型（如 Qwen2）回退到模板内置的英文 "You are a helpful assistant."。
func ensureDefaultSystemPrompt(messages []types.ChatMessage) []types.ChatMessage {
	for _, m := range messages {
		if strings.EqualFold(strings.TrimSpace(m.Role), "system") && strings.TrimSpace(m.Content) != "" {
			return messages
		}
	}
	out := make([]types.ChatMessage, 0, len(messages)+1)
	out = append(out, types.ChatMessage{Role: "system", Content: defaultChineseSystemPrompt})
	out = append(out, messages...)
	return out
}

// Playground 在线试模型：不部署推理服务，直接经 gateway 路由到 provider
func (l *InferenceLogic) Playground(req types.PlaygroundReq) (*types.PlaygroundResp, error) {
	if l.svcCtx.Gateway == nil {
		return nil, fmt.Errorf("gateway not initialized")
	}
	if req.Model == "" {
		return nil, fmt.Errorf("model is required")
	}
	if len(req.Messages) == 0 {
		return nil, fmt.Errorf("messages is required")
	}
	req.Messages = ensureDefaultSystemPrompt(req.Messages)
	requestID := util.NewRequestID("playground")
	start := time.Now()
	resp, err := l.svcCtx.Gateway.PlaygroundCall(l.ctx, req)
	if err != nil {
		recordInferenceUsage(l.ctx, l.svcCtx.Store, "playground", requestID, "gateway", req.Model,
			0, 0, float64(time.Since(start).Microseconds())/1000, 0, 502, err.Error())
		return nil, err
	}
	if resp != nil {
		recordInferenceUsage(l.ctx, l.svcCtx.Store, "playground", requestID, resp.Provider, resp.Model,
			resp.PromptTokens, resp.CompletionTokens, resp.LatencyMs, resp.TotalCost, 200, "")
	}
	return resp, nil
}

// PlaygroundStream 流式在线试模型：校验参数后交给网关以 SSE（delta/done/error）输出。
func (l *InferenceLogic) PlaygroundStream(req types.PlaygroundReq, w http.ResponseWriter) error {
	if l.svcCtx.Gateway == nil {
		return fmt.Errorf("gateway not initialized")
	}
	if req.Model == "" {
		return fmt.Errorf("model is required")
	}
	if len(req.Messages) == 0 {
		return fmt.Errorf("messages is required")
	}
	req.Messages = ensureDefaultSystemPrompt(req.Messages)
	return l.svcCtx.Gateway.PlaygroundStream(l.ctx, req, w)
}
