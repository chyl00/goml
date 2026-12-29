package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net/http"
	"sort"
	"strings"
	"time"

	"base/internal/metrics"
	"base/internal/model"
	"base/internal/ports"
	"base/internal/provider"
)

// routeRequest 构造发送到上游的请求体（模型映射 + 流式 usage 注入），并发送请求
func (g *Gateway) sendUpstream(ctx context.Context, route provider.Route, basePayload map[string]any, modelName string, stream bool) (*http.Response, error) {
	payload := cloneMap(basePayload)
	if route.UpstreamModel != "" {
		payload["model"] = route.UpstreamModel
	} else {
		payload["model"] = modelName
	}
	if stream {
		if _, ok := payload["stream_options"]; !ok {
			payload["stream_options"] = map[string]any{"include_usage": true}
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal upstream payload: %w", err)
	}
	url := upstreamChatURL(route.BaseURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if stream {
		req.Header.Set("Accept", "text/event-stream")
	}
	if route.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+route.APIKey)
	}
	for k, v := range route.Headers {
		req.Header.Set(k, v)
	}
	return g.client.Do(req)
}

// sendUpstreamRaw 直接写入原始 payload（用于内部评测等已构造好请求体的场景）
func (g *Gateway) sendUpstreamRaw(ctx context.Context, route provider.Route, payload []byte) (*http.Response, error) {
	url := upstreamChatURL(route.BaseURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if route.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+route.APIKey)
	}
	for k, v := range route.Headers {
		req.Header.Set(k, v)
	}
	return g.client.Do(req)
}

// resolveRoutes 生成本次请求的路由候选：本地 Running 服务 + 云厂商绑定
func (g *Gateway) resolveRoutes(ctx context.Context, modelName string) (routes []provider.Route, localSvc *model.InferenceService, notReady bool, err error) {
	plan := g.registry.Lookup(modelName)
	localSvc, found, lookupErr := g.lookupLocalService(ctx, modelName)
	if lookupErr != nil {
		log.Printf("gateway: lookup local service %s failed: %v", modelName, lookupErr)
	}
	if found && localSvc != nil {
		if localSvc.Phase == model.InferencePhaseRunning && strings.TrimSpace(localSvc.Endpoint) != "" {
			r := provider.Route{
				Provider:      "local",
				ProviderType:  localSvc.Engine,
				BaseURL:       localSvc.Endpoint,
				UpstreamModel: modelName,
				ModelVersion:  localSvc.ModelVersion,
				Weight:        100,
				IsLocal:       true,
				ServiceID:     localSvc.ID,
				Engine:        localSvc.Engine,
			}
			if plan.Local != nil {
				if plan.Local.UpstreamModel != "" {
					r.UpstreamModel = plan.Local.UpstreamModel
				}
				if plan.Local.Weight > 0 {
					r.Weight = plan.Local.Weight
				}
				r.Canary = plan.Local.Canary
				r.Price = provider.Price{
					InputPerMillion:  plan.Local.InputPricePerMillion,
					OutputPerMillion: plan.Local.OutputPricePerMillion,
					CachedPerMillion: plan.Local.CachedPricePerMillion,
				}
			}
			routes = append(routes, r)
		} else {
			notReady = true
		}
	}
	for _, cr := range plan.Cloud {
		routes = append(routes, cr)
	}
	return routes, localSvc, notReady, nil
}

// orderRoutes 按 X-Provider / X-Canary 与路由策略（priority/weighted/least_latency/lowest_cost）选择候选顺序。
// 不论何种策略，首路由之后的候选仍按配置/策略顺序作为 fallback；r 可为 nil（PlaygroundCall 内部调用）。
func (g *Gateway) orderRoutes(routes []provider.Route, r *http.Request, modelName string) []provider.Route {
	out := make([]provider.Route, 0, len(routes))
	for _, rt := range routes {
		// 自动回滚生效期间不再向被回滚的 Canary 分流
		if rt.Canary && g.canary.IsDisabled(modelName, rt.Provider) {
			continue
		}
		out = append(out, rt)
	}
	if len(out) == 0 {
		return nil
	}
	var force, canaryHeader string
	if r != nil {
		force = strings.TrimSpace(r.Header.Get("X-Provider"))
		canaryHeader = strings.TrimSpace(r.Header.Get("X-Canary"))
	}
	if force != "" {
		for i := range out {
			if strings.EqualFold(out[i].Provider, force) {
				if i > 0 {
					chosen := out[i]
					copy(out[1:i+1], out[0:i])
					out[0] = chosen
				}
				return out
			}
		}
	}
	if strings.EqualFold(canaryHeader, "true") {
		canary := make([]provider.Route, 0, len(out))
		normal := make([]provider.Route, 0, len(out))
		for _, rt := range out {
			if rt.Canary {
				canary = append(canary, rt)
			} else {
				normal = append(normal, rt)
			}
		}
		return append(canary, normal...)
	}
	if len(out) == 1 {
		return out
	}
	switch strings.ToLower(strings.TrimSpace(g.cfg.RoutingStrategy)) {
	case "weighted":
		return g.weightedOrder(out, modelName)
	case "least_latency":
		sort.SliceStable(out, func(i, j int) bool {
			li, oki := g.stats.ProviderLatency(modelName, out[i].Provider)
			lj, okj := g.stats.ProviderLatency(modelName, out[j].Provider)
			if oki != okj {
				return oki
			}
			if !oki {
				return false
			}
			return li < lj
		})
		return out
	case "lowest_cost":
		sort.SliceStable(out, func(i, j int) bool {
			ci := out[i].Price.InputPerMillion + out[i].Price.OutputPerMillion
			cj := out[j].Price.InputPerMillion + out[j].Price.OutputPerMillion
			return ci < cj
		})
		return out
	}
	// priority（默认）：仅在存在 Canary 时按权重随机选主，其余保持配置顺序 fallback
	hasCanary := false
	totalWeight := 0
	for _, rt := range out {
		if rt.Canary {
			hasCanary = true
		}
		if rt.Weight > 0 {
			totalWeight += rt.Weight
		}
	}
	if hasCanary && len(out) > 1 && totalWeight > 0 {
		pick := rand.Intn(totalWeight)
		primary := 0
		acc := 0
		for i, rt := range out {
			w := rt.Weight
			if w <= 0 {
				w = 1
			}
			acc += w
			if pick < acc {
				primary = i
				break
			}
		}
		if primary > 0 {
			chosen := out[primary]
			copy(out[1:primary+1], out[0:primary])
			out[0] = chosen
		}
	}
	return out
}

