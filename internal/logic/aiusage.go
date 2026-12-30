package logic

import (
	"context"
	"log"
	"strings"
	"time"

	"base/internal/auth"
	"base/internal/model"
	"base/internal/store"
)

// usageOwnerFromContext 提取当前登录用户 subject（用于让普通用户在“调用与用量”中看到
// 自己的 AI 助手 / Playground 流水）；内部主体、匿名或未登录请求返回空。
func usageOwnerFromContext(ctx context.Context) string {
	if claims := auth.FromContext(ctx); claims != nil {
		if sub := strings.TrimSpace(claims.Subject); sub != "" && sub != "anonymous" {
			return sub
		}
	}
	return ""
}

// recordInferenceUsage 写入统一用量台账（AI 助手 / Playground / 网关共用表）。
// 落库失败只记日志，不影响主流程返回；使用独立短超时上下文避免请求取消导致丢失。
func recordInferenceUsage(ctx context.Context, st store.Store, source, owner, requestID, provider, modelName string,
	promptTokens, completionTokens int, latencyMs, totalCost float64, status int, errMsg string) {
	if st == nil {
		return
	}
	u := &model.InferenceUsage{
		RequestID:        requestID,
		Provider:         provider,
		Model:            modelName,
		Owner:            owner,
		PromptTokens:     promptTokens,
		CompletionTokens: completionTokens,
		LatencyMs:        latencyMs,
		TotalCost:        totalCost,
		Status:           status,
		Error:            truncateRunes(errMsg, 500),
		Source:           source,
	}
	writeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := st.SaveInferenceUsage(writeCtx, u); err != nil {
		log.Printf("logic: save inference usage (source=%s model=%s): %v", source, modelName, err)
	}
}
