// Package handler 是 go-zero 的 handler 层：薄壳，只做参数绑定 + 调 logic + 统一错误处理。
// 签名遵循 go-zero 标准：func(svcCtx *svc.ServiceContext) http.HandlerFunc
//
// 本包职责：
//   - 资源 handler：taskhandler.go（每个资源一个文件）
//   - 路由注册：routes.go（RoleTable + RegisterRoutes，与 handler 同包）
package handler

import (
	"log"
	"net/http"

	"github.com/prometheus/client_golang/prometheus/promhttp" // /metrics 端点处理函数
	"github.com/zeromicro/go-zero/rest"                       // rest.Route / rest.WithMiddleware / rest.ToMiddleware
	otelhttp "go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"base/internal/auth"      // JWT + RBAC 中间件
	"base/internal/constants" // APIPrefix 等集中常量
	"base/internal/metrics"   // Prometheus 指标中间件
	"base/internal/ratelimit" // API 限流中间件（对标 AWS Batch TPS）
	"base/internal/svc"       // 依赖容器
	"base/internal/swagger"   // OpenAPI 文档 + Swagger UI（免鉴权）
)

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
	"POST /api/v1/clusters":       {"admin"},
	"GET /api/v1/clusters":        {"viewer"},
	"DELETE /api/v1/clusters/:id": {"admin"},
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
	"GET /api/v1/inference/usage":                {"viewer"},
	"GET /api/v1/inference/usage/summary":        {"viewer"},
	"GET /api/v1/inference/canary/stats":         {"viewer"},
	"POST /api/v1/inference/evaluations":         {"submit"},
	"GET /api/v1/inference/evaluations":          {"viewer"},
	"GET /api/v1/inference/evaluations/:id":      {"viewer"},
	"GET /api/v1/inference-services/:id/lineage": {"viewer"},
	// ---- F1：推理 Playground（在线试模型）----
	"POST /api/v1/inference/playground": {"submit"},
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
	"POST /api/v1/projects":       {"admin"},
	"GET /api/v1/projects":        {"viewer"},
	"GET /api/v1/projects/:id":    {"viewer"},
	"PUT /api/v1/projects/:id":    {"admin"},
	"DELETE /api/v1/projects/:id": {"admin"},
	// ---- M1：模型版本管理（消融实验/变量控制）----
	"POST /api/v1/model-versions":        {"submit"},
	"GET /api/v1/model-versions":         {"viewer"},
	"GET /api/v1/model-versions/compare": {"viewer"},
	"GET /api/v1/model-versions/:id":     {"viewer"},
	// ---- M2：实验数据全链路关联 ----
	"POST /api/v1/experiment-data":         {"submit"},
	"GET /api/v1/experiment-data":          {"viewer"},
	"GET /api/v1/experiment-data/by-model": {"viewer"},
	"GET /api/v1/experiment-data/:id":      {"viewer"},
	// ---- M3：导出工具集 ----
	"POST /api/v1/exports":    {"submit"},
	"GET /api/v1/exports":     {"viewer"},
	"GET /api/v1/exports/:id": {"viewer"},
	// ---- IDE：工作空间 ----
	"POST /api/v1/workspaces":       {"submit"},
	"GET /api/v1/workspaces":        {"viewer"},
	"GET /api/v1/workspaces/:id":    {"viewer"},
	"DELETE /api/v1/workspaces/:id": {"admin"},
	// ---- IDE：仓库 ----
	"POST /api/v1/workspaces/:id/repos": {"submit"},
	"GET /api/v1/workspaces/:id/repos":  {"viewer"},
	"GET /api/v1/repos/:id":             {"viewer"},
	"DELETE /api/v1/repos/:id":          {"admin"},
	// ---- IDE：文件 ----
	"PUT /api/v1/repos/:id/files/:path":    {"submit"},
	"GET /api/v1/repos/:id/files/:path":    {"viewer"},
	"GET /api/v1/repos/:id/files":          {"viewer"},
	"DELETE /api/v1/repos/:id/files/:path": {"submit"},
	// ---- IDE：版本控制 ----
	"POST /api/v1/repos/:id/commits":           {"submit"},
	"GET /api/v1/repos/:id/commits":            {"viewer"},
	"GET /api/v1/repos/:id/commits/:hash/diff": {"viewer"},
	// ---- IDE：实验运行 ----
	"POST /api/v1/repos/:id/experiment-runs": {"submit"},
	"GET /api/v1/repos/:id/experiment-runs":  {"viewer"},
	// ---- IDE：AI 辅助 ----
	"POST /api/v1/ai/assist": {"submit"},
	// ---- 鉴权扩展：当前用户 / 用户管理 / 角色 ----
	"GET /api/v1/auth/me":         {"viewer"},
	"GET /api/v1/users":           {"admin"},
	"POST /api/v1/users":          {"admin"},
	"PUT /api/v1/users/:id/roles": {"admin"},
	"GET /api/v1/roles":           {"viewer"},
}

