// Package handler 是 go-zero 的 handler 层：薄壳，只做参数绑定 + 调 logic + 统一错误处理。
// 签名遵循 go-zero 标准：func(svcCtx *svc.ServiceContext) http.HandlerFunc
//
// 本包职责：
//   - 资源 handler：taskhandler.go（每个资源一个文件）
//   - 路由注册：routes.go（RoleTable + RegisterRoutes，与 handler 同包）
package handler

import (
	"context"
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp" // /metrics 端点处理函数
	"github.com/zeromicro/go-zero/rest"                       // rest.Route / rest.WithMiddleware / rest.ToMiddleware
	otelhttp "go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"base/internal/auth"      // JWT + RBAC 中间件
	"base/internal/constants" // APIPrefix 等集中常量
	"base/internal/logic"     // 审计/业务逻辑
	"base/internal/metrics"   // Prometheus 指标中间件
	"base/internal/ratelimit" // API 限流中间件（对标 AWS Batch TPS）
	"base/internal/routing"   // 微服务路由归属（BFF/领域服务）
	"base/internal/svc"       // 依赖容器
	"base/internal/swagger"   // OpenAPI 文档 + Swagger UI（免鉴权）
)

// maxRequestBodyBytes 全局请求体上限（8MB）：覆盖所有走 httpx.Parse 的业务 handler。
const maxRequestBodyBytes = 8 << 20

