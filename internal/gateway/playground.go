package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"base/internal/model"
	"base/internal/ports"
	"base/internal/provider"
	"base/internal/types"
	"base/internal/util"
)

// PlaygroundCall 在线试模型：复用 ChatCompletionsHandler 的核心路由逻辑，
// 但跳过 API Key 鉴权，直接使用 default identity（不记 API Key 台账）。
// 注意：仅限已通过鉴权的内部调用方使用；对外/批量入口请用 PlaygroundCallWithIdentity。
func (g *Gateway) PlaygroundCall(ctx context.Context, req types.PlaygroundReq) (*types.PlaygroundResp, error) {
	modelName := strings.TrimSpace(req.Model)
	if modelName == "" {
		return nil, errors.New("model is required")
	}
	if len(req.Messages) == 0 {
		return nil, errors.New("messages is required")
	}
	payload := map[string]any{
		"model":    modelName,
		"messages": req.Messages,
		"stream":   false,
	}
	if req.Temperature != nil {
		payload["temperature"] = *req.Temperature
	}
	if req.MaxTokens != nil {
		payload["max_tokens"] = *req.MaxTokens
	}

	routes, _, notReady, err := g.resolveRoutes(ctx, modelName)
	if err != nil {
		return nil, err
	}
	if len(routes) == 0 {
		if notReady {
			return nil, errors.New("inference service not ready")
		}
		return nil, fmt.Errorf("model %q not found", modelName)
	}

	start := time.Now()
	var (
		finalResp  *http.Response
		finalRoute provider.Route
		finalBody  []byte
		lastErr    string
	)
	// 复用统一路由策略（weighted / least_latency / lowest_cost / priority），不再绕过 orderRoutes。
	ordered := g.orderRoutes(routes, nil, modelName)
	for _, route := range ordered {
		allowed, _ := g.breaker.Allow(route.Provider, modelName)
		if !allowed {
			lastErr = "provider circuit open: " + route.Provider
			continue
		}
		routeCtx, cancel := context.WithTimeout(ctx, g.routeTimeout(route))
		resp, sendErr := g.sendUpstream(routeCtx, route, payload, modelName, false)
		if sendErr != nil {
			cancel()
			if errors.Is(routeCtx.Err(), context.DeadlineExceeded) {
				lastErr = "upstream timeout"
			} else {
				lastErr = "upstream unreachable: " + sendErr.Error()
			}
			if st := g.breaker.RecordFailure(route.Provider, modelName); st == provider.BreakerOpen {
				g.updateCircuitMetric(route.Provider, modelName, st)
			}
			continue
		}
		if resp.StatusCode >= 400 {
			errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			_ = resp.Body.Close()
			cancel()
			lastErr = formatUpstreamHTTPError(resp.StatusCode, errBody)
			if isRetryableStatus(resp.StatusCode) {
				if st := g.breaker.RecordFailureStatus(route.Provider, modelName, resp.StatusCode); st == provider.BreakerOpen {
					g.updateCircuitMetric(route.Provider, modelName, st)
				}
			}
			continue
		}
		g.breaker.RecordSuccess(route.Provider, modelName)
		g.updateCircuitMetric(route.Provider, modelName, g.breaker.State(route.Provider, modelName))
		finalResp = resp
		finalRoute = route
		finalBody, _ = io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		_ = resp.Body.Close()
		cancel()
		break
	}
	if finalResp == nil {
		if lastErr == "" {
			lastErr = "all inference providers failed"
		}
		return nil, errors.New(lastErr)
	}

	latencyMs := float64(time.Since(start).Microseconds()) / 1000
	g.stats.ObserveProvider(modelName, finalRoute.Provider, latencyMs, true)
	var content string
	promptTokens := estimatePromptTokens(func() []byte { b, _ := json.Marshal(payload); return b }())
	completionTokens := 0
	var parsed struct {
		Usage   *chatUsageJSON `json:"usage"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(finalBody, &parsed) == nil {
		if parsed.Usage != nil {
			u := parsed.Usage.toUsage()
			promptTokens = u.PromptTokens
			completionTokens = u.CompletionTokens
		}
		if len(parsed.Choices) > 0 {
			content = parsed.Choices[0].Message.Content
		}
	}
	if completionTokens == 0 {
		completionTokens = estimateTextTokens(content)
	}
	if promptTokens == 0 {
		promptTokens = estimatePromptTokens(func() []byte { b, _ := json.Marshal(payload); return b }())
	}
	_, _, totalCost := computeCost(finalRoute, promptTokens, completionTokens, 0)

	return &types.PlaygroundResp{
		Content:          content,
		Model:            modelName,
		Provider:         finalRoute.Provider,
		LatencyMs:        latencyMs,
		PromptTokens:     promptTokens,
		CompletionTokens: completionTokens,
		TotalCost:        totalCost,
	}, nil
}

// formatUpstreamHTTPError 保留上游错误响应中的可读错误信息，避免只返回状态码导致排查失真。
func formatUpstreamHTTPError(status int, body []byte) string {
	msg := extractUpstreamErrorMessage(body)
	if msg == "" {
		return fmt.Sprintf("upstream status %d", status)
	}
	return fmt.Sprintf("upstream status %d: %s", status, msg)
}

func extractUpstreamErrorMessage(body []byte) string {
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return ""
	}
	var payload struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &payload) == nil {
		if msg := strings.TrimSpace(payload.Error.Message); msg != "" {
			return truncateGatewayErrorText(msg)
		}
		if msg := strings.TrimSpace(payload.Message); msg != "" {
			return truncateGatewayErrorText(msg)
		}
	}
	raw := strings.Join(strings.Fields(string(body)), " ")
	return truncateGatewayErrorText(raw)
}

func truncateGatewayErrorText(text string) string {
	text = strings.TrimSpace(text)
	runes := []rune(text)
	if len(runes) > 512 {
		return string(runes[:512]) + "…"
	}
	return text
}

var (
	// ErrModelNotAllowed 推理 API Key 的 AllowedModels 白名单未包含目标模型（契约哨兵别名）
	ErrModelNotAllowed = ports.ErrModelNotAllowed
	// ErrQuotaExceeded 推理 API Key / 项目配额不足（RPM/TPM/Token 预算，契约哨兵别名）
	ErrQuotaExceeded = ports.ErrQuotaExceeded
	// ErrScopeNotAllowed 推理 API Key 缺少所需 Scope（契约哨兵别名）
	ErrScopeNotAllowed = ports.ErrScopeNotAllowed
)

// PlaygroundCallWithIdentity 带身份的受控推理调用（批量推理等网关外围入口使用，审计 P0-1）：
//   - 校验 API Key 的 AllowedModels 白名单；
//   - 执行 RPM/TPM/Token 预算配额检查与记账；
//   - 成功后写入推理请求台账（补回 PlaygroundCall 缺失的用量落库）。
func (g *Gateway) PlaygroundCallWithIdentity(ctx context.Context, ident Identity, clientIP string, req types.PlaygroundReq) (*types.PlaygroundResp, error) {
	modelName := strings.TrimSpace(req.Model)
	if !ident.AllowsScope(ports.ScopeInferenceInvoke) {
		return nil, fmt.Errorf("%w: %s required", ErrScopeNotAllowed, ports.ScopeInferenceInvoke)
	}
	if !ident.AllowsProject(ident.Project) {
		return nil, fmt.Errorf("%w: project not allowed for this api key", ErrModelNotAllowed)
	}
	if !ident.AllowsModel(modelName) {
		return nil, ErrModelNotAllowed
	}
	now := time.Now()
	if status, msg := g.quota.AllowRequest(ident.APIKeyID, ident, now); status != 0 {
		return nil, fmt.Errorf("%w: %s", ErrQuotaExceeded, msg)
	}
	start := time.Now()
	resp, err := g.PlaygroundCall(ctx, req)
	rec := &model.InferenceRequestLog{
		RequestID: util.NewRequestID("req"),
		Model:     modelName,
		ClientIP:  clientIP,
		APIKeyID:  ident.APIKeyID,
		Project:   ident.Project,
		LatencyMs: float64(time.Since(start).Microseconds()) / 1000,
	}
	if err != nil {
		// 释放 AllowRequest 预扣的 1 token 预留，避免失败调用永久泄漏项目日预算。
		g.quota.Record(ident.APIKeyID, 0, 0, 0, time.Now())
		rec.Status = http.StatusBadGateway
		rec.Error = err.Error()
		if g.st != nil {
			if logErr := g.st.LogInferenceRequest(ctx, rec); logErr != nil {
				log.Printf("gateway: log batch inference failure: %v", logErr)
			}
		}
		return nil, err
	}
	rec.Status = http.StatusOK
	rec.Provider = resp.Provider
	rec.PromptTokens = resp.PromptTokens
	rec.CompletionTokens = resp.CompletionTokens
	rec.TotalCost = resp.TotalCost
	g.quota.Record(ident.APIKeyID, resp.PromptTokens, resp.CompletionTokens, resp.TotalCost, time.Now())
	if g.st != nil {
		if logErr := g.st.LogInferenceRequest(ctx, rec); logErr != nil {
			log.Printf("gateway: log batch inference: %v", logErr)
		}
	}
	return resp, nil
}
