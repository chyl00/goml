// Package gateway 阶段 C 推理网关：多厂商路由/灰度/熔断重试/多租户 API Key/配额/成本台账/可观测。
package gateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"base/internal/config"
	"base/internal/metrics"
	"base/internal/model"
	"base/internal/provider"
	"base/internal/store"
	"base/internal/types"
	"base/internal/util"
)

// Store 网关依赖的窄存储接口（便于无容器 httptest / fake store 单测）
type Store interface {
	GetInferenceServiceByModel(ctx context.Context, modelName string) (*model.InferenceService, error)
	ListActiveInferenceServices(ctx context.Context) ([]*model.InferenceService, error)
	LogInferenceRequest(ctx context.Context, l *model.InferenceRequestLog) error
	SaveInferenceUsage(ctx context.Context, u *model.InferenceUsage) error
	GetInferenceAPIKeyByHash(ctx context.Context, hash string) (*model.InferenceAPIKey, error)
}

type svcCacheEntry struct {
	svc     *model.InferenceService
	expires time.Time
}

// Gateway OpenAI 兼容推理网关
type Gateway struct {
	cfg      config.GatewayConfig
	st       Store
	stats    *Stats
	keys     []string
	registry *provider.Registry
	breaker  *provider.Breaker
	canary   *canaryGuard
	quota    *quotaManager
	semCache *SemanticCache // 语义缓存（nil = 关闭）
	client   *http.Client

	limMu   sync.Mutex
	limiter map[string]chan struct{}

	svcCacheMu sync.RWMutex
	svcCache   map[string]svcCacheEntry

	keyCacheMu sync.RWMutex
	keyCache   map[string]keyCacheEntry
	keyTTL     time.Duration
	routeTTL   time.Duration
}

// New 创建推理网关（兼容旧签名：st 为 store.Store 或 nil）
// CanaryWindowStats 公开 Canary 窗口统计（A/B 测试 API）
func (g *Gateway) CanaryWindowStats(model, provider string) (requests, errors int, errRate, avgLatencyMs float64) {
	return g.canary.WindowStats(model, provider)
}

func New(cfg config.GatewayConfig, st Store) *Gateway {
	g := &Gateway{
		cfg:      cfg,
		st:       st,
		stats:    NewStats(),
		registry: provider.NewRegistry(cfg),
		breaker:  provider.NewBreaker(cfg.CircuitBreakerFailureThreshold, cfg.CircuitBreakerOpenSeconds),
		canary:   newCanaryGuard(cfg),
		quota:    newQuotaManager(cfg.ProjectQuota),
		client: &http.Client{
			Transport: &http.Transport{
				MaxIdleConns:        100,
				MaxIdleConnsPerHost: 32,
				IdleConnTimeout:     60 * time.Second,
			},
		},
		limiter:  map[string]chan struct{}{},
		svcCache: map[string]svcCacheEntry{},
		keyCache: map[string]keyCacheEntry{},
		keyTTL:   5 * time.Second,
		routeTTL: time.Duration(cfg.RouteCacheTTLMs) * time.Millisecond,
	}
	if g.routeTTL <= 0 {
		g.routeTTL = time.Second
	}
	for _, k := range strings.Split(cfg.APIKeys, ",") {
		if k = strings.TrimSpace(k); k != "" {
			g.keys = append(g.keys, k)
		}
	}
	if cfg.TimeoutSeconds <= 0 {
		g.cfg.TimeoutSeconds = 60
	}
	if g.cfg.DefaultMaxConcurrency <= 0 {
		g.cfg.DefaultMaxConcurrency = 8
	}
	g.breaker.StartJanitor()
	return g
}

// Stats 获取网关统计器（供自定义 HPA 使用）
func (g *Gateway) Stats() *Stats { return g.stats }

// SetSemanticCache 注入语义缓存（main 在 Redis 可用时创建；nil = 关闭）
func (g *Gateway) SetSemanticCache(c *SemanticCache) { g.semCache = c }

