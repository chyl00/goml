// Package gateway 阶段 C 推理网关：多厂商路由/灰度/熔断重试/多租户 API Key/配额/成本台账/可观测。
package gateway

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"base/internal/config"
	gwquota "base/internal/gateway/quota"
	"base/internal/model"
	"base/internal/ports"
	"base/internal/provider"

	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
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
	statsPubOnce  sync.Once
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
			Transport: otelhttp.NewTransport(&http.Transport{
				MaxIdleConns:        100,
				MaxIdleConnsPerHost: 32,
				IdleConnTimeout:     60 * time.Second,
			}),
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
	g.startStatsPublisher(cli)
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
