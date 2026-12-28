package gateway

import (
	"fmt"
	"net/http"
	"time"

	gwauth "base/internal/gateway/auth"
	"base/internal/metrics"
	"base/internal/model"
	"base/internal/provider"
)

// acquireInferenceRoutes 推理请求公共管道（completions/embeddings/playground 共用）：
// 解析模型路由 → 配额检查 → 并发槽获取 → 灰度路由排序。
// 失败路径（路由解析失败/模型未找到/配额超限/并发超限/无可用灰度路由）已写出 OpenAI 兼容错误
// 并返回 (nil, nil, false)；成功时 startedReq 已置位、inflight 已开始计数，
// 返回排序后的路由、并发释放函数与 began 标记（供 finish 收尾统计）。
func (g *Gateway) acquireInferenceRoutes(w http.ResponseWriter, r *http.Request, modelName string, ident gwauth.Identity, rec *model.InferenceRequestLog, reqID string, startedReq *bool) ([]provider.Route, func(), bool) {
	routes, localSvc, notReady, resolveErr := g.resolveRoutes(r.Context(), modelName)
	if resolveErr != nil {
		rec.Status = http.StatusInternalServerError
		rec.Error = "route resolution failed"
		writeOpenAIError(w, rec.Status, rec.Error, "server_error", "internal_error")
		return nil, nil, false
	}
	if len(routes) == 0 {
		status := http.StatusNotFound
		if notReady {
			status = http.StatusServiceUnavailable
		}
		rec.Status = status
		if notReady {
			rec.Error = "inference service not ready"
			writeOpenAIError(w, status, rec.Error, "server_error", "service_not_ready")
		} else {
			rec.Error = "model not found"
			writeOpenAIError(w, status, fmt.Sprintf("model %q not found", modelName), "invalid_request_error", "model_not_found")
		}
		return nil, nil, false
	}
	if status, msg := g.quota.AllowRequest(ident.APIKeyID, ident, time.Now()); status != 0 {
		rec.Status = status
		rec.Error = msg
		w.Header().Set("Retry-After", "1")
		writeOpenAIError(w, status, msg, "rate_limit_error", quotaExceededCode(msg))
		return nil, nil, false
	}
	*startedReq = true

	limit := g.cfg.DefaultMaxConcurrency
	if localSvc != nil && localSvc.MaxConcurrency > 0 {
		limit = localSvc.MaxConcurrency
	}
	release, ok := g.acquire(r.Context(), modelName, limit)
	if !ok {
		rec.Status = http.StatusTooManyRequests
		rec.Error = "too many concurrent requests"
		w.Header().Set("Retry-After", "1")
		writeOpenAIError(w, rec.Status, rec.Error, "rate_limit_error", "concurrency_limit")
		return nil, nil, false
	}
	began := true
	metrics.SetInferenceInflight(modelName, g.stats.Begin(modelName))
	w.Header().Set("X-Request-Id", reqID)

	ordered := g.orderRoutes(routes, r, modelName)
	if len(ordered) == 0 {
		release()
		rec.Status = http.StatusServiceUnavailable
		rec.Error = "all canary routes rolled back and no stable route"
		writeOpenAIError(w, rec.Status, rec.Error, "server_error", "providers_unavailable")
		return nil, nil, began
	}
	return ordered, release, began
}

// attemptPolicy 单路由重试策略：总尝试次数与第 try 次重试的退避时长（默认 50ms 起步线性放大）。
func (g *Gateway) attemptPolicy() (tries int, backoff func(try int) time.Duration) {
	tries = 1 + g.cfg.MaxRetries
	if tries < 1 {
		tries = 1
	}
	base := time.Duration(g.cfg.RetryBackoffMs) * time.Millisecond
	if base <= 0 {
		base = 50 * time.Millisecond
	}
	return tries, func(try int) time.Duration { return base * time.Duration(try) }
}
