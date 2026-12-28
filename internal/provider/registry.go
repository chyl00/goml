// Package provider 提供阶段 C 多厂商模型接入抽象：
// 统一模型目录、Provider 路由、API Key 解析、熔断器与 Mock 上游，屏蔽百炼/火山/OpenAI 兼容/本地 vLLM 差异。
package provider

import (
	"log"
	"os"
	"strings"

	"base/internal/config"
)

// Price 模型 Token 单价（每百万 token，美元/元由部署方统一定义，仅用于相对成本统计）
type Price struct {
	InputPerMillion  float64 `json:"inputPerMillion,omitempty"`
	OutputPerMillion float64 `json:"outputPerMillion,omitempty"`
	CachedPerMillion float64 `json:"cachedPerMillion,omitempty"`
}

// Route 一次请求可用的上游候选（本地 InferenceService 或云厂商/本地兼容服务）
type Route struct {
	Provider       string            `json:"provider"`
	ProviderType   string            `json:"providerType"`
	BaseURL        string            `json:"baseUrl,omitempty"`
	UpstreamModel  string            `json:"upstreamModel,omitempty"`
	APIKey         string            `json:"-"`
	Headers        map[string]string `json:"-"`
	TimeoutSeconds int               `json:"timeoutSeconds,omitempty"`
	ModelVersion   string            `json:"modelVersion,omitempty"`
	Price          Price             `json:"price,omitempty"`
	Weight         int               `json:"weight"`
	Canary         bool              `json:"canary,omitempty"`
	IsLocal        bool              `json:"isLocal,omitempty"`
	ServiceID      string            `json:"serviceId,omitempty"`
	Engine         string            `json:"engine,omitempty"`
	MaxConcurrency int               `json:"maxConcurrency,omitempty"`
}

// ProviderInfo 脱敏后的 Provider 信息（API 展示）
type ProviderInfo struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	BaseURL  string   `json:"baseUrl"`
	HasKey   bool     `json:"hasKey"`
	Disabled bool     `json:"disabled"`
	Timeout  int      `json:"timeoutSeconds"`
	Models   []string `json:"models,omitempty"`
	Healthy  bool     `json:"configured"`
}

// ModelRouteInfo 模型在控制台展示的可用路由摘要（不含密钥/内网地址）。
type ModelRouteInfo struct {
	Provider      string `json:"provider"`
	ProviderType  string `json:"providerType,omitempty"`
	UpstreamModel string `json:"upstreamModel,omitempty"`
	Weight        int    `json:"weight,omitempty"`
	Canary        bool   `json:"canary,omitempty"`
	Local         bool   `json:"local,omitempty"`
	Price         Price  `json:"price,omitempty"`
}

// ModelInfo 对外模型目录信息（模型广场/体验中心展示：描述、能力、上下文、路由与价格）。
type ModelInfo struct {
	Alias         string           `json:"id"`
	Description   string           `json:"description,omitempty"`
	ModelType     string           `json:"modelType,omitempty"`
	Capabilities  []string         `json:"capabilities,omitempty"`
	ContextWindow int              `json:"contextWindow,omitempty"`
	MaxOutput     int              `json:"maxOutput,omitempty"`
	RateLimitRPM  int              `json:"rateLimitRpm,omitempty"`
	Version       string           `json:"version,omitempty"`
	DocsURL       string           `json:"docsUrl,omitempty"`
	Providers     []string         `json:"providers,omitempty"`
	HasLocal      bool             `json:"hasLocal,omitempty"`
	Routes        []ModelRouteInfo `json:"routes,omitempty"`
}

// Plan 某对外模型别名的路由计划
type Plan struct {
	Model ModelInfo
	Local *config.ModelProviderBinding
	Cloud []Route
}

// Registry 模型目录与 Provider 注册表（启动时由配置构建，密钥运行时从环境变量读取）
type Registry struct {
	providers     map[string]config.ProviderConfig
	models        map[string]config.ModelConfig
	modelOrder    []string
	providerOrder []string
}