// RoleTable 是路由 pattern → 所需角色列表（auth 中间件查这张表做 RBAC）。
// admin 角色在中间件内特殊放行，无需列出。
// key 格式："METHOD path"（如 "POST /api/v1/tasks"），
// path 参数用 go-zero 语法 :id（不是 Go 1.22 的 {id}）。
var RoleTable = auth.RoleTable{
	"POST /api/v1/tasks":            {"submit"},
	"GET /api/v1/tasks":             {"viewer"},
	"GET /api/v1/tasks/:id":         {"viewer"},
	"POST /api/v1/tasks/:id/cancel": {"submit"},
	"GET /api/v1/tasks/:id/logs":    {"viewer"}, // 第一梯队-5：日志流
	"GET /api/v1/stats":             {"viewer"},
	"GET /api/v1/form-options":      {"viewer"},
	// 第一梯队-1：Cron 定时任务
	"POST /api/v1/cron":       {"submit"},
	"GET /api/v1/cron":        {"viewer"},
	"GET /api/v1/cron/:id":    {"viewer"},
	"DELETE /api/v1/cron/:id": {"admin"},
	// 第一梯队-2：任务模板
	"POST /api/v1/templates":       {"submit"},
	"GET /api/v1/templates":        {"viewer"},
	"GET /api/v1/templates/:id":    {"viewer"},
	"DELETE /api/v1/templates/:id": {"admin"},
	// 第三梯队-15：审计日志
	"GET /api/v1/audit": {"admin"},
	// 第三梯队-14：DAG 可视化
	"GET /api/v1/tasks/:id/dag": {"viewer"},
	// 第三梯队-11：多集群
	"POST /api/v1/clusters":            {"admin"},
	"GET /api/v1/clusters":             {"viewer"},
	"DELETE /api/v1/clusters/:id":      {"admin"},
	"GET /api/v1/cluster/gpu-capacity": {"viewer"},
	"GET /api/v1/cluster/nodes":        {"admin"},
	// ---- 阶段 B：训练任务 ----
	"POST /api/v1/training-jobs":            {"submit"},
	"POST /api/v1/training-jobs/clone":      {"submit"},
	"GET /api/v1/training-jobs":             {"viewer"},
	"GET /api/v1/training-jobs/:id":         {"viewer"},
	"POST /api/v1/training-jobs/:id/cancel": {"submit"},
	"POST /api/v1/training-jobs/:id/retry":  {"submit"},
	"GET /api/v1/training-jobs/:id/logs":    {"viewer"},
	// ---- 阶段 B：MLflow 实验追踪 + 模型注册 ----
	"GET /api/v1/experiments":             {"viewer"},
	"GET /api/v1/experiments/:id/runs":    {"viewer"},
	"GET /api/v1/experiments/:id/compare": {"viewer"},
	"GET /api/v1/runs/:runId":             {"viewer"},
	"POST /api/v1/models/register":        {"submit"},
	"GET /api/v1/models":                  {"viewer"},
	"GET /api/v1/models/:name/versions":   {"viewer"},
	// ---- F7：模型版本对比 ----
	"GET /api/v1/models/:name/versions/compare":         {"viewer"},
	"POST /api/v1/models/:name/versions/:version/stage": {"admin"},
	// ---- 阶段 B4：训练流水线（数据准备 → 训练 → 评估 → 注册）----
	"POST /api/v1/pipelines":           {"submit"},
	"GET /api/v1/pipelines":            {"viewer"},
	"GET /api/v1/pipelines/:id":        {"viewer"},
	"POST /api/v1/pipelines/:id/retry": {"submit"},
	// ---- 阶段 C：Mini Inference Platform ----
	"POST /api/v1/inference-services":           {"submit"},
	"GET /api/v1/inference-services":            {"viewer"},
	"GET /api/v1/inference-services/:id":        {"viewer"},
	"PUT /api/v1/inference-services/:id":        {"submit"},
	"DELETE /api/v1/inference-services/:id":     {"admin"},
	"POST /api/v1/inference-services/:id/scale": {"submit"},
	"GET /api/v1/inference/stats":               {"viewer"},
	"GET /api/v1/inference/requests":            {"viewer"},
	// ---- 阶段 C 优化：网关治理（多厂商目录 / API Key / 成本台账 / 评测 / 血缘）----
	"GET /api/v1/llm/providers":                  {"viewer"},
	"GET /api/v1/llm/models":                     {"viewer"},
	"POST /api/v1/inference/api-keys":            {"submit"},
	"GET /api/v1/inference/api-keys":             {"viewer"},
	"DELETE /api/v1/inference/api-keys/:id":      {"admin"},
	"POST /api/v1/inference/api-keys/:id/rotate": {"submit"},
	"GET /api/v1/inference/usage":                {"viewer"},
	"GET /api/v1/inference/usage/summary":        {"viewer"},
	"GET /api/v1/inference/canary/stats":         {"viewer"},
	"POST /api/v1/inference/evaluations":         {"submit"},
	"GET /api/v1/inference/evaluations":          {"viewer"},
	"GET /api/v1/inference/evaluations/:id":      {"viewer"},
	"GET /api/v1/inference-services/:id/lineage": {"viewer"},
	// ---- F1：推理 Playground（在线试模型）----
	"POST /api/v1/inference/playground":        {"submit"},
	"POST /api/v1/inference/playground/stream": {"submit"},
	// ---- F2：Quick Start 向导 ----
	"GET /api/v1/quickstart": {"viewer"},
	// ---- F3：实时进度流（结构化 SSE）----
	"GET /api/v1/tasks/:id/progress": {"viewer"},
	// ---- F4：模板画廊 ----
	"GET /api/v1/templates/gallery": {"viewer"},
	// ---- F6：训练成本预估器 ----
	"GET /api/v1/training/cost-estimate": {"viewer"},
	// ---- F9：自定义仪表盘 ----
	"POST /api/v1/dashboards": {"submit"},
	"GET /api/v1/dashboards":  {"viewer"},
	// ---- F11：Webhook 模板库 ----
	"GET /api/v1/webhook-templates":  {"viewer"},
	"POST /api/v1/webhook-templates": {"submit"},
	// ---- F12：收藏与快捷访问 ----
	"POST /api/v1/favorites":                             {"submit"},
	"GET /api/v1/favorites":                              {"viewer"},
	"DELETE /api/v1/favorites/:id":                       {"submit"},
	"POST /api/v1/inference-services/:id/release":        {"submit"},
	"POST /api/v1/inference-services/:id/rollback":       {"submit"},
	"POST /api/v1/models/:name/versions/:version/deploy": {"submit"},
	// ---- 多租户命名空间隔离 ----
	"POST /api/v1/projects":                         {"admin"},
	"GET /api/v1/projects":                          {"viewer"},
	"GET /api/v1/projects/:id":                      {"viewer"},
	"PUT /api/v1/projects/:id":                      {"admin"},
	"DELETE /api/v1/projects/:id":                   {"admin"},
	"GET /api/v1/projects/:id/members":              {"viewer"},
	"POST /api/v1/projects/:id/members":             {"admin"},
	"DELETE /api/v1/projects/:id/members/:username": {"admin"},
	// ---- M1：模型版本管理（消融实验/变量控制）----
	"POST /api/v1/model-versions":                {"submit"},
	"GET /api/v1/model-versions":                 {"viewer"},
	"GET /api/v1/model-versions/compare":         {"viewer"},
	"GET /api/v1/model-versions/ablation-groups": {"viewer"},
	"POST /api/v1/model-versions/:id/archive":    {"submit"},
	"GET /api/v1/model-versions/:id":             {"viewer"},
	"DELETE /api/v1/model-versions/:id":          {"submit"},
	// ---- M2：实验数据全链路关联 ----
	"POST /api/v1/experiment-data":            {"submit"},
	"GET /api/v1/experiment-data":             {"viewer"},
	"GET /api/v1/experiment-data/by-model":    {"viewer"},
	"GET /api/v1/experiment-data/:id/lineage": {"viewer"},
	"GET /api/v1/experiment-data/:id":         {"viewer"},
	// ---- M3：导出工具集 ----
	"POST /api/v1/exports":             {"submit"},
	"GET /api/v1/exports":              {"viewer"},
	"GET /api/v1/exports/:id":          {"viewer"},
	"GET /api/v1/exports/:id/download": {"viewer"},
	// ---- 数据集管理（注册 / 上传版本 / 版本快照 / 预览）----
	"POST /api/v1/datasets":                              {"submit"},
	"GET /api/v1/datasets":                               {"viewer"},
	"GET /api/v1/datasets/:id":                           {"viewer"},
	"DELETE /api/v1/datasets/:id":                        {"admin"},
	"POST /api/v1/datasets/:id/versions":                 {"submit"},
	"GET /api/v1/datasets/:id/versions":                  {"viewer"},
	"GET /api/v1/datasets/:id/versions/:version":         {"viewer"},
	"GET /api/v1/datasets/:id/versions/:version/preview": {"viewer"},
	// ---- IDE：工作空间 ----
	"POST /api/v1/workspaces":       {"submit"},
	"GET /api/v1/workspaces":        {"viewer"},
	"GET /api/v1/workspaces/:id":    {"viewer"},
	"PUT /api/v1/workspaces/:id":    {"submit"},
	"DELETE /api/v1/workspaces/:id": {"submit"},
	// ---- IDE：仓库 ----
	"POST /api/v1/workspaces/:id/repos": {"submit"},
	"GET /api/v1/workspaces/:id/repos":  {"viewer"},
	"GET /api/v1/repos/:id":             {"viewer"},
	"PUT /api/v1/repos/:id":             {"submit"},
	"DELETE /api/v1/repos/:id":          {"submit"},
	// ---- IDE：文件 ----
	"PUT /api/v1/repos/:id/files/:path":    {"submit"},
	"GET /api/v1/repos/:id/files/:path":    {"viewer"},
	"GET /api/v1/repos/:id/files":          {"viewer"},
	"DELETE /api/v1/repos/:id/files/:path": {"submit"},
	"GET /api/v1/repos/:id/file":           {"viewer"},
	"PUT /api/v1/repos/:id/file":           {"submit"},
	"DELETE /api/v1/repos/:id/file":        {"submit"},
	"POST /api/v1/repos/:id/fs/mkdir":      {"submit"},
	"POST /api/v1/repos/:id/fs/move":       {"submit"},
	// ---- IDE：版本控制 ----
	"POST /api/v1/repos/:id/commits":                {"submit"},
	"GET /api/v1/repos/:id/commits":                 {"viewer"},
	"GET /api/v1/repos/:id/commits/:hash":           {"viewer"},
	"GET /api/v1/repos/:id/commits/:hash/diff":      {"viewer"},
	"POST /api/v1/repos/:id/commits/:hash/rollback": {"submit"},
	// ---- IDE：实验运行 ----
	"POST /api/v1/repos/:id/experiment-runs":               {"submit"},
	"GET /api/v1/repos/:id/experiment-runs":                {"viewer"},
	"GET /api/v1/repos/:id/experiment-runs/:runId":         {"viewer"},
	"POST /api/v1/repos/:id/experiment-runs/:runId/cancel": {"submit"},
	// ---- IDE：AI 辅助 ----
	"POST /api/v1/ai/assist":                    {"submit"},
	"GET /api/v1/ai/assist/config":              {"viewer"},
	"GET /api/v1/ai/conversations":              {"viewer"},
	"GET /api/v1/ai/conversations/:id/messages": {"viewer"},
	"PUT /api/v1/ai/conversations/:id":          {"submit"},
	"DELETE /api/v1/ai/conversations/:id":       {"submit"},
	"GET /api/v1/ai/providers":                  {"viewer"},
	"POST /api/v1/ai/providers":                 {"submit"},
	"PUT /api/v1/ai/providers/:id":              {"submit"},
	"DELETE /api/v1/ai/providers/:id":           {"submit"},
	// ---- 鉴权扩展：当前用户 / 用户管理 / 角色与权限 ----
	"GET /api/v1/auth/me":         {"viewer"},
	"GET /api/v1/users":           {"admin"},
	"POST /api/v1/users":          {"admin"},
	"PUT /api/v1/users/:id":       {"admin"},
	"DELETE /api/v1/users/:id":    {"admin"},
	"PUT /api/v1/users/:id/roles": {"admin"},
	"GET /api/v1/roles":           {"viewer"},
	"GET /api/v1/permissions":     {"admin"},
	"POST /api/v1/roles":          {"admin"},
	"PUT /api/v1/roles/:name":     {"admin"},
	"DELETE /api/v1/roles/:name":  {"admin"},
}