// weightedOrder 平滑加权轮询：按模型维护各 provider 的当前权重，选主后减总权重，避免瞬时突发。
func (g *Gateway) weightedOrder(out []provider.Route, modelName string) []provider.Route {
	g.rrMu.Lock()
	defer g.rrMu.Unlock()
	if g.rrState == nil {
		g.rrState = map[string]map[string]int{}
	}
	state := g.rrState[modelName]
	if state == nil {
		state = map[string]int{}
		g.rrState[modelName] = state
	}
	total := 0
	best := 0
	bestWeight := 0
	weights := make([]int, len(out))
	for i, rt := range out {
		w := rt.Weight
		if w <= 0 {
			w = 100
		}
		weights[i] = w
		total += w
		state[rt.Provider] += w
		if i == 0 || state[rt.Provider] > bestWeight {
			best = i
			bestWeight = state[rt.Provider]
		}
	}
	state[out[best].Provider] -= total
	if best > 0 {
		chosen := out[best]
		copy(out[1:best+1], out[0:best])
		out[0] = chosen
	}
	return out
}

func isRetryableStatus(status int) bool {
	// 仅 408（请求超时）、429（限流）与 5xx 可换 Provider 重试；
	// 401/403/404 是确定性失败，重试无意义且会误触发熔断（审计 P2）。
	return status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500
}

func (g *Gateway) routeTimeout(route provider.Route) time.Duration {
	if route.TimeoutSeconds > 0 {
		return time.Duration(route.TimeoutSeconds) * time.Second
	}
	sec := g.cfg.TimeoutSeconds
	if sec <= 0 {
		sec = 60
	}
	return time.Duration(sec) * time.Second
}

func computeCost(route provider.Route, promptTokens, completionTokens, cachedTokens int) (inputCost, outputCost, total float64) {
	if cachedTokens > promptTokens {
		cachedTokens = promptTokens
	}
	if cachedTokens < 0 {
		cachedTokens = 0
	}
	uncached := promptTokens - cachedTokens
	inputCost = float64(uncached)/1e6*route.Price.InputPerMillion + float64(cachedTokens)/1e6*route.Price.CachedPerMillion
	outputCost = float64(completionTokens) / 1e6 * route.Price.OutputPerMillion
	return inputCost, outputCost, inputCost + outputCost
}

func (g *Gateway) updateCircuitMetric(providerName, modelName string, state provider.BreakerState) {
	metrics.SetInferenceCircuitState(providerName, modelName, string(state))
}

// recordCanaryAttempt 记录一次 Canary 路由结果，超阈值时自动回滚（权重归零 + 审计事件）
func (g *Gateway) recordCanaryAttempt(modelName, providerName string, success bool, latencyMs float64) {
	if g.canary == nil || modelName == "" || providerName == "" {
		return
	}
	rolledBack, reason := g.canary.Record(modelName, providerName, success, latencyMs)
	if !rolledBack {
		return
	}
	log.Printf("gateway: canary auto rollback model=%s provider=%s reason=%s", modelName, providerName, reason)
	if a, ok := g.st.(interface {
		CreateAuditLog(ctx context.Context, actor, action, resource, resourceID string, detail any, ip string) error
	}); ok {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = a.CreateAuditLog(ctx, "gateway", "canary_auto_rollback", "llm_model", modelName,
				map[string]any{"provider": providerName, "reason": reason}, "")
		}()
	}
}