// NewRegistry 根据网关配置构建注册表
func NewRegistry(cfg config.GatewayConfig) *Registry {
	r := &Registry{
		providers: map[string]config.ProviderConfig{},
		models:    map[string]config.ModelConfig{},
	}
	for _, p := range cfg.Providers {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			continue
		}
		p.Name = name
		p.Type = strings.ToLower(strings.TrimSpace(p.Type))
		if p.Type == "" {
			p.Type = "openai_compatible"
		}
		r.providers[name] = p
		r.providerOrder = append(r.providerOrder, name)
	}
	for _, m := range cfg.Models {
		alias := strings.TrimSpace(m.Alias)
		if alias == "" {
			continue
		}
		m.Alias = alias
		r.models[alias] = m
		r.modelOrder = append(r.modelOrder, alias)
	}
	// 启动期校验：模型引用的 provider 必须已注册（"local" 为内部推理服务，不在此列）
	for _, alias := range r.modelOrder {
		m := r.models[alias]
		for _, b := range m.Bindings {
			if b.Provider == "" || b.Provider == "local" {
				continue
			}
			if _, ok := r.providers[b.Provider]; !ok {
				log.Printf("WARNING: model %q references unknown provider %q — route will 404 at runtime", alias, b.Provider)
			}
		}
	}
	return r
}

// resolveKey 读取 Provider 密钥：明文配置优先，其次 APIKeyEnv 环境变量
func resolveKey(p config.ProviderConfig) (string, bool) {
	key := strings.TrimSpace(p.APIKey)
	if p.APIKeyEnv != "" {
		if env := strings.TrimSpace(os.Getenv(p.APIKeyEnv)); env != "" {
			key = env
		}
	}
	required := p.Type == "bailian" || p.Type == "volcengine_ark"
	if key == "" && required {
		return "", false
	}
	// mock / local_vllm / openai_compatible 允许空密钥（内网部署不鉴权）；其余类型空 key 视为配置缺失
	if key == "" && p.Type != "mock" && p.Type != "local_vllm" && p.Type != "openai_compatible" {
		return "", false
	}
	return key, true
}

// Lookup 解析模型别名的本地绑定与云厂商候选路由
func (r *Registry) Lookup(alias string) Plan {
	plan := Plan{Model: ModelInfo{Alias: alias}}
	m, ok := r.models[alias]
	if !ok {
		return plan
	}
	plan.Model.Description = strings.TrimSpace(m.Description)
	plan.Model.Capabilities = append([]string(nil), m.Capabilities...)
	plan.Model.ModelType = strings.TrimSpace(m.ModelType)
	if plan.Model.ModelType == "" {
		plan.Model.ModelType = inferModelType(m.Capabilities)
	}
	plan.Model.ContextWindow = m.ContextWindow
	plan.Model.MaxOutput = m.MaxOutput
	plan.Model.RateLimitRPM = m.RateLimitRPM
	plan.Model.Version = strings.TrimSpace(m.Version)
	plan.Model.DocsURL = strings.TrimSpace(m.DocsURL)
	for i := range m.Bindings {
		b := m.Bindings[i]
		provName := strings.TrimSpace(b.Provider)
		if provName == "" {
			continue
		}
		if provName == "local" || provName == "local_vllm" {
			bc := b
			if bc.Weight <= 0 {
				bc.Weight = 100
			}
			plan.Local = &bc
			plan.Model.HasLocal = true
			plan.Model.Providers = append(plan.Model.Providers, "local")
			plan.Model.Routes = append(plan.Model.Routes, ModelRouteInfo{
				Provider: "local", ProviderType: "local_vllm", UpstreamModel: bc.UpstreamModel,
				Weight: bc.Weight, Local: true,
				Price: Price{
					InputPerMillion:  bc.InputPricePerMillion,
					OutputPerMillion: bc.OutputPricePerMillion,
					CachedPerMillion: bc.CachedPricePerMillion,
				},
			})
			continue
		}
		p, exists := r.providers[provName]
		if !exists || p.Disabled {
			continue
		}
		key, usable := resolveKey(p)
		if !usable {
			continue
		}
		route := Route{
			Provider:       p.Name,
			ProviderType:   p.Type,
			BaseURL:        strings.TrimRight(strings.TrimSpace(p.BaseURL), "/"),
			UpstreamModel:  b.UpstreamModel,
			APIKey:         key,
			Headers:        p.Headers,
			TimeoutSeconds: p.TimeoutSeconds,
			Price: Price{
				InputPerMillion:  b.InputPricePerMillion,
				OutputPerMillion: b.OutputPricePerMillion,
				CachedPerMillion: b.CachedPricePerMillion,
			},
			Weight: b.Weight,
			Canary: b.Canary,
		}
		if route.UpstreamModel == "" {
			route.UpstreamModel = alias
		}
		if route.Weight <= 0 {
			route.Weight = 100
		}
		plan.Cloud = append(plan.Cloud, route)
		plan.Model.Providers = append(plan.Model.Providers, p.Name)
		plan.Model.Routes = append(plan.Model.Routes, ModelRouteInfo{
			Provider: route.Provider, ProviderType: route.ProviderType,
			UpstreamModel: route.UpstreamModel, Weight: route.Weight, Canary: route.Canary,
			Price: route.Price,
		})
	}
	return plan
}

