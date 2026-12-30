package handler

import (
	"net/http"

	"github.com/zeromicro/go-zero/rest"

	"base/internal/auth"
	"base/internal/constants"
	"base/internal/svc"
)

// businessRoutes 返回全部需要 JWT + RBAC 鉴权的业务路由。
// 单独抽出以便一致性测试直接校验 RoleTable 与 Swagger Catalog 覆盖率。
func businessRoutes(svcCtx *svc.ServiceContext, authSvc *auth.Service) []rest.Route {
	return []rest.Route{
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
		// 表单全局选项目录：枚举/默认镜像来自后端配置，动态候选按当前用户可见范围聚合
		{Method: http.MethodGet, Path: constants.APIPrefix + "/form-options", Handler: FormOptionsHandler(svcCtx)},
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
		// 实时 GPU 算力概览：集群总卡数、活跃 Pod 占用、可用卡数与命名空间配额
		{Method: http.MethodGet, Path: constants.APIPrefix + "/cluster/gpu-capacity", Handler: ClusterGPUCapacityHandler(svcCtx)},
		// 管理员节点与算力卡状态：按节点展示 GPU 显存/利用率/温度/功耗/占用进程
		{Method: http.MethodGet, Path: constants.APIPrefix + "/cluster/nodes", Handler: ClusterNodesHandler(svcCtx)},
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
		{Method: http.MethodPost, Path: constants.APIPrefix + "/inference/playground/stream", Handler: PlaygroundStreamHandler(svcCtx)},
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
		{Method: http.MethodPost, Path: constants.APIPrefix + "/inference/api-keys/:id/rotate", Handler: InferenceAPIKeyRotateHandler(svcCtx)},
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
		{Method: http.MethodGet, Path: constants.APIPrefix + "/projects/:id/members", Handler: ProjectMembersListHandler(svcCtx)},
		{Method: http.MethodPost, Path: constants.APIPrefix + "/projects/:id/members", Handler: ProjectMemberAddHandler(svcCtx)},
		{Method: http.MethodDelete, Path: constants.APIPrefix + "/projects/:id/members/:username", Handler: ProjectMemberRemoveHandler(svcCtx)},
		// ---- M1：模型版本管理（消融实验/变量控制）----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/model-versions", Handler: ModelVersionCreateHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/model-versions", Handler: ModelVersionListHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/model-versions/compare", Handler: ModelVersionCompareHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/model-versions/ablation-groups", Handler: ModelVersionAblationGroupsHandler(svcCtx)},
		{Method: http.MethodPost, Path: constants.APIPrefix + "/model-versions/:id/archive", Handler: ModelVersionArchiveHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/model-versions/:id", Handler: ModelVersionGetHandler(svcCtx)},
		{Method: http.MethodDelete, Path: constants.APIPrefix + "/model-versions/:id", Handler: ModelVersionDeleteHandler(svcCtx)},
		// ---- M2：实验数据全链路关联 ----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/experiment-data", Handler: ExperimentDataCreateHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/experiment-data", Handler: ExperimentDataListHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/experiment-data/by-model", Handler: ExperimentDataFindByModelHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/experiment-data/:id/lineage", Handler: ExperimentDataLineageHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/experiment-data/:id", Handler: ExperimentDataGetHandler(svcCtx)},
		// ---- M3：导出工具集 ----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/exports", Handler: ExportCreateHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/exports", Handler: ExportListHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/exports/:id/download", Handler: ExportDownloadHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/exports/:id", Handler: ExportGetHandler(svcCtx)},
		// ---- 数据集管理（注册 / 上传版本 / 版本快照 / 预览）----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/datasets", Handler: DatasetCreateHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/datasets", Handler: DatasetListHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/datasets/:id", Handler: DatasetGetHandler(svcCtx)},
		{Method: http.MethodDelete, Path: constants.APIPrefix + "/datasets/:id", Handler: DatasetDeleteHandler(svcCtx)},
		{Method: http.MethodPost, Path: constants.APIPrefix + "/datasets/:id/versions", Handler: DatasetUploadVersionHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/datasets/:id/versions", Handler: DatasetListVersionsHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/datasets/:id/versions/:version", Handler: DatasetVersionHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/datasets/:id/versions/:version/preview", Handler: DatasetPreviewHandler(svcCtx)},
		// ---- IDE：工作空间 ----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/workspaces", Handler: WorkspaceCreateHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/workspaces", Handler: WorkspaceListHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/workspaces/:id", Handler: WorkspaceGetHandler(svcCtx)},
		{Method: http.MethodPut, Path: constants.APIPrefix + "/workspaces/:id", Handler: WorkspaceUpdateHandler(svcCtx)},
		{Method: http.MethodDelete, Path: constants.APIPrefix + "/workspaces/:id", Handler: WorkspaceDeleteHandler(svcCtx)},
		// ---- IDE：仓库 ----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/workspaces/:id/repos", Handler: RepoCreateHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/workspaces/:id/repos", Handler: RepoListHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/repos/:id", Handler: RepoGetHandler(svcCtx)},
		{Method: http.MethodPut, Path: constants.APIPrefix + "/repos/:id", Handler: RepoUpdateHandler(svcCtx)},
		{Method: http.MethodDelete, Path: constants.APIPrefix + "/repos/:id", Handler: RepoDeleteHandler(svcCtx)},
		// ---- IDE：文件 ----
		{Method: http.MethodPut, Path: constants.APIPrefix + "/repos/:id/files/:path", Handler: RepoSaveFileHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/repos/:id/files/:path", Handler: RepoGetFileHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/repos/:id/files", Handler: RepoListFilesHandler(svcCtx)},
		{Method: http.MethodDelete, Path: constants.APIPrefix + "/repos/:id/files/:path", Handler: RepoDeleteFileHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/repos/:id/file", Handler: RepoReadFileHandler(svcCtx)},
		{Method: http.MethodPut, Path: constants.APIPrefix + "/repos/:id/file", Handler: RepoSaveFileQueryHandler(svcCtx)},
		{Method: http.MethodDelete, Path: constants.APIPrefix + "/repos/:id/file", Handler: RepoDeleteFileQueryHandler(svcCtx)},
		{Method: http.MethodPost, Path: constants.APIPrefix + "/repos/:id/fs/mkdir", Handler: RepoMkdirHandler(svcCtx)},
		{Method: http.MethodPost, Path: constants.APIPrefix + "/repos/:id/fs/move", Handler: RepoMoveHandler(svcCtx)},
		// ---- IDE：版本控制 ----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/repos/:id/commits", Handler: CommitCreateHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/repos/:id/commits", Handler: CommitListHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/repos/:id/commits/:hash", Handler: CommitGetHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/repos/:id/commits/:hash/diff", Handler: CommitDiffHandler(svcCtx)},
		{Method: http.MethodPost, Path: constants.APIPrefix + "/repos/:id/commits/:hash/rollback", Handler: CommitRollbackHandler(svcCtx)},
		// ---- IDE：实验运行 ----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/repos/:id/experiment-runs", Handler: ExperimentRunCreateHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/repos/:id/experiment-runs", Handler: ExperimentRunListHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/repos/:id/experiment-runs/:runId", Handler: ExperimentRunGetHandler(svcCtx)},
		{Method: http.MethodPost, Path: constants.APIPrefix + "/repos/:id/experiment-runs/:runId/cancel", Handler: ExperimentRunCancelHandler(svcCtx)},
		// ---- IDE：AI 辅助 ----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/ai/assist", Handler: AIAssistHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/ai/assist/config", Handler: AIAssistConfigHandler(svcCtx)},
		// IDE AI 历史会话（PostgreSQL 持久化，按当前用户隔离）
		{Method: http.MethodGet, Path: constants.APIPrefix + "/ai/conversations", Handler: AIConversationListHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/ai/conversations/:id/messages", Handler: AIConversationMessagesHandler(svcCtx)},
		{Method: http.MethodPut, Path: constants.APIPrefix + "/ai/conversations/:id", Handler: AIConversationRenameHandler(svcCtx)},
		{Method: http.MethodDelete, Path: constants.APIPrefix + "/ai/conversations/:id", Handler: AIConversationDeleteHandler(svcCtx)},
		// 用户自定义 OpenAI 兼容 API 模型（按 owner 隔离，API Key 加密保存、不回显）
		{Method: http.MethodGet, Path: constants.APIPrefix + "/ai/providers", Handler: AIProviderListHandler(svcCtx)},
		{Method: http.MethodPost, Path: constants.APIPrefix + "/ai/providers", Handler: AIProviderCreateHandler(svcCtx)},
		{Method: http.MethodPut, Path: constants.APIPrefix + "/ai/providers/:id", Handler: AIProviderUpdateHandler(svcCtx)},
		{Method: http.MethodDelete, Path: constants.APIPrefix + "/ai/providers/:id", Handler: AIProviderDeleteHandler(svcCtx)},
		// ---- F12：收藏与快捷访问 ----
		{Method: http.MethodPost, Path: constants.APIPrefix + "/favorites", Handler: FavoriteAddHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/favorites", Handler: FavoriteListHandler(svcCtx)},
		{Method: http.MethodDelete, Path: constants.APIPrefix + "/favorites/:id", Handler: FavoriteDeleteHandler(svcCtx)},
		// ---- 鉴权扩展：当前用户 / 用户管理 / 角色与权限 ----
		{Method: http.MethodGet, Path: constants.APIPrefix + "/auth/me", Handler: MeHandler(svcCtx, authSvc)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/users", Handler: UserListHandler(svcCtx)},
		{Method: http.MethodPost, Path: constants.APIPrefix + "/users", Handler: UserCreateHandler(svcCtx)},
		{Method: http.MethodPut, Path: constants.APIPrefix + "/users/:id", Handler: UserUpdateHandler(svcCtx)},
		{Method: http.MethodDelete, Path: constants.APIPrefix + "/users/:id", Handler: UserDeleteHandler(svcCtx)},
		{Method: http.MethodPut, Path: constants.APIPrefix + "/users/:id/roles", Handler: UserRolesHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/roles", Handler: RolesHandler(svcCtx)},
		{Method: http.MethodGet, Path: constants.APIPrefix + "/permissions", Handler: PermissionsHandler(svcCtx)},
		{Method: http.MethodPost, Path: constants.APIPrefix + "/roles", Handler: RoleCreateHandler(svcCtx)},
		{Method: http.MethodPut, Path: constants.APIPrefix + "/roles/:name", Handler: RoleUpdateHandler(svcCtx)},
		{Method: http.MethodDelete, Path: constants.APIPrefix + "/roles/:name", Handler: RoleDeleteHandler(svcCtx)},
	}
}