// RegisterRoutes 注册全部路由到 go-zero rest.Server。
// 中间件包裹顺序：ratelimit → auth（签名校验 + RBAC）→ metrics（指标打点）→ handler。
// /metrics 单独注册免鉴权（Prometheus 抓取端点）。
func RegisterRoutes(server *rest.Server, svcCtx *svc.ServiceContext, authSvc *auth.Service, limiter *ratelimit.Limiter) {
	// ---- /metrics：promhttp.Handler()，免鉴权，单独注册 ----
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    "/metrics",
		Handler: promhttp.Handler().ServeHTTP,
	})

	// ---- OpenAPI 文档（免鉴权）：/api/v1/openapi.json 供客户端代码生成 / 文档工具消费 ----
	server.AddRoute(rest.Route{
		Method:  http.MethodGet,
		Path:    constants.APIPrefix + "/openapi.json",
		Handler: swagger.JSONHandler(swagger.Catalog),
	})
	// ---- Swagger UI（免鉴权）：浏览器访问 /swagger 直接浏览交互式 API 文档 ----
	server.AddRoute(rest.Route{
		Method: http.MethodGet,
		Path:   "/swagger/",
		Handler: func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write(swagger.UIHTML())
		},
	})

	// ---- 登录/注册/找回密码：免鉴权（本身不能要求已有 token）----
	server.AddRoute(rest.Route{
		Method:  http.MethodPost,
		Path:    constants.APIPrefix + "/auth/login",
		Handler: LoginHandler(svcCtx, authSvc),
	})
	server.AddRoute(rest.Route{
		Method:  http.MethodPost,
		Path:    constants.APIPrefix + "/auth/register",
		Handler: RegisterHandler(svcCtx),
	})
	server.AddRoute(rest.Route{
		Method:  http.MethodPost,
		Path:    constants.APIPrefix + "/auth/forgot-password",
		Handler: ForgotHandler(svcCtx),
	})
	server.AddRoute(rest.Route{
		Method:  http.MethodPost,
		Path:    constants.APIPrefix + "/auth/reset-password",
		Handler: ResetHandler(svcCtx),
	})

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

	// ---- 阶段 C：OpenAI 兼容推理网关（独立 API Key 鉴权，不使用平台 JWT）----
	if svcCtx.Gateway != nil {
		server.AddRoute(rest.Route{
			Method:  http.MethodPost,
			Path:    "/v1/chat/completions",
			Handler: svcCtx.Gateway.ChatCompletionsHandler(),
		})
		server.AddRoute(rest.Route{
			Method:  http.MethodGet,
			Path:    "/v1/models",
			Handler: svcCtx.Gateway.ModelsHandler(),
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
	routes := []rest.Route{
		// ---- 任务（核心资源，对标 AWS Batch Job）----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/tasks", Handler: TaskSubmitHandler(svcCtx)},
		// 幂等提交任务：body 带镜像/命令/依赖等，id 由客户端生成（重复提交返回同一任务）
		{Method: http.MethodGet, Path: constants.APIPrefix + "/tasks", Handler: TaskListHandler(svcCtx)},
		// 分页列表：query 参数 phase(按状态过滤)/limit/offset/labels(按标签过滤)
		{Method: http.MethodGet, Path: constants.APIPrefix + "/tasks/:id", Handler: TaskGetHandler(svcCtx)},
		// 查单任务详情：:id 从路径提取，返回状态机当前 phase + spec 快照
		{Method: http.MethodPost, Path: constants.APIPrefix + "/tasks/:id/cancel", Handler: TaskCancelHandler(svcCtx)},
		// 幂等取消任务：已终态的任务重复取消无副作用（返回当前状态）
		{Method: http.MethodGet, Path: constants.APIPrefix + "/tasks/:id/logs", Handler: TaskLogsHandler(svcCtx)}, // 第一梯队-5：SSE 流式查看 Pod 日志
		{Method: http.MethodGet, Path: constants.APIPrefix + "/stats", Handler: StatsHandler(svcCtx)},
		// 平台统计：各 phase 任务计数 + 各并发分组 running 数（监控面板数据源）
		// ---- Cron 定时任务（第一梯队-1，对标 Argo CronWorkflows）----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/cron", Handler: CronCreateHandler(svcCtx)},
		// 创建定时任务：表达式如 "0 2 * * *"（每天凌晨 2 点触发创建新任务）
		{Method: http.MethodGet, Path: constants.APIPrefix + "/cron", Handler: CronListHandler(svcCtx)},
		// 列出全部定时任务
		{Method: http.MethodGet, Path: constants.APIPrefix + "/cron/:id", Handler: CronGetHandler(svcCtx)},
		// 查单个定时任务详情（含上次触发时间 lastRunAt）
		{Method: http.MethodDelete, Path: constants.APIPrefix + "/cron/:id", Handler: CronDeleteHandler(svcCtx)},
		// 删除定时任务（admin 专属：删除 = 停止未来所有触发）
		// ---- 任务模板（第一梯队-2，对标 Argo WorkflowTemplate）----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/templates", Handler: TemplateCreateHandler(svcCtx)},
		// 创建模板：预定义镜像/命令/超时等，提交任务时引用避免重复填写
		{Method: http.MethodGet, Path: constants.APIPrefix + "/templates", Handler: TemplateListHandler(svcCtx)},
		// 列出全部模板
		{Method: http.MethodGet, Path: constants.APIPrefix + "/templates/:id", Handler: TemplateGetHandler(svcCtx)},
		// 查模板详情
		{Method: http.MethodDelete, Path: constants.APIPrefix + "/templates/:id", Handler: TemplateDeleteHandler(svcCtx)},
		// 删除模板（admin 专属）
		// ---- 审计日志（第三梯队-15，对标 CloudTrail）----
		{Method: http.MethodGet, Path: constants.APIPrefix + "/audit", Handler: AuditListHandler(svcCtx)},
		// 查询审计日志：query 参数 resource/resourceId/limit，按操作时间倒序
		// ---- DAG 可视化（第三梯队-14，对标 Argo DAG）----
		{Method: http.MethodGet, Path: constants.APIPrefix + "/tasks/:id/dag", Handler: DAGHandler(svcCtx)},
		// 查任务依赖 DAG 图：从该任务出发 BFS 遍历所有下游，返回 nodes + edges
		// ---- 多集群（第三梯队-11，对标 K8s Federation）----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/clusters", Handler: ClusterCreateHandler(svcCtx)},
		// 注册集群：登记目标 K8s 集群的 namespace/endpoint（admin 专属）
		{Method: http.MethodGet, Path: constants.APIPrefix + "/clusters", Handler: ClusterListHandler(svcCtx)},
		// 列出已注册集群
		{Method: http.MethodDelete, Path: constants.APIPrefix + "/clusters/:id", Handler: ClusterDeleteHandler(svcCtx)},
		// 注销集群（admin 专属）
		// ---- 阶段 B：训练任务（TrainingJob CRD + Training Controller）----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/training-jobs", Handler: TrainingSubmitHandler(svcCtx)},
		{Method: http.MethodPost, Path: constants.APIPrefix + "/training-jobs/clone", Handler: TrainingCloneHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/training-jobs", Handler: TrainingListHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/training-jobs/:id", Handler: TrainingGetHandler(svcCtx)},
		{Method: http.MethodPost, Path: constants.APIPrefix + "/training-jobs/:id/cancel", Handler: TrainingCancelHandler(svcCtx)},
		{Method: http.MethodPost, Path: constants.APIPrefix + "/training-jobs/:id/retry", Handler: TrainingRetryHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/training-jobs/:id/logs", Handler: TrainingLogsHandler(svcCtx)},
		// ---- 阶段 B：MLflow 实验对比 + 模型注册/版本 ----
		{Method: http.MethodGet, Path: constants.APIPrefix + "/experiments", Handler: ExperimentsListHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/experiments/:id/runs", Handler: ExperimentRunsHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/experiments/:id/compare", Handler: ExperimentCompareHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/runs/:runId", Handler: RunGetHandler(svcCtx)},
		{Method: http.MethodPost, Path: constants.APIPrefix + "/models/register", Handler: ModelRegisterHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/models", Handler: ModelListHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/models/:name/versions", Handler: ModelVersionsHandler(svcCtx)},
		// ---- F7：模型版本对比 ----
		{Method: http.MethodGet, Path: constants.APIPrefix + "/models/:name/versions/compare", Handler: ModelCompareHandler(svcCtx)},
		{Method: http.MethodPost, Path: constants.APIPrefix + "/models/:name/versions/:version/stage", Handler: ModelTransitionStageHandler(svcCtx)},
		// ---- 阶段 B4：训练流水线 ----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/pipelines", Handler: PipelineSubmitHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/pipelines", Handler: PipelineListHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/pipelines/:id", Handler: PipelineGetHandler(svcCtx)},
		{Method: http.MethodPost, Path: constants.APIPrefix + "/pipelines/:id/retry", Handler: PipelineRetryHandler(svcCtx)},
		// ---- 阶段 C：Mini Inference Platform ----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/inference-services", Handler: InferenceSubmitHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/inference-services", Handler: InferenceListHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/inference-services/:id", Handler: InferenceGetHandler(svcCtx)},
		{Method: http.MethodPut, Path: constants.APIPrefix + "/inference-services/:id", Handler: InferenceUpdateHandler(svcCtx)},
		{Method: http.MethodDelete, Path: constants.APIPrefix + "/inference-services/:id", Handler: InferenceDeleteHandler(svcCtx)},
		{Method: http.MethodPost, Path: constants.APIPrefix + "/inference-services/:id/scale", Handler: InferenceScaleHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/inference/stats", Handler: InferenceStatsHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/inference/requests", Handler: InferenceRequestsHandler(svcCtx)},
		// ---- F1：推理 Playground（在线试模型）----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/inference/playground", Handler: PlaygroundHandler(svcCtx)},
		// ---- F2：Quick Start 向导 ----
		{Method: http.MethodGet, Path: constants.APIPrefix + "/quickstart", Handler: QuickStartHandler(svcCtx)},
		// ---- F3：实时进度流（结构化 SSE）----
		{Method: http.MethodGet, Path: constants.APIPrefix + "/tasks/:id/progress", Handler: TaskProgressHandler(svcCtx)},
		// ---- F4：模板画廊 ----
		{Method: http.MethodGet, Path: constants.APIPrefix + "/templates/gallery", Handler: TemplateGalleryHandler(svcCtx)},
		// ---- F6：训练成本预估器 ----
		{Method: http.MethodGet, Path: constants.APIPrefix + "/training/cost-estimate", Handler: CostEstimateHandler(svcCtx)},
		// ---- F9：自定义仪表盘 ----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/dashboards", Handler: DashboardCreateHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/dashboards", Handler: DashboardListHandler(svcCtx)},
		// ---- F11：Webhook 模板库 ----
		{Method: http.MethodGet, Path: constants.APIPrefix + "/webhook-templates", Handler: WebhookTemplateListHandler(svcCtx)},
		{Method: http.MethodPost, Path: constants.APIPrefix + "/webhook-templates", Handler: WebhookTemplateCreateHandler(svcCtx)},
		// ---- 阶段 C 优化：网关治理 ----
		{Method: http.MethodGet, Path: constants.APIPrefix + "/llm/providers", Handler: LLMProvidersHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/llm/models", Handler: LLMModelsHandler(svcCtx)},
		{Method: http.MethodPost, Path: constants.APIPrefix + "/inference/api-keys", Handler: InferenceAPIKeyCreateHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/inference/api-keys", Handler: InferenceAPIKeyListHandler(svcCtx)},
		{Method: http.MethodDelete, Path: constants.APIPrefix + "/inference/api-keys/:id", Handler: InferenceAPIKeyRevokeHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/inference/usage", Handler: InferenceUsageHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/inference/usage/summary", Handler: InferenceUsageSummaryHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/inference/canary/stats", Handler: CanaryStatsHandler(svcCtx)},
		{Method: http.MethodPost, Path: constants.APIPrefix + "/inference/evaluations", Handler: InferenceEvaluationCreateHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/inference/evaluations", Handler: InferenceEvaluationListHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/inference/evaluations/:id", Handler: InferenceEvaluationGetHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/inference-services/:id/lineage", Handler: InferenceLineageHandler(svcCtx)},
		{Method: http.MethodPost, Path: constants.APIPrefix + "/inference-services/:id/release", Handler: InferenceReleaseHandler(svcCtx)},
		{Method: http.MethodPost, Path: constants.APIPrefix + "/inference-services/:id/rollback", Handler: InferenceRollbackHandler(svcCtx)},
		{Method: http.MethodPost, Path: constants.APIPrefix + "/models/:name/versions/:version/deploy", Handler: ModelDeployHandler(svcCtx)},
		// ---- 多租户命名空间隔离 ----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/projects", Handler: ProjectCreateHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/projects", Handler: ProjectListHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/projects/:id", Handler: ProjectGetHandler(svcCtx)},
		{Method: http.MethodPut, Path: constants.APIPrefix + "/projects/:id", Handler: ProjectUpdateHandler(svcCtx)},
		{Method: http.MethodDelete, Path: constants.APIPrefix + "/projects/:id", Handler: ProjectDeleteHandler(svcCtx)},
		// ---- M1：模型版本管理（消融实验/变量控制）----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/model-versions", Handler: ModelVersionCreateHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/model-versions", Handler: ModelVersionListHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/model-versions/compare", Handler: ModelVersionCompareHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/model-versions/:id", Handler: ModelVersionGetHandler(svcCtx)},
		// ---- M2：实验数据全链路关联 ----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/experiment-data", Handler: ExperimentDataCreateHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/experiment-data", Handler: ExperimentDataListHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/experiment-data/by-model", Handler: ExperimentDataFindByModelHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/experiment-data/:id", Handler: ExperimentDataGetHandler(svcCtx)},
		// ---- M3：导出工具集 ----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/exports", Handler: ExportCreateHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/exports", Handler: ExportListHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/exports/:id", Handler: ExportGetHandler(svcCtx)},
		// ---- IDE：工作空间 ----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/workspaces", Handler: WorkspaceCreateHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/workspaces", Handler: WorkspaceListHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/workspaces/:id", Handler: WorkspaceGetHandler(svcCtx)},
		{Method: http.MethodDelete, Path: constants.APIPrefix + "/workspaces/:id", Handler: WorkspaceDeleteHandler(svcCtx)},
		// ---- IDE：仓库 ----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/workspaces/:id/repos", Handler: RepoCreateHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/workspaces/:id/repos", Handler: RepoListHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/repos/:id", Handler: RepoGetHandler(svcCtx)},
		{Method: http.MethodDelete, Path: constants.APIPrefix + "/repos/:id", Handler: RepoDeleteHandler(svcCtx)},
		// ---- IDE：文件 ----
		{Method: http.MethodPut, Path: constants.APIPrefix + "/repos/:id/files/:path", Handler: RepoSaveFileHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/repos/:id/files/:path", Handler: RepoGetFileHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/repos/:id/files", Handler: RepoListFilesHandler(svcCtx)},
		{Method: http.MethodDelete, Path: constants.APIPrefix + "/repos/:id/files/:path", Handler: RepoDeleteFileHandler(svcCtx)},
		// ---- IDE：版本控制 ----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/repos/:id/commits", Handler: CommitCreateHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/repos/:id/commits", Handler: CommitListHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/repos/:id/commits/:hash/diff", Handler: CommitDiffHandler(svcCtx)},
		// ---- IDE：实验运行 ----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/repos/:id/experiment-runs", Handler: ExperimentRunCreateHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/repos/:id/experiment-runs", Handler: ExperimentRunListHandler(svcCtx)},
		// ---- IDE：AI 辅助 ----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/ai/assist", Handler: AIAssistHandler(svcCtx)},
		// ---- F12：收藏与快捷访问 ----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/favorites", Handler: FavoriteAddHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/favorites", Handler: FavoriteListHandler(svcCtx)},
		{Method: http.MethodDelete, Path: constants.APIPrefix + "/favorites/:id", Handler: FavoriteDeleteHandler(svcCtx)},
		// ---- 鉴权扩展：当前用户 / 用户管理 / 角色 ----
		{Method: http.MethodGet, Path: constants.APIPrefix + "/auth/me", Handler: MeHandler(svcCtx, authSvc)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/users", Handler: UserListHandler(svcCtx)},
		{Method: http.MethodPost, Path: constants.APIPrefix + "/users", Handler: UserCreateHandler(svcCtx)},
		{Method: http.MethodPut, Path: constants.APIPrefix + "/users/:id/roles", Handler: UserRolesHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/roles", Handler: RolesHandler(svcCtx)},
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
				resource := r.URL.Path
				ip := r.Header.Get("X-Forwarded-For")
				if ip == "" {
					ip = r.RemoteAddr
				}
				if logErr := svcCtx.Store.CreateAuditLog(r.Context(), actor, "read", resource, "", nil, ip); logErr != nil {
					log.Printf("audit log write failed: %v", logErr)
				}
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
		// 内层：audit（读已认证 actor）→ 外层：auth 鉴权 + RBAC
		routes[i].Handler = authSvc.AuthMiddleware(roles)(auditMW(routes[i].Handler))
	}
	// metrics.Middleware: func(http.Handler) http.Handler（标准库签名）→ rest.ToMiddleware 转
	routes = rest.WithMiddleware(rest.ToMiddleware(metrics.Middleware), routes...)

	// OTel 追踪中间件：每个请求创建 span（trace_id 贯穿网关 → 上游 provider）
	routes = rest.WithMiddleware(rest.ToMiddleware(func(next http.Handler) http.Handler {
		return otelhttp.NewHandler(next, "mini-compute-platform")
	}), routes...)

	for _, r := range routes {
		server.AddRoute(r)
	}
}