// ProviderInfos 返回脱敏 Provider 列表（含模型别名绑定）
func (r *Registry) ProviderInfos() []ProviderInfo {
	out := make([]ProviderInfo, 0, len(r.providerOrder))
	for _, name := range r.providerOrder {
		p := r.providers[name]
		key, usable := resolveKey(p)
		info := ProviderInfo{
			Name:     p.Name,
			Type:     p.Type,
			BaseURL:  p.BaseURL,
			HasKey:   key != "",
			Disabled: p.Disabled,
			Timeout:  p.TimeoutSeconds,
			Healthy:  usable && !p.Disabled,
		}
		for _, alias := range r.modelOrder {
			for _, b := range r.models[alias].Bindings {
				if b.Provider == name {
					info.Models = append(info.Models, alias)
					break
				}
			}
		}
		out = append(out, info)
	}
	return out
}

// ModelInfos 返回对外模型目录
func (r *Registry) ModelInfos() []ModelInfo {
	out := make([]ModelInfo, 0, len(r.modelOrder))
	for _, alias := range r.modelOrder {
		plan := r.Lookup(alias)
		out = append(out, plan.Model)
	}
	return out
}

// inferModelType 从能力标签推断模型类型（未配置 modelType 时兜底）。
func inferModelType(caps []string) string {
	for _, c := range caps {
		switch strings.ToLower(strings.TrimSpace(c)) {
		case "embedding", "embed":
			return "embedding"
		case "rerank":
			return "rerank"
		case "vision", "image", "multimodal":
			return "chat"
		case "audio":
			return "audio"
		}
	}
	for _, c := range caps {
		if strings.EqualFold(strings.TrimSpace(c), "chat") || strings.EqualFold(strings.TrimSpace(c), "completion") {
			return "chat"
		}
	}
	return ""
}

// ModelRateLimitRPM 返回模型级 RPM 上限（0=未配置/不限），供网关请求前限流。
func (r *Registry) ModelRateLimitRPM(alias string) int {
	if r == nil {
		return 0
	}
	m, ok := r.models[alias]
	if !ok || m.RateLimitRPM < 0 {
		return 0
	}
	return m.RateLimitRPM
}

// HasModel 是否在模型目录中配置
func (r *Registry) HasModel(alias string) bool {
	_, ok := r.models[alias]
	return ok
}
