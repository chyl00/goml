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
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"base/internal/config"
	gwquota "base/internal/gateway/quota"
	"base/internal/metrics"
	"base/internal/model"
	"base/internal/ports"
	"base/internal/provider"
	"base/internal/store"
	"base/internal/types"
	"base/internal/util"

	"github.com/redis/go-redis/v9"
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
	quota    *gwquota.Manager
	semCache *SemanticCache // 语义缓存（nil = 关闭）
	client   *http.Client

	limMu   sync.Mutex
	limiter map[string]chan struct{}

	// 路由策略状态：平滑加权轮询（weighted）与最近延迟选择需要的轻量运行态
	rrMu    sync.Mutex
	rrState map[string]map[string]int

	svcCacheMu sync.RWMutex
	svcCache   map[string]svcCacheEntry

	keyCacheMu sync.RWMutex
	keyCache   map[string]keyCacheEntry
	keyTTL     time.Duration
	routeTTL   time.Duration
	// API Key / 路由缓存跨副本失效（Redis Pub/Sub）
	keySubMu      sync.Mutex
	keySubStarted bool
	keyRedis      *redis.Client
	subCtxMu      sync.RWMutex
	subCtx        context.Context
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
		breaker: provider.NewBreakerWithOptions(provider.BreakerOptions{
			FailureThreshold:         cfg.CircuitBreakerFailureThreshold,
			OpenSeconds:              cfg.CircuitBreakerOpenSeconds,
			MaxOpenSeconds:           cfg.CircuitBreakerMaxOpenSeconds,
			WindowSeconds:            cfg.CircuitBreakerWindowSeconds,
			MinWindowRequests:        cfg.CircuitBreakerMinWindowRequests,
			ErrorRateThreshold:       cfg.CircuitBreakerErrorRateThreshold,
			MaxEjectionPercent:       cfg.CircuitBreakerMaxEjectionPercent,
			RateLimitCooldownSeconds: cfg.CircuitBreakerRateLimitCooldownSeconds,
			ExponentialBackoff:       true,
		}),
		canary: newCanaryGuard(cfg),
		quota:  gwquota.New(cfg.ProjectQuota, nil),
		client: &http.Client{
			Transport: &http.Transport{
				MaxIdleConns:        100,
				MaxIdleConnsPerHost: 32,
				IdleConnTimeout:     60 * time.Second,
			},
		},
		limiter:  map[string]chan struct{}{},
		rrState:  map[string]map[string]int{},
		svcCache: map[string]svcCacheEntry{},
		keyCache: map[string]keyCacheEntry{},
		keyTTL:   5 * time.Second,
		routeTTL: time.Duration(cfg.RouteCacheTTLMs) * time.Millisecond,
		subCtx:   context.Background(),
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
func (g *Gateway) Stats() ports.GatewayStats { return g.stats }

// SetSemanticCache 注入语义缓存（main 在 Redis 可用时创建；nil = 关闭）
func (g *Gateway) SetSemanticCache(c *SemanticCache) { g.semCache = c }

// SetLifecycleContext 绑定网关后台订阅的生命周期（须在 SetQuotaRedis 之前调用）。
func (g *Gateway) SetLifecycleContext(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	g.subCtxMu.Lock()
	g.subCtx = ctx
	g.subCtxMu.Unlock()
}