// Traffic 返回单模型流量快照（供 main 适配为 k8s.TrafficStatsProvider）
func (g *Gateway) Traffic(modelName string) (Snapshot, bool) { return g.stats.Snapshot(modelName) }

// ProviderCatalog 返回已配置厂商（脱敏，不返回明文密钥）
func (g *Gateway) ProviderCatalog() []provider.ProviderInfo { return g.registry.ProviderInfos() }

// ModelCatalog 返回模型目录（本地服务 + 云厂商绑定）
func (g *Gateway) ModelCatalog() []provider.ModelInfo { return g.registry.ModelInfos() }

// InvalidateServiceCache 服务状态/端点变化后主动失效本地路由缓存
func (g *Gateway) InvalidateServiceCache(modelName string) {
	g.svcCacheMu.Lock()
	defer g.svcCacheMu.Unlock()
	if modelName == "" {
		g.svcCache = map[string]svcCacheEntry{}
		return
	}
	delete(g.svcCache, modelName)
}

func (g *Gateway) lookupLocalService(ctx context.Context, modelName string) (*model.InferenceService, bool, error) {
	if g.st == nil {
		return nil, false, nil
	}
	now := time.Now()
	g.svcCacheMu.RLock()
	entry, ok := g.svcCache[modelName]
	g.svcCacheMu.RUnlock()
	if ok && now.Before(entry.expires) && entry.svc != nil {
		return entry.svc, true, nil
	}
	svc, err := g.st.GetInferenceServiceByModel(ctx, modelName)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, false, nil
		}
		return nil, false, err
	}
	if svc == nil {
		return nil, false, nil
	}
	g.svcCacheMu.Lock()
	g.svcCache[modelName] = svcCacheEntry{svc: svc, expires: now.Add(g.routeTTL)}
	g.svcCacheMu.Unlock()
	return svc, true, nil
}

// ModelsHandler GET /v1/models：合并本地推理服务与云厂商模型目录
func (g *Gateway) ModelsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, status, msg := g.authenticate(r); status != 0 {
			writeOpenAIError(w, status, msg, "authentication_error", "invalid_api_key")
			return
		}
		if r.Method != http.MethodGet {
			writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
			return
		}
		now := time.Now().Unix()
		seen := map[string]bool{}
		data := make([]map[string]any, 0)

		if g.st != nil {
			svcs, err := g.st.ListActiveInferenceServices(r.Context())
			if err != nil && len(g.registry.ModelInfos()) == 0 {
				writeOpenAIError(w, http.StatusInternalServerError, "list inference services failed", "server_error", "internal_error")
				return
			}
			for _, svc := range svcs {
				name := svc.ModelName
				if name == "" || seen[name] {
					continue
				}
				seen[name] = true
				data = append(data, map[string]any{
					"id":            name,
					"object":        "model",
					"created":       now,
					"owned_by":      "local-" + svc.Engine,
					"version":       svc.ModelVersion,
					"engine":        svc.Engine,
					"phase":         svc.Phase,
					"source":        "local",
					"contextWindow": 0,
				})
			}
		}
		for _, mi := range g.registry.ModelInfos() {
			if seen[mi.Alias] {
				continue
			}
			seen[mi.Alias] = true
			owned := "cloud-provider"
			if len(mi.Providers) > 0 {
				owned = mi.Providers[0]
			}
			providers := mi.Providers
			if providers == nil {
				providers = []string{}
			}
			caps := mi.Capabilities
			if caps == nil {
				caps = []string{}
			}
			data = append(data, map[string]any{
				"id":            mi.Alias,
				"object":        "model",
				"created":       now,
				"owned_by":      owned,
				"source":        "catalog",
				"capabilities":  caps,
				"contextWindow": mi.ContextWindow,
				"providers":     providers,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
	}
}

func (g *Gateway) acquire(modelName string, limit int) (func(), bool) {
	if limit <= 0 {
		limit = g.cfg.DefaultMaxConcurrency
	}
	if limit <= 0 {
		limit = 8
	}
	g.limMu.Lock()
	if g.limiter == nil {
		g.limiter = map[string]chan struct{}{}
	}
	ch := g.limiter[modelName]
	if ch == nil || (cap(ch) != limit && len(ch) == 0) {
		ch = make(chan struct{}, limit)
		g.limiter[modelName] = ch
	}
	g.limMu.Unlock()

	// 快速路径：有空位直接获取
	select {
	case ch <- struct{}{}:
		return func() { <-ch }, true
	default:
	}
	qd := g.stats.QueueInc(modelName)
	metrics.SetInferenceQueueDepth(modelName, qd)
	defer func() {
		qd := g.stats.QueueDec(modelName)
		metrics.SetInferenceQueueDepth(modelName, qd)
	}()
	wait := time.Duration(g.cfg.QueueTimeoutMs) * time.Millisecond
	if wait <= 0 {
		wait = 2 * time.Second
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case ch <- struct{}{}:
		return func() { <-ch }, true
	case <-timer.C:
		return nil, false
	}
}

func estimateTextTokens(s string) int {
	if s == "" {
		return 0
	}
	n := len([]rune(s))
	if n < 4 {
		return n
	}
	return (n + 3) / 4
}

func estimatePromptTokens(body []byte) int {
	var req struct {
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		log.Printf("estimatePromptTokens: unmarshal error: %v", err)
		return 0
	}
	total := 0
	for _, m := range req.Messages {
		var text string
		if err := json.Unmarshal(m.Content, &text); err == nil {
			total += estimateTextTokens(text)
			continue
		}
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(m.Content, &parts); err == nil {
			for _, p := range parts {
				total += estimateTextTokens(p.Text)
			}
		}
	}
	return total
}

func clientIP(r *http.Request) string {
	if ip := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); ip != "" {
		parts := strings.Split(ip, ",")
		if len(parts) > 0 {
			return strings.TrimSpace(parts[0])
		}
	}
	return splitHostPort(r.RemoteAddr)
}