// RegisterRoutes 注册全部路由到 go-zero rest.Server（兼容单进程 all-in-one 模式）。
// 中间件包裹顺序：ratelimit → auth（签名校验 + RBAC）→ metrics（指标打点）→ handler。
// /metrics 按 observability.metricsToken 保护（生产未配置 token 时 fail-closed）；Swagger/OpenAPI 文档按环境开关。
func RegisterRoutes(server *rest.Server, svcCtx *svc.ServiceContext, authSvc *auth.Service, limiter *ratelimit.Limiter) {
	RegisterRoutesForRole(server, svcCtx, authSvc, limiter, routing.RoleAll)
}

// RegisterRoutesForRole 按服务角色注册路由：
//   - all：全部路由（单进程兼容模式）；
//   - identity/task/training/modelasset/inference/ide/governance：仅注册归属本服务域的业务路由；
//   - gateway：仅注册 OpenAI/Triton 推理数据面路由；
//   - 所有角色均暴露 /healthz、/readyz、/metrics。
func RegisterRoutesForRole(server *rest.Server, svcCtx *svc.ServiceContext, authSvc *auth.Service, limiter *ratelimit.Limiter, role string) {
	if role == "" {
		role = routing.RoleAll
	}
	// 全局安全响应头 + panic 兜底：go-zero engine 在 bindRoutes 时统一套用到所有已注册路由。
	server.Use(securityHeadersMiddleware)
	server.Use(recoveryMiddleware)

	obsCfg := svcCtx.Config.Observability
	production := svcCtx.Config.IsProduction()
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/metrics",
		Handler: MetricsAccessHandler(obsCfg, production, promhttp.Handler()).ServeHTTP,
	})

	// OpenAPI / Swagger UI 默认开发环境开放、生产关闭；可用 observability.docsEnabled 显式覆盖。
	if docsEnabled(obsCfg, production) && (role == routing.RoleAll || role == routing.RoleBFF) {
		server.AddRoute(rest.Route{
			Method:  http.MethodGet,
			Path:    constants.APIPrefix + "/openapi.json",
			Handler: swagger.JSONHandler(swagger.Catalog),
		})
		server.AddRoute(rest.Route{
			Method: http.MethodGet,
			Path:   "/swagger/",
			Handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Write(swagger.UIHTML())
			},
		})
	}

	// ---- 登录/注册/找回密码：免鉴权（本身不能要求已有 token；仅 identity/all 角色注册）----
	if role == routing.RoleAll || role == routing.RoleIdentity {
		server.AddRoute(rest.Route{
			Method:  http.MethodPost,
			Path:    constants.APIPrefix + "/auth/login",
			Handler: rateLimitAuth("login-ip", 30, time.Minute, LoginHandler(svcCtx, authSvc)),
		})
		server.AddRoute(rest.Route{
			Method:  http.MethodPost,
			Path:    constants.APIPrefix + "/auth/register",
			Handler: rateLimitAuth("register-ip", 10, time.Minute, RegisterHandler(svcCtx)),
		})
		server.AddRoute(rest.Route{
			Method:  http.MethodPost,
			Path:    constants.APIPrefix + "/auth/forgot-password",
			Handler: rateLimitAuth("forgot-ip", 10, time.Minute, ForgotHandler(svcCtx)),
		})
		server.AddRoute(rest.Route{
			Method:  http.MethodPost,
			Path:    constants.APIPrefix + "/auth/reset-password",
			Handler: rateLimitAuth("reset-ip", 20, time.Minute, ResetHandler(svcCtx)),
		})
	}

	// ---- 存活/就绪探针（免鉴权，K8s probe / 负载均衡健康检查）----
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/healthz",
		Handler: HealthzHandler(svcCtx),
	})
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/readyz",
		Handler: ReadyzHandler(svcCtx),
	})

	// ---- 内部接口：宿主机 GPU 采集器上报（独立 Bearer 内部令牌；仅 task/all 角色注册）----
	if role == routing.RoleAll || role == routing.RoleTask {
		server.AddRoute(rest.Route{
			Method:  http.MethodPost,
			Path:    "/internal/gpu-report",
			Handler: InternalGPUReportHandler(svcCtx),
		})
	}

	// ---- 阶段 C：OpenAI 兼容推理网关（独立 API Key 鉴权，不使用平台 JWT；仅 gateway/all 角色注册）----
	if svcCtx.Gateway != nil && (role == routing.RoleAll || role == routing.RoleGateway) {
		server.AddRoute(rest.Route{
			Method:  http.MethodPost,
			Path:    "/v1/chat/completions",
			Handler: svcCtx.Gateway.ChatCompletionsHandler(),
		})
		// vLLM OpenAI 兼容的文本补全入口（与 /v1/chat/completions 共享鉴权/配额/熔断）。
		server.AddRoute(rest.Route{
			Method:  http.MethodPost,
			Path:    "/v1/completions",
			Handler: svcCtx.Gateway.CompletionsHandler(),
		})
		// OpenAI 兼容 Embeddings 入口：与 chat/completions 共享鉴权/Scope/配额/熔断/成本统计。
		server.AddRoute(rest.Route{
			Method:  http.MethodPost,
			Path:    "/v1/embeddings",
			Handler: svcCtx.Gateway.EmbeddingsHandler(),
		})
		server.AddRoute(rest.Route{
			Method:  http.MethodGet,
			Path:    "/v1/models",
			Handler: svcCtx.Gateway.ModelsHandler(),
		})
		// NVIDIA Triton / KServe v2 协议入口：健康探针免鉴权，模型查询与推理复用 API Key 鉴权。
		server.AddRoute(rest.Route{
			Method:  http.MethodGet,
			Path:    "/v2/health/live",
			Handler: svcCtx.Gateway.TritonHealthHandler(),
		})
		server.AddRoute(rest.Route{
			Method:  http.MethodGet,
			Path:    "/v2/health/ready",
			Handler: svcCtx.Gateway.TritonHealthHandler(),
		})
		server.AddRoute(rest.Route{
			Method:  http.MethodGet,
			Path:    "/v2/models",
			Handler: svcCtx.Gateway.TritonModelsHandler(),
		})
		server.AddRoute(rest.Route{
			Method:  http.MethodGet,
			Path:    "/v2/models/:model/config",
			Handler: svcCtx.Gateway.TritonModelConfigHandler(),
		})
		server.AddRoute(rest.Route{
			Method:  http.MethodPost,
			Path:    "/v2/models/:model/infer",
			Handler: svcCtx.Gateway.TritonInferHandler(),
		})
		server.AddRoute(rest.Route{
			Method:  http.MethodPost,
			Path:    "/v2/models/:model/versions/:version/infer",
			Handler: svcCtx.Gateway.TritonInferHandler(),
		})
		// ---- F5：批量推理 API ----
		server.AddRoute(rest.Route{
			Method:  http.MethodPost,
			Path:    "/v1/chat/completions/batch",
			Handler: BatchInferenceHandler(svcCtx),
		})
		server.AddRoute(rest.Route{
			Method:  http.MethodGet,
			Path:    "/v1/batch/:id",
			Handler: BatchStatusHandler(svcCtx),
		})
	}

	// ---- 业务路由：ratelimit → auth → metrics → handler ----
	// 路径设计：全部挂在 /api/v1 前缀下，按资源划分：
	//   /api/v1/tasks        任务（核心资源：提交/查询/取消/日志/DAG）
	//   /api/v1/cron         Cron 定时任务（到点自动创建任务）
	//   /api/v1/templates    任务模板（可复用的任务 spec 预设）
	//   /api/v1/audit        审计日志（谁对什么资源做了什么操作）
	//   /api/v1/clusters     多集群注册（K8s Federation 入口）
	allRoutes := businessRoutes(svcCtx, authSvc)
	routes := make([]rest.Route, 0, len(allRoutes))
	for _, r := range allRoutes {
		if routing.OwnsRoute(role, r.Method, r.Path) {
			routes = append(routes, r)
		}
	}

	// ratelimit 中间件：按路由配置 TPS 上限（对标 AWS Batch 50 TPS）
	if limiter != nil && svcCtx.Config.RateLimit.Rules != "" {
		routes = rest.WithMiddleware(rest.ToMiddleware(func(next http.Handler) http.Handler {
			return limiter.Middleware(next, svcCtx.Config.RateLimit.Rules)
		}), routes...)
	}
	// auth：per-route 鉴权中间件。每条路由按 RoleTable 查自己的角色列表构造，
	// 彻底消除"按具体 URL 反查 pattern"的脆弱匹配（参数化路由永不命中旧实现）。
	// 未在 RoleTable 中的业务路由：fail-closed（拒绝），防新增路由漏配角色被放行。
	// 读操作审计中间件：GET 请求记录 actor + resource + timestamp（合规场景）。
	// 必须包在 auth 之内执行——auth 先把 claims 写入 context，audit 才能读到真实 actor，
	// 否则 actor 恒为 "anonymous"（此前 audit 在外层，auth.FromContext 必为 nil）。
	auditMW := func(next http.Handler) http.HandlerFunc {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				actor := "anonymous"
				if claims := auth.FromContext(r.Context()); claims != nil && claims.Subject != "" {
					actor = claims.Subject
				}
				resource := metrics.RoutePattern(r.Context())
				if resource == "" {
					resource = r.URL.Path
				}
				ip := auditClientIP(r)
				// 异步写入审计日志：避免读请求每跳同步写库拖慢响应；独立超时上下文，
				// 不随请求取消而丢失；panic 兜底防止拖垮进程。
				go func() {
					defer func() {
						if rec := recover(); rec != nil {
							log.Printf("audit log panic: %v", rec)
						}
					}()
					ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
					defer cancel()
					if logErr := logic.NewAuditLogic(ctx, svcCtx).RecordRead(actor, resource, ip); logErr != nil {
						log.Printf("audit log write failed: %v", logErr)
					}
				}()
			}
			next.ServeHTTP(w, r)
		})
	}
	for i := range routes {
		key := routes[i].Method + " " + routes[i].Path
		roles := RoleTable[key]
		if roles == nil {
			roles = []string{} // 未配置角色 = 拒绝（fail-closed）
		}
		// 动态权限码（RoutePermissions）：命中任一权限即放行；未注入权限解析器时回退静态角色表。
		perms := auth.RoutePermission(key)
		// 内层：audit（读已认证 actor）→ 外层：auth 鉴权 + RBAC
		routes[i].Handler = authSvc.AuthMiddlewareWithPermission(perms, roles)(auditMW(routes[i].Handler))
	}
	// metrics.Middleware 按路由单独包裹（而非全局 WithMiddleware）：每个 handler 外层先注入
	// 路由 pattern 到上下文，指标与审计才能使用归一化标签（如 /api/v1/tasks/:id），
	// 避免原始 URL 中任务 ID 等高基数值进入 Prometheus label。
	for i := range routes {
		pattern := routes[i].Path
		h := metrics.Middleware(routes[i].Handler)
		routes[i].Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// 统一请求体上限：防止 httpx.Parse 路径无界读取 JSON/YAML 造成内存耗尽；
			// 各 handler 内若有更严格限制（如批量推理 2MB）会在内层再次收紧。
			if r.Body != nil {
				r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
			}
			h.ServeHTTP(w, r.WithContext(metrics.WithRoutePattern(r.Context(), pattern)))
		})
	}

	// OTel 追踪中间件：每个请求创建 span（trace_id 贯穿网关 → 上游 provider）
	routes = rest.WithMiddleware(rest.ToMiddleware(func(next http.Handler) http.Handler {
		return otelhttp.NewHandler(next, "mini-compute-platform")
	}), routes...)

	for _, r := range routes {
		if r.Method == http.MethodPost && r.Path == constants.APIPrefix+"/inference/playground/stream" {
			// SSE 路由：交由 go-zero 清理写超时并注入 event-stream 响应头；超时中间件按 Accept 头跳过。
			server.AddRoutes([]rest.Route{r}, rest.WithSSE())
			continue
		}
		server.AddRoute(r)
	}
}

// auditClientIP 提取并严格校验审计用客户端 IP：XFF 取首段并 ParseIP 校验，
// 非法值回退 RemoteAddr；无法解析时返回空串（拒绝把任意头内容写入审计表）。
func auditClientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		first := strings.TrimSpace(strings.Split(xff, ",")[0])
		if ip := net.ParseIP(first); ip != nil {
			return ip.String()
		}
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		if ip := net.ParseIP(host); ip != nil {
			return ip.String()
		}
	}
	if ip := net.ParseIP(r.RemoteAddr); ip != nil {
		return ip.String()
	}
	return ""
}