func (g *Gateway) subscriberContext() context.Context {
	g.subCtxMu.RLock()
	ctx := g.subCtx
	g.subCtxMu.RUnlock()
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// SetQuotaRedis 注入配额 Redis 后端（Redis 可用时多副本共享计数；nil = 内存降级），
// 同时启动 API Key / 路由缓存失效 Pub/Sub 订阅（多副本吊销 ≤5s 窗口降为近实时）。
func (g *Gateway) SetQuotaRedis(cli *redis.Client) {
	g.quota.SetRedis(cli)
	g.startAPIKeyInvalidationSubscriber(cli)
}

// SetQuotaSoftLimitHook 注册项目预算软限告警回调（80% 阈值、按项目/类型/周期去重）。
func (g *Gateway) SetQuotaSoftLimitHook(fn func(project, kind string, used, limit, ratio float64)) {
	g.quota.SetSoftLimitHook(fn)
}

// Traffic 返回单模型流量快照（供 main 适配为 k8s.TrafficStatsProvider）
func (g *Gateway) Traffic(modelName string) (Snapshot, bool) { return g.stats.Snapshot(modelName) }

// ProviderCatalog 返回已配置厂商（脱敏，不返回明文密钥）
func (g *Gateway) ProviderCatalog() []provider.ProviderInfo { return g.registry.ProviderInfos() }

// ModelCatalog 返回模型目录（本地服务 + 云厂商绑定）
func (g *Gateway) ModelCatalog() []provider.ModelInfo { return g.registry.ModelInfos() }

// invalidateLocalServiceCache 清理当前进程路由缓存（供本机调用与 Pub/Sub 回调复用）。
func (g *Gateway) invalidateLocalServiceCache(modelName string) {
	g.svcCacheMu.Lock()
	defer g.svcCacheMu.Unlock()
	if modelName == "" {
		g.svcCache = map[string]svcCacheEntry{}
		return
	}
	delete(g.svcCache, modelName)
}

// InvalidateServiceCache 服务状态/端点变化后主动失效路由缓存，
// 并通过 Redis Pub/Sub 广播到所有 gateway 副本（控制面与数据面分进程部署时数据面立即可见）。
func (g *Gateway) InvalidateServiceCache(modelName string) {
	g.invalidateLocalServiceCache(modelName)
	g.keySubMu.Lock()
	cli := g.keyRedis
	g.keySubMu.Unlock()
	if cli != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = cli.Publish(ctx, serviceCacheInvalidateChannel, modelName).Err()
	}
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
		ident, status, msg := g.authenticate(r)
		if status != 0 {
			writeOpenAIError(w, status, msg, "authentication_error", "invalid_api_key")
			return
		}
		if r.Method != http.MethodGet {
			writeOpenAIError(w, http.StatusMethodNotAllowed, "method not allowed", "invalid_request_error", "method_not_allowed")
			return
		}
		if !ident.AllowsScope(ports.ScopeModelsList) {
			writeOpenAIError(w, http.StatusForbidden, "api key missing required scope "+ports.ScopeModelsList, "permission_error", "insufficient_scope")
			return
		}
		if !ident.AllowsProject(ident.Project) {
			writeOpenAIError(w, http.StatusForbidden, "project not allowed for this api key", "permission_error", "project_not_allowed")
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
				if name == "" || seen[name] || !ident.AllowsModel(name) {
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
			if seen[mi.Alias] || !ident.AllowsModel(mi.Alias) {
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
				"modelType":     mi.ModelType,
				"capabilities":  caps,
				"contextWindow": mi.ContextWindow,
				"maxOutput":     mi.MaxOutput,
				"rateLimitRpm":  mi.RateLimitRPM,
				"version":       mi.Version,
				"docsUrl":       mi.DocsURL,
				"providers":     providers,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
	}
}

func (g *Gateway) acquire(ctx context.Context, modelName string, limit int) (func(), bool) {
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
	case <-ctx.Done():
		// 客户端断开/超时后立即放弃排队，避免占住等待名额（审计 P2）
		return nil, false
	}
}

func estimateTextTokens(s string) int {
	if s == "" {
		return 0
	}
	// 粗略估算：CJK 等非 ASCII 字符约 1 token/字，ASCII 约 4 字符/token（审计 P2）
	cjk := 0
	total := 0
	for _, r := range s {
		total++
		if r >= 0x2E80 {
			cjk++
		}
	}
	ascii := total - cjk
	return cjk + (ascii+3)/4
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

// ClientIP 导出的客户端 IP 提取（供 handler 层批量推理等入口复用同一规范化逻辑）
func ClientIP(r *http.Request) string { return clientIP(r) }

func clientIP(r *http.Request) string {
	// 仅在反向代理场景可信：XFF 取第一段且必须是合法 IP，否则回落 RemoteAddr；
	// 不校验的任意字符串会污染审计日志（日志注入）并伪造来源 IP（审计 P2）。
	if ip := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); ip != "" {
		parts := strings.Split(ip, ",")
		if first := strings.TrimSpace(parts[0]); first != "" {
			if parsed := net.ParseIP(first); parsed != nil {
				return parsed.String()
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		if parsed := net.ParseIP(host); parsed != nil {
			return parsed.String()
		}
		return host
	}
	return r.RemoteAddr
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

// ChatCompletionsHandler POST /v1/chat/completions
func (g *Gateway) ChatCompletionsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		prelude, ok := g.readOpenAIRequest(w, r)
		if !ok {
			return
		}
		ident, payload, modelName, body, stream := prelude.ident, prelude.payload, prelude.modelName, prelude.body, prelude.stream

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
				if rec.Provider != "" && rec.Provider != "cache" {
					g.stats.ObserveProvider(rec.Model, rec.Provider, rec.LatencyMs, rec.Status >= 200 && rec.Status < 400)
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
							metrics.IncInferenceUsageWriteError("request_log")
							log.Printf("gateway: log inference request failed: %v", err)
						}
						if rec.Provider != "" || rec.Status == http.StatusOK {
							if err := g.st.SaveInferenceUsage(ctx, usage); err != nil {
								metrics.IncInferenceUsageWriteError("usage")
								log.Printf("gateway: save inference usage failed: %v", err)
							}
						}
					}()
				}
			})
		}
		defer finish()

		// 响应缓存（精确哈希、租户分区隔离）：仅非流式且 temperature==0，命中直接返回（X-Cache: HIT）
		cacheScope := cachePartition(ident)
		if !stream && g.semCache != nil && cacheScope != "" {
			if body, ok := g.semCache.Get(r.Context(), cacheScope, modelName, payload); ok {
				rec.Status = http.StatusOK
				rec.Provider = "cache"
				// 命中不计费、不扣配额；解析原 usage 仅用于缓存 ROI 指标（saved tokens）。
				var cached struct {
					Usage *chatUsageJSON `json:"usage"`
				}
				if json.Unmarshal(body, &cached) == nil && cached.Usage != nil {
					u := cached.Usage.toUsage()
					metrics.AddInferenceCacheSavedTokens(modelName, u.PromptTokens+u.CompletionTokens)
				}
				metrics.IncInferenceCacheHit(modelName, "exact")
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
			writeOpenAIError(w, status, msg, "rate_limit_error", quotaExceededCode(msg))
			finish()
			return
		}
		startedReq = true

		limit := g.cfg.DefaultMaxConcurrency
		if localSvc != nil && localSvc.MaxConcurrency > 0 {
			limit = localSvc.MaxConcurrency
		}
		release, ok := g.acquire(r.Context(), modelName, limit)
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
			tries, backoff := g.attemptPolicy()
			for try := 0; try < tries; try++ {
				if try > 0 {
					select {
					case <-time.After(backoff(try)):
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
						st := g.breaker.RecordFailureStatus(route.Provider, modelName, resp.StatusCode)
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
			contentType := finalResp.Header.Get("Content-Type")
			writeUpstreamResponseHeaders(w, rec.Provider, rec.ModelVersion, rec.IsCanary, finalRoute.ProviderType, contentType, stream)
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
				// 响应缓存：成功后写入（仅非流式、temperature==0，按租户分区隔离）
				if g.semCache != nil {
					g.semCache.Set(r.Context(), cacheScope, modelName, payload, respBody)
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
			errType, errCode := openAIUpstreamError(finalStatus)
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
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
			_ = resp.Body.Close()
			cancel()
			lastErr = fmt.Sprintf("upstream status %d", resp.StatusCode)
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

// allowModelRPM 模型级 RPM 限流（优先 Redis 原子分钟桶，多副本一致；Redis 不可用时降级内存滑动窗口）。
// 模型目录中的 rateLimitRpm 是可执行上限，而非仅展示字段；0 表示未配置、跳过。
func (g *Gateway) allowModelRPM(modelName string, rpm int, now time.Time) bool {
	return g.quota.AllowModelRequest(modelName, rpm, now)
}

// resolveTargetProject 解析 X-Project-Id 跨项目调用目标：
//   - 未指定或与 Key 默认项目一致：沿用默认项目（仍需通过 AllowsProject 校验）；
//   - 指定其他项目：仅当 Key 的 AllowedProjects 显式包含目标项目时允许（空白名单不放行跨项目，
//     避免默认 Key 伪造 X-Project-Id 读取/写入其他项目配额、审计与缓存分区）。
func resolveTargetProject(ident Identity, requested string) (string, bool) {
	requested = strings.TrimSpace(requested)
	if requested == "" || requested == ident.Project {
		return ident.Project, ident.AllowsProject(ident.Project)
	}
	if len(ident.AllowedProjects) == 0 {
		return "", false
	}
	if !ident.AllowsProject(requested) {
		return "", false
	}
	return requested, true
}

// cachePartition 生成网关响应缓存的租户隔离分区（project + apiKey）。
// 对齐 LiteLLM 精确缓存按 caller 分区：默认不跨项目/跨 Key 共享响应，避免租户数据回显；
// 身份字段都为空时返回空串，调用方跳过缓存（fail-closed）。
func cachePartition(ident Identity) string {
	project := strings.TrimSpace(ident.Project)
	key := strings.TrimSpace(ident.APIKeyID)
	if project == "" && key == "" {
		return ""
	}
	return project + "|" + key
}

// quotaExceededCode 将配额拒绝原因映射为可机读的 429 细分错误码。
// 对齐主流 MaaS 网关（百炼/LiteLLM/OpenAI）做法：HTTP 状态统一 429，code 区分 RPM/TPM/预算/项目预算，
// 客户端可据此决定退避、切换 Key 或停止重试。
func quotaExceededCode(message string) string {
	m := strings.ToLower(message)
	switch {
	case strings.Contains(m, "project") && strings.Contains(m, "daily token budget"):
		return "project_budget_exhausted"
	case strings.Contains(m, "project") && strings.Contains(m, "tpm"):
		return "project_tpm_limit_exceeded"
	case strings.Contains(m, "rpm"):
		return "rpm_limit_exceeded"
	case strings.Contains(m, "tpm"):
		return "tpm_limit_exceeded"
	case strings.Contains(m, "token budget"):
		return "budget_exhausted"
	default:
		return "quota_exceeded"
	}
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
