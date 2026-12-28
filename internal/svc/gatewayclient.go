package svc

import (
	"context"
	"net/http"

	"base/internal/ports"
	"base/internal/provider"
	"base/internal/types"
)

// GatewayClient 是 logic/handler 层消费推理网关能力的窄接口（消费者侧依赖倒置）。
// 仅暴露平台侧实际使用的方法，隐藏网关内部实现（限流/熔断/缓存/配额等细节）。
type GatewayClient interface {
	AuthenticateRequest(r *http.Request) (ports.Identity, int, string)
	ChatCompletionsHandler() http.HandlerFunc
	CompletionsHandler() http.HandlerFunc
	EmbeddingsHandler() http.HandlerFunc
	ModelsHandler() http.HandlerFunc
	TritonHealthHandler() http.HandlerFunc
	TritonModelsHandler() http.HandlerFunc
	TritonModelConfigHandler() http.HandlerFunc
	TritonInferHandler() http.HandlerFunc
	PlaygroundCall(ctx context.Context, req types.PlaygroundReq) (*types.PlaygroundResp, error)
	PlaygroundStream(ctx context.Context, req types.PlaygroundReq, w http.ResponseWriter) error
	PlaygroundCallWithIdentity(ctx context.Context, ident ports.Identity, clientIP string, req types.PlaygroundReq) (*types.PlaygroundResp, error)
	ProviderCatalog() []provider.ProviderInfo
	ModelCatalog() []provider.ModelInfo
	InvalidateAPIKeyCache()
	InvalidateServiceCache(modelName string)
	CanaryWindowStats(model, provider string) (requests, errors int, errRate, avgLatencyMs float64)
	Evaluate(ctx context.Context, modelName string, samples []ports.EvalSample, maxTokens int, temperature float64) (*ports.EvalSummary, error)
	Stats() ports.GatewayStats
}