// recordCanaryOutcome 记录最终命中的 Canary 请求结果
func (g *Gateway) recordCanaryOutcome(rec *model.InferenceRequestLog) {
	if rec == nil || !rec.IsCanary || rec.Provider == "" || g.canary == nil {
		return
	}
	success := rec.Status >= 200 && rec.Status < 400
	g.recordCanaryAttempt(rec.Model, rec.Provider, success, rec.LatencyMs)
}

type responseUsage struct {
	PromptTokens     int
	CompletionTokens int
	CachedTokens     int
}

type chatUsageJSON struct {
	PromptTokens       int `json:"prompt_tokens"`
	CompletionTokens   int `json:"completion_tokens"`
	TotalTokens        int `json:"total_tokens"`
	CachedTokens       int `json:"cached_tokens"`
	PromptTokensDetail *struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
}

func (u *chatUsageJSON) toUsage() responseUsage {
	if u == nil {
		return responseUsage{}
	}
	cached := u.CachedTokens
	if u.PromptTokensDetail != nil && u.PromptTokensDetail.CachedTokens > 0 {
		cached = u.PromptTokensDetail.CachedTokens
	}
	return responseUsage{PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens, CachedTokens: cached}
}

// openAIRequestPrelude 统一完成 OpenAI 兼容入口的鉴权、读体、JSON 解析、
// model 必填校验与 API Key 模型/项目白名单校验，避免 Chat/Completions 重复实现。
type openAIRequestPrelude struct {
	ident     Identity
	payload   map[string]any
	modelName string
	body      []byte
	stream    bool
}

func (g *Gateway) readOpenAIRequest(w http.ResponseWriter, r *http.Request) (*openAIRequestPrelude, bool) {
	ident, authStatus, authMsg := g.authenticate(r)
	if authStatus != 0 {
		writeOpenAIError(w, authStatus, authMsg, "authentication_error", "invalid_api_key")
		return nil, false
	}
	if r.Method != http.MethodPost {
		writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
		return nil, false
	}
	if !ident.AllowsScope(ports.ScopeInferenceInvoke) {
		writeOpenAIError(w, http.StatusForbidden, "api key missing required scope "+ports.ScopeInferenceInvoke, "permission_error", "insufficient_scope")
		return nil, false
	}
	targetProject, projectOK := resolveTargetProject(ident, r.Header.Get("X-Project-Id"))
	if !projectOK {
		writeOpenAIError(w, http.StatusForbidden, "project not allowed for this api key", "permission_error", "project_not_allowed")
		return nil, false
	}
	ident.Project = targetProject
	body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "read request body failed", "invalid_request_error", "invalid_body")
		return nil, false
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid json body", "invalid_request_error", "invalid_json")
		return nil, false
	}
	modelName, _ := payload["model"].(string)
	modelName = strings.TrimSpace(modelName)
	if modelName == "" {
		writeOpenAIError(w, http.StatusBadRequest, "model is required", "invalid_request_error", "model_required")
		return nil, false
	}
	if !ident.AllowsModel(modelName) {
		writeOpenAIError(w, http.StatusForbidden, "model not allowed for this api key", "permission_error", "model_not_allowed")
		return nil, false
	}
	if !g.allowModelRPM(modelName, g.registry.ModelRateLimitRPM(modelName), time.Now()) {
		w.Header().Set("Retry-After", "1")
		writeOpenAIError(w, http.StatusTooManyRequests, "model rpm limit exceeded", "rate_limit_error", "model_rpm_limit_exceeded")
		return nil, false
	}
	stream, _ := payload["stream"].(bool)
	return &openAIRequestPrelude{ident: ident, payload: payload, modelName: modelName, body: body, stream: stream}, true
}

// openAIUpstreamError 将上游失败状态码映射为 OpenAI 兼容的错误类型/错误码。
func openAIUpstreamError(status int) (string, string) {
	switch status {
	case http.StatusBadRequest:
		return "invalid_request_error", "bad_request"
	case http.StatusUnauthorized, http.StatusForbidden:
		return "authentication_error", "auth_failed"
	case http.StatusNotFound:
		return "invalid_request_error", "not_found"
	case http.StatusTooManyRequests:
		return "rate_limit_error", "rate_limited"
	case http.StatusGatewayTimeout:
		return "timeout_error", "upstream_timeout"
	case http.StatusServiceUnavailable:
		return "server_error", "providers_unavailable"
	case http.StatusBadGateway:
		return "server_error", "upstream_unreachable"
	default:
		return "server_error", "upstream_error"
	}
}

// writeUpstreamResponseHeaders 写入成功响应的路由元数据与 Content-Type。
func writeUpstreamResponseHeaders(w http.ResponseWriter, provider, modelVersion string, canary bool, providerType, contentType string, stream bool) {
	if provider != "" {
		w.Header().Set("X-Provider", provider)
	}
	if modelVersion != "" {
		w.Header().Set("X-Model-Version", modelVersion)
	}
	if canary {
		w.Header().Set("X-Canary", "true")
	}
	if providerType != "" {
		w.Header().Set("X-Provider-Type", providerType)
	}
	if contentType == "" {
		if stream {
			contentType = "text/event-stream"
		} else {
			contentType = "application/json"
		}
	}
	w.Header().Set("Content-Type", contentType)
}