func splitHostPort(addr string) string {
	if i := strings.LastIndex(addr, ":"); i > 0 {
		return addr[:i]
	}
	return addr
}

func cloneMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// upstreamChatURL 兼容不同厂商 OpenAI 兼容路径：
//   - 百炼 DashScope: https://dashscope.aliyuncs.com/compatible-mode → /v1/chat/completions
//   - 本地 vLLM/OpenAI: http://host:8000 或 https://api.openai.com/v1 → /v1/chat/completions 或 /chat/completions
//   - 火山方舟 Ark: https://ark.cn-beijing.volces.com/api/v3 → /chat/completions
func upstreamChatURL(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return ""
	}
	if strings.HasSuffix(base, "/v1") || strings.HasSuffix(base, "/v2") ||
		strings.HasSuffix(base, "/v3") || strings.HasSuffix(base, "/v4") ||
		strings.Contains(base, "/api/v3") {
		return base + "/chat/completions"
	}
	return base + "/v1/chat/completions"
}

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

// orderRoutes 按 X-Provider / X-Canary / 权重选择候选顺序；其余保持配置顺序用于 fallback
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
	force := strings.TrimSpace(r.Header.Get("X-Provider"))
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
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Canary")), "true") {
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

func isRetryableStatus(status int) bool {
	return status == http.StatusUnauthorized || status == http.StatusForbidden ||
		status == http.StatusNotFound || status == http.StatusRequestTimeout ||
		status == http.StatusTooManyRequests || status >= 500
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

// ChatCompletionsHandler POST /v1/chat/completions
func (g *Gateway) ChatCompletionsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ident, authStatus, authMsg := g.authenticate(r)
		if authStatus != 0 {
			writeOpenAIError(w, authStatus, authMsg, "authentication_error", "invalid_api_key")
			return
		}
		if r.Method != http.MethodPost {
			writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
		if err != nil {
			writeOpenAIError(w, http.StatusBadRequest, "read request body failed", "invalid_request_error", "invalid_body")
			return
		}
		var payload map[string]any
		if err := json.Unmarshal(body, &payload); err != nil {
			writeOpenAIError(w, http.StatusBadRequest, "invalid json body", "invalid_request_error", "invalid_json")
			return
		}
		modelName, _ := payload["model"].(string)
		modelName = strings.TrimSpace(modelName)
		if modelName == "" {
			writeOpenAIError(w, http.StatusBadRequest, "model is required", "invalid_request_error", "model_required")
			return
		}
		if len(ident.AllowedModels) > 0 && !containsString(ident.AllowedModels, modelName) {
			writeOpenAIError(w, http.StatusForbidden, "model not allowed for this api key", "permission_error", "model_not_allowed")
			return
		}
		if len(ident.AllowedProjects) > 0 && ident.Project != "" && !containsString(ident.AllowedProjects, ident.Project) {
			writeOpenAIError(w, http.StatusForbidden, "project not allowed for this api key", "permission_error", "project_not_allowed")
			return
		}
		stream, _ := payload["stream"].(bool)

		reqID := util.NewRequestID("req")
		rec := &model.InferenceRequestLog{
			RequestID: reqID,
			Model:     modelName,
			Stream:    stream,
			ClientIP:  clientIP(r),
			APIKeyID:  ident.APIKeyID,
			Project:   ident.Project,
		}
		// 漂移监控采样：从请求体计算输入文本字符数
		if msgs, ok := payload["messages"].([]any); ok {
			totalChars := 0
			for _, m := range msgs {
				if mm, ok := m.(map[string]any); ok {
					if content, ok := mm["content"].(string); ok {
						totalChars += len(content)
					}
				}
			}
			rec.PromptLength = totalChars
		}
		start := time.Now()
		var (
			ttftMs         float64
			tpotMs         float64
			inputCost      float64
			outputCost     float64
			began          bool
			fallbackFrom   string
			startedReq     = false
			promptEstimate = estimatePromptTokens(body)
		)
		var finishOnce sync.Once
		finish := func() {
			finishOnce.Do(func() {
				latency := time.Since(start)
				rec.LatencyMs = float64(latency.Microseconds()) / 1000
				if rec.TTFTMs == 0 && ttftMs > 0 {
					rec.TTFTMs = ttftMs
				}
				if rec.TPOTMs == 0 && tpotMs > 0 {
					rec.TPOTMs = tpotMs
				}
				latencySec := latency.Seconds()
				metrics.ObserveInferenceRequest(rec.Model, rec.Status, latencySec, rec.TTFTMs/1000, rec.TPOTMs/1000,
					rec.PromptTokens, rec.CompletionTokens, rec.Stream)
				if rec.Provider != "" {
					statusLabel := strconv.Itoa(rec.Status)
					metrics.ObserveInferenceProvider(rec.Provider, rec.Model, rec.ModelVersion, statusLabel, rec.Stream,
						latencySec, rec.PromptTokens, rec.CompletionTokens,
						rec.CachedTokens, rec.TotalCost)
				}
				if began {
					inflight := g.stats.Finish(rec.Model, rec.LatencyMs, rec.TTFTMs, rec.TPOTMs, rec.Status, rec.PromptTokens, rec.CompletionTokens)
					metrics.SetInferenceInflight(rec.Model, inflight)
				}
				g.recordCanaryOutcome(rec)
				if startedReq {
					g.quota.Record(rec.APIKeyID, rec.PromptTokens, rec.CompletionTokens, rec.TotalCost, time.Now())
				}
				if g.st != nil {
					logCopy := *rec
					usage := &model.InferenceUsage{
						RequestID: rec.RequestID, Provider: rec.Provider, Model: rec.Model,
						ModelVersion: rec.ModelVersion, ServiceID: rec.ServiceID, APIKeyID: rec.APIKeyID,
						Project: rec.Project, PromptTokens: rec.PromptTokens, CompletionTokens: rec.CompletionTokens,
						CachedTokens: rec.CachedTokens, InputCost: inputCost, OutputCost: outputCost,
						TotalCost: rec.TotalCost, LatencyMs: rec.LatencyMs, TTFTMs: rec.TTFTMs,
						TPOTMs: rec.TPOTMs, Status: rec.Status, Stream: rec.Stream, IsCanary: rec.IsCanary,
						FallbackFrom: fallbackFrom, Error: rec.Error,
					}
					go func() {
						ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
						defer cancel()
						if err := g.st.LogInferenceRequest(ctx, &logCopy); err != nil {
							log.Printf("gateway: log inference request failed: %v", err)
						}
						if rec.Provider != "" || rec.Status == http.StatusOK {
							if err := g.st.SaveInferenceUsage(ctx, usage); err != nil {
								log.Printf("gateway: save inference usage failed: %v", err)
							}
						}
					}()
				}
			})
		}
		defer finish()

		// 语义缓存：仅非流式请求，命中直接返回缓存响应（X-Cache: HIT）
		if !stream && g.semCache != nil {
			if body, ok := g.semCache.Get(r.Context(), modelName, payload); ok {
				rec.Status = http.StatusOK
				rec.Provider = "cache"
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-Cache", "HIT")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(body)
				finish()
				return
			}
		}

		routes, localSvc, notReady, resolveErr := g.resolveRoutes(r.Context(), modelName)
		if resolveErr != nil {
			rec.Status = http.StatusInternalServerError
			rec.Error = "route resolution failed"
			writeOpenAIError(w, http.StatusInternalServerError, "route resolution failed", "server_error", "internal_error")
			finish()
			return
		}
		if len(routes) == 0 {
			status := http.StatusNotFound
			if notReady {
				status = http.StatusServiceUnavailable
			}
			rec.Status = status
			if notReady {
				rec.Error = "inference service not ready"
				writeOpenAIError(w, status, "inference service not ready", "server_error", "service_not_ready")
			} else {
				rec.Error = "model not found"
				writeOpenAIError(w, status, fmt.Sprintf("model %q not found", modelName), "invalid_request_error", "model_not_found")
			}
			finish()
			return
		}

		now := time.Now()
		if status, msg := g.quota.AllowRequest(ident.APIKeyID, ident, now); status != 0 {
			rec.Status = status
			rec.Error = msg
			w.Header().Set("Retry-After", "1")
			writeOpenAIError(w, status, msg, "rate_limit_error", "quota_exceeded")
			finish()
			return
		}
		startedReq = true

		limit := g.cfg.DefaultMaxConcurrency
		if localSvc != nil && localSvc.MaxConcurrency > 0 {
			limit = localSvc.MaxConcurrency
		}
		release, ok := g.acquire(modelName, limit)
		if !ok {
			rec.Status = http.StatusTooManyRequests
			rec.Error = "too many concurrent requests"
			w.Header().Set("Retry-After", "1")
			writeOpenAIError(w, http.StatusTooManyRequests, "too many concurrent requests", "rate_limit_error", "concurrency_limit")
			finish()
			return
		}
		defer release()
		inflight := g.stats.Begin(modelName)
		began = true
		metrics.SetInferenceInflight(modelName, inflight)
		w.Header().Set("X-Request-Id", reqID)

		ordered := g.orderRoutes(routes, r, modelName)
		if len(ordered) == 0 {
			rec.Status = http.StatusServiceUnavailable
			rec.Error = "all canary routes rolled back and no stable route"
			writeOpenAIError(w, rec.Status, rec.Error, "server_error", "providers_unavailable")
			finish()
			return
		}
		var (
			finalResp    *http.Response
			finalRoute   provider.Route
			finalCancel  context.CancelFunc
			finalStatus  int
			finalCT      string
			lastProvider string
			lastErrMsg   string
			attemptedAny bool
		)

	attemptLoop:
		for idx, route := range ordered {
			allowed, state := g.breaker.Allow(route.Provider, modelName)
			g.updateCircuitMetric(route.Provider, modelName, state)
			if !allowed {
				if idx+1 < len(ordered) && ordered[idx+1].Provider != route.Provider {
					metrics.IncInferenceFallback(modelName, route.Provider, ordered[idx+1].Provider)
				}
				lastErrMsg = "provider circuit open: " + route.Provider
				continue
			}
			if idx > 0 && lastProvider != "" && lastProvider != route.Provider {
				metrics.IncInferenceFallback(modelName, lastProvider, route.Provider)
				if fallbackFrom == "" {
					fallbackFrom = lastProvider
				}
			}
			attemptedAny = true
			tries := 1 + g.cfg.MaxRetries
			if tries < 1 {
				tries = 1
			}
			for try := 0; try < tries; try++ {
				if try > 0 {
					backoff := time.Duration(g.cfg.RetryBackoffMs) * time.Millisecond
					if backoff <= 0 {
						backoff = 50 * time.Millisecond
					}
					select {
					case <-time.After(backoff * time.Duration(try)):
					case <-r.Context().Done():
						// 客户端断开不算上游失败，不记熔断；但必须复位半开探测标记，
						// 否则 probeInFlight 永真，该 provider+model 被永久熔断
						g.breaker.RecordAbort(route.Provider, modelName)
						finalStatus = 499
						lastProvider = route.Provider
						lastErrMsg = "client canceled"
						break attemptLoop
					}
				}
				routeCtx, cancel := context.WithTimeout(r.Context(), g.routeTimeout(route))
				resp, sendErr := g.sendUpstream(routeCtx, route, payload, modelName, stream)
				if sendErr != nil {
					cancel()
					if r.Context().Err() != nil {
						// 客户端断开不算上游失败，不记熔断；复位半开探测标记防永久熔断
						g.breaker.RecordAbort(route.Provider, modelName)
						finalStatus = 499
						lastProvider = route.Provider
						lastErrMsg = "client canceled"
						break attemptLoop
					}
					st := g.breaker.RecordFailure(route.Provider, modelName)
					g.updateCircuitMetric(route.Provider, modelName, st)
					if route.Canary {
						g.recordCanaryAttempt(modelName, route.Provider, false, float64(time.Since(start).Microseconds())/1000)
					}
					lastProvider = route.Provider
					if fallbackFrom == "" {
						fallbackFrom = route.Provider
					}
					if errors.Is(routeCtx.Err(), context.DeadlineExceeded) {
						lastErrMsg = "upstream timeout"
						finalStatus = http.StatusGatewayTimeout
					} else {
						lastErrMsg = "upstream unreachable: " + sendErr.Error()
						finalStatus = http.StatusBadGateway
					}
					continue
				}
				if resp.StatusCode >= 400 {
					_, _ = io.ReadAll(io.LimitReader(resp.Body, 1<<20)) // drain body
					_ = resp.Body.Close()
					cancel()
					lastProvider = route.Provider
					if route.Canary {
						g.recordCanaryAttempt(modelName, route.Provider, false, float64(time.Since(start).Microseconds())/1000)
					}
					if isRetryableStatus(resp.StatusCode) {
						st := g.breaker.RecordFailure(route.Provider, modelName)
						g.updateCircuitMetric(route.Provider, modelName, st)
						if fallbackFrom == "" {
							fallbackFrom = route.Provider
						}
						finalStatus = resp.StatusCode
						lastErrMsg = fmt.Sprintf("upstream status %d", resp.StatusCode)
						continue
					}
					// 4xx 参数类错误不重试/不降级，直接返回脱敏错误
					finalStatus = resp.StatusCode
					finalCT = resp.Header.Get("Content-Type")
					finalRoute = route
					break attemptLoop
				}
				// 成功响应：关闭熔断
				g.breaker.RecordSuccess(route.Provider, modelName)
				g.updateCircuitMetric(route.Provider, modelName, g.breaker.State(route.Provider, modelName))
				finalResp = resp
				finalRoute = route
				finalCancel = cancel
				break attemptLoop
			}
		}

		if finalResp != nil {
			if finalCancel != nil {
				defer finalCancel()
			}
			defer finalResp.Body.Close()
			rec.Provider = finalRoute.Provider
			rec.ModelVersion = finalRoute.ModelVersion
			rec.ServiceID = finalRoute.ServiceID
			rec.IsCanary = finalRoute.Canary
			if rec.Provider != "" {
				w.Header().Set("X-Provider", rec.Provider)
			}
			if rec.ModelVersion != "" {
				w.Header().Set("X-Model-Version", rec.ModelVersion)
			}
			if rec.IsCanary {
				w.Header().Set("X-Canary", "true")
			}
			if finalRoute.ProviderType != "" {
				w.Header().Set("X-Provider-Type", finalRoute.ProviderType)
			}

			contentType := finalResp.Header.Get("Content-Type")
			if contentType == "" {
				if stream {
					contentType = "text/event-stream"
				} else {
					contentType = "application/json"
				}
			}
			w.Header().Set("Content-Type", contentType)
			if stream {
				flusher, _ := w.(http.Flusher)
				rec.Status = http.StatusOK
				reader := bufio.NewReader(finalResp.Body)
				firstChunkAt := time.Time{}
				completionText := strings.Builder{}
				usageFound := false
				usage := responseUsage{}
				for {
					line, readErr := reader.ReadString('\n')
					if len(line) > 0 {
						if strings.HasPrefix(line, "data:") {
							data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
							if data != "" && data != "[DONE]" {
								var chunk struct {
									Usage   *chatUsageJSON `json:"usage"`
									Choices []struct {
										Delta struct {
											Content string `json:"content"`
										} `json:"delta"`
									} `json:"choices"`
								}
								if json.Unmarshal([]byte(data), &chunk) == nil {
									if chunk.Usage != nil && (chunk.Usage.PromptTokens > 0 || chunk.Usage.CompletionTokens > 0) {
										usage = chunk.Usage.toUsage()
										usageFound = true
									}
									for _, c := range chunk.Choices {
										if c.Delta.Content != "" {
											if firstChunkAt.IsZero() {
												firstChunkAt = time.Now()
												ttftMs = float64(firstChunkAt.Sub(start).Microseconds()) / 1000
												rec.TTFTMs = ttftMs
											}
											completionText.WriteString(c.Delta.Content)
										}
									}
								}
							}
							if _, writeErr := io.WriteString(w, line); writeErr != nil {
								rec.Error = "client write failed"
								rec.Status = http.StatusBadGateway
								break
							}
							if !strings.HasSuffix(line, "\n") {
								_, _ = io.WriteString(w, "\n")
							}
							_, _ = io.WriteString(w, "\n")
							if flusher != nil {
								flusher.Flush()
							}
						} else {
							if _, writeErr := io.WriteString(w, line); writeErr != nil {
								rec.Error = "client write failed"
								rec.Status = http.StatusBadGateway
								break
							}
							if flusher != nil {
								flusher.Flush()
							}
						}
					}
					if readErr != nil {
						if readErr != io.EOF {
							rec.Error = "stream read failed: " + readErr.Error()
							if rec.Status == 0 {
								rec.Status = http.StatusBadGateway
							}
						}
						break
					}
				}
				if usageFound {
					rec.PromptTokens = usage.PromptTokens
					rec.CompletionTokens = usage.CompletionTokens
					rec.CachedTokens = usage.CachedTokens
				} else {
					rec.PromptTokens = promptEstimate
					rec.CompletionTokens = estimateTextTokens(completionText.String())
				}
				if rec.PromptTokens == 0 {
					rec.PromptTokens = promptEstimate
				}
				if rec.TTFTMs > 0 && rec.CompletionTokens > 0 {
					rec.TPOTMs = float64(time.Since(start).Microseconds())/1000 - rec.TTFTMs
					if rec.TPOTMs < 0 {
						rec.TPOTMs = 0
					}
					rec.TPOTMs = rec.TPOTMs / float64(rec.CompletionTokens)
					tpotMs = rec.TPOTMs
				}
				if rec.Status == 0 {
					rec.Status = http.StatusOK
				}
			} else {
				respBody, readErr := io.ReadAll(io.LimitReader(finalResp.Body, 16<<20))
				if readErr != nil {
					rec.Status = http.StatusBadGateway
					rec.Error = "read upstream response failed"
					writeOpenAIError(w, rec.Status, "read upstream response failed", "server_error", "upstream_read_error")
					finish()
					return
				}
				if g.semCache != nil {
					w.Header().Set("X-Cache", "MISS")
				}
				w.WriteHeader(finalResp.StatusCode)
				_, _ = w.Write(respBody)
				// 语义缓存：成功后写入（仅非流式）
				if g.semCache != nil {
					g.semCache.Set(r.Context(), modelName, payload, respBody)
				}
				rec.Status = finalResp.StatusCode
				var parsed struct {
					Usage   *chatUsageJSON `json:"usage"`
					Choices []struct {
						Message struct {
							Content string `json:"content"`
						} `json:"message"`
					} `json:"choices"`
				}
				if json.Unmarshal(respBody, &parsed) == nil {
					if parsed.Usage != nil {
						u := parsed.Usage.toUsage()
						rec.PromptTokens = u.PromptTokens
						rec.CompletionTokens = u.CompletionTokens
						rec.CachedTokens = u.CachedTokens
					}
					if rec.CompletionTokens == 0 && len(parsed.Choices) > 0 {
						rec.CompletionTokens = estimateTextTokens(parsed.Choices[0].Message.Content)
					}
				}
				if rec.PromptTokens == 0 {
					rec.PromptTokens = promptEstimate
				}
			}
			inCost, outCost, totalCost := computeCost(finalRoute, rec.PromptTokens, rec.CompletionTokens, rec.CachedTokens)
			inputCost, outputCost = inCost, outCost
			rec.TotalCost = totalCost
			finish()
			return
		}

		// 所有路由失败/被熔断跳过
		if finalStatus == 0 {
			if !attemptedAny {
				finalStatus = http.StatusServiceUnavailable
				lastErrMsg = "all providers circuit open"
			} else {
				finalStatus = http.StatusBadGateway
			}
		}
		rec.Status = finalStatus
		rec.Provider = lastProvider
		rec.Error = lastErrMsg
		// 错误响应统一脱敏：不透传上游原始 body（可能泄露请求 ID/主机名/内部消息）
		if finalStatus >= 400 {
			errType := "server_error"
			errCode := "upstream_error"
			switch finalStatus {
			case http.StatusBadRequest:
				errType, errCode = "invalid_request_error", "bad_request"
			case http.StatusUnauthorized, http.StatusForbidden:
				errType, errCode = "authentication_error", "auth_failed"
			case http.StatusNotFound:
				errType, errCode = "invalid_request_error", "not_found"
			case http.StatusTooManyRequests:
				errType, errCode = "rate_limit_error", "rate_limited"
			case http.StatusGatewayTimeout:
				errType, errCode = "timeout_error", "upstream_timeout"
			case http.StatusServiceUnavailable:
				errType, errCode = "server_error", "providers_unavailable"
			case http.StatusBadGateway:
				errType, errCode = "server_error", "upstream_unreachable"
			}
			msg := lastErrMsg
			if msg == "" {
				msg = "all inference providers failed"
			}
			writeOpenAIError(w, finalStatus, msg, errType, errCode)
		} else {
			// 成功响应：透传上游 body + headers（finalResp != nil 已在上方 return，此分支仅成功路径）
			if finalCT != "" {
				w.Header().Set("Content-Type", finalCT)
			}
			if finalRoute.Provider != "" {
				w.Header().Set("X-Provider", finalRoute.Provider)
			}
			w.WriteHeader(finalStatus)
			_, _ = io.Copy(w, finalResp.Body)
			_ = finalResp.Body.Close()
		}
		finish()
	}
}

// PlaygroundCall 在线试模型：复用 ChatCompletionsHandler 的核心路由逻辑，
// 但跳过 API Key 鉴权，直接使用 default identity（不记 API Key 台账）。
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
	for _, route := range routes {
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
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			_ = resp.Body.Close()
			cancel()
			lastErr = fmt.Sprintf("upstream status %d: %s", resp.StatusCode, string(body))
			if isRetryableStatus(resp.StatusCode) {
				if st := g.breaker.RecordFailure(route.Provider, modelName); st == provider.BreakerOpen {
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

func containsString(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeOpenAIError(w http.ResponseWriter, status int, message, errType, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"message": message,
			"type":    errType,
			"code":    code,
		},
	})
}
