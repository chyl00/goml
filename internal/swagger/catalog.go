package swagger

import (
	"reflect"

	"base/internal/model"
	"base/internal/types"
)

// tp 取类型（指针 nil 的 Elem），便于目录以 (*types.X)(nil) 形式声明类型指针。
func tp(v any) reflect.Type {
	return reflect.TypeOf(v).Elem()
}

// Catalog 全部 API 路由的文档元数据（单一事实源）。
// 由 routes.go 的 RegisterRoutes 对齐维护：新增路由须在此补一条，
// 否则 /api/v1/openapi.json 不含该路由（文档不自动发现未登记路由）。
// req/resp 类型指针指向 types 包结构体，schema 由反射自动推导。
var Catalog = []Route{
	// ---- 鉴权入口（免鉴权）----
	{Method: "POST", Path: "/api/v1/auth/login", Summary: "用户登录，签发 JWT", Req: tp((*types.LoginReq)(nil)), Resp: tp((*types.LoginResp)(nil))},
	{Method: "POST", Path: "/api/v1/auth/register", Summary: "注册新用户", Req: tp((*types.RegisterReq)(nil)), Resp: tp((*types.RegisterResp)(nil))},
	{Method: "POST", Path: "/api/v1/auth/forgot-password", Summary: "忘记密码（发起重置）", Req: tp((*types.ForgotReq)(nil)), Resp: tp((*types.ForgotResp)(nil))},
	{Method: "POST", Path: "/api/v1/auth/reset-password", Summary: "重置密码", Req: tp((*types.ResetReq)(nil))},

	// ---- 通用任务（任意容器镜像的批处理 / 脚本任务）----
	{Method: "POST", Path: "/api/v1/tasks", Summary: "幂等提交通用任务（任意容器镜像）", Req: tp((*types.SubmitReq)(nil)), Resp: tp((*types.TaskResp)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/tasks", Summary: "分页列出通用任务（phase/limit/offset/labels）", Resp: tp((*types.TaskResp)(nil)), Role: "viewer"},
	{Method: "GET", Path: "/api/v1/tasks/:id", Summary: "查通用任务详情", Req: tp((*types.GetReq)(nil)), Resp: tp((*types.TaskResp)(nil)), Role: "viewer"},
	{Method: "POST", Path: "/api/v1/tasks/:id/cancel", Summary: "幂等取消通用任务", Req: tp((*types.CancelReq)(nil)), Resp: tp((*types.TaskResp)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/tasks/:id/logs", Summary: "流式查看任务日志（SSE）", Req: tp((*types.GetReq)(nil)), SSE: true, Role: "viewer"},
	{Method: "GET", Path: "/api/v1/tasks/:id/dag", Summary: "查任务依赖 DAG 图", Req: tp((*types.GetReq)(nil)), Resp: tp((*types.DAGResp)(nil)), Role: "viewer"},
	{Method: "GET", Path: "/api/v1/tasks/:id/progress", Summary: "实时进度流（结构化 SSE）", Req: tp((*types.GetReq)(nil)), SSE: true, Role: "viewer"},

	// ---- 统计 ----
	{Method: "GET", Path: "/api/v1/stats", Summary: "平台统计（各 phase 计数 + 并发分组）", Resp: tp((*types.StatsResp)(nil)), Role: "viewer"},
	{Method: "GET", Path: "/api/v1/form-options", Summary: "表单全局选项目录（枚举/默认镜像/可见资源候选维度）", Resp: tp((*types.FormOptionsResp)(nil)), Role: "viewer"},

	// ---- Cron 定时任务 ----
	{Method: "POST", Path: "/api/v1/cron", Summary: "创建定时任务", Req: tp((*types.CronJobReq)(nil)), Resp: tp((*types.CronJobResp)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/cron", Summary: "列出全部定时任务", Role: "viewer"},
	{Method: "GET", Path: "/api/v1/cron/:id", Summary: "查单个定时任务", Req: tp((*types.GetReq)(nil)), Resp: tp((*types.CronJobResp)(nil)), Role: "viewer"},
	{Method: "DELETE", Path: "/api/v1/cron/:id", Summary: "删除定时任务（停止未来触发）", Req: tp((*types.GetReq)(nil)), Role: "admin"},

	// ---- 任务模板 ----
	{Method: "POST", Path: "/api/v1/templates", Summary: "创建任务模板", Req: tp((*types.TemplateReq)(nil)), Resp: tp((*types.TemplateResp)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/templates", Summary: "列出全部模板", Role: "viewer"},
	{Method: "GET", Path: "/api/v1/templates/:id", Summary: "查模板详情", Req: tp((*types.GetReq)(nil)), Resp: tp((*types.TemplateResp)(nil)), Role: "viewer"},
	{Method: "DELETE", Path: "/api/v1/templates/:id", Summary: "删除模板", Req: tp((*types.GetReq)(nil)), Role: "admin"},
	{Method: "GET", Path: "/api/v1/templates/gallery", Summary: "模板画廊", Req: tp((*types.TemplateGalleryReq)(nil)), Resp: tp((*types.TemplateGalleryResp)(nil)), Role: "viewer"},

	// ---- 审计日志 ----
	{Method: "GET", Path: "/api/v1/audit", Summary: "查询审计日志（resource/resourceId/limit）", Resp: tp((*types.AuditLogResp)(nil)), Role: "admin"},

	// ---- 多集群 ----
	{Method: "POST", Path: "/api/v1/clusters", Summary: "注册集群", Req: tp((*types.ClusterReq)(nil)), Resp: tp((*types.ClusterResp)(nil)), Role: "admin"},
	{Method: "GET", Path: "/api/v1/clusters", Summary: "列出已注册集群", Role: "viewer"},
	{Method: "DELETE", Path: "/api/v1/clusters/:id", Summary: "注销集群", Req: tp((*types.GetReq)(nil)), Role: "admin"},
	{Method: "GET", Path: "/api/v1/cluster/gpu-capacity", Summary: "实时 GPU 算力概览（总卡数/可用/配额）", Resp: tp((*types.ClusterGPUCapacityResp)(nil)), Role: "viewer"},
	{Method: "GET", Path: "/api/v1/cluster/nodes", Summary: "算力节点与 GPU 卡实时状态（管理员）", Resp: tp((*types.ClusterNodesResp)(nil)), Role: "admin"},

	// ---- 训练任务 ----
	{Method: "POST", Path: "/api/v1/training-jobs", Summary: "提交训练任务", Req: tp((*types.SubmitTrainingReq)(nil)), Resp: tp((*types.TrainingJobResp)(nil)), Role: "submit"},
	{Method: "POST", Path: "/api/v1/training-jobs/clone", Summary: "克隆训练任务", Req: tp((*types.CloneTrainingReq)(nil)), Resp: tp((*types.TrainingJobResp)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/training-jobs", Summary: "列出训练任务", Role: "viewer"},
	{Method: "GET", Path: "/api/v1/training-jobs/:id", Summary: "查训练任务详情", Req: tp((*types.GetReq)(nil)), Resp: tp((*types.TrainingJobResp)(nil)), Role: "viewer"},
	{Method: "POST", Path: "/api/v1/training-jobs/:id/cancel", Summary: "取消训练任务", Req: tp((*types.GetReq)(nil)), Resp: tp((*types.TrainingJobResp)(nil)), Role: "submit"},
	{Method: "POST", Path: "/api/v1/training-jobs/:id/retry", Summary: "重试训练任务", Req: tp((*types.GetReq)(nil)), Resp: tp((*types.TrainingJobResp)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/training-jobs/:id/logs", Summary: "流式查看训练日志（SSE）", Req: tp((*types.GetReq)(nil)), SSE: true, Role: "viewer"},

	// ---- MLflow 实验追踪 + 模型注册 ----
	{Method: "GET", Path: "/api/v1/experiments", Summary: "列出实验", Role: "viewer"},
	{Method: "GET", Path: "/api/v1/experiments/:id/runs", Summary: "列出演次运行", Req: tp((*types.ExperimentPath)(nil)), Role: "viewer"},
	{Method: "GET", Path: "/api/v1/experiments/:id/compare", Summary: "实验对比", Req: tp((*types.ExperimentPath)(nil)), Role: "viewer"},
	{Method: "GET", Path: "/api/v1/runs/:runId", Summary: "查运行详情", Req: tp((*types.RunPath)(nil)), Resp: tp((*types.RunDetailResp)(nil)), Role: "viewer"},
	{Method: "POST", Path: "/api/v1/models/register", Summary: "注册模型", Req: tp((*types.RegisterModelReq)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/models", Summary: "列出模型", Role: "viewer"},
	{Method: "GET", Path: "/api/v1/models/:name/versions", Summary: "查模型版本", Req: tp((*types.ModelNamePath)(nil)), Role: "viewer"},
	{Method: "GET", Path: "/api/v1/models/:name/versions/compare", Summary: "模型版本对比", Req: tp((*types.ModelVersionCompareReq)(nil)), Resp: tp((*types.ModelVersionCompareResp)(nil)), Role: "viewer"},
	{Method: "POST", Path: "/api/v1/models/:name/versions/:version/stage", Summary: "转换模型版本阶段", Req: tp((*types.TransitionStageBody)(nil)), Role: "admin"},
	{Method: "POST", Path: "/api/v1/models/:name/versions/:version/deploy", Summary: "从模型版本一键部署推理服务", Req: tp((*types.DeployModelVersionReq)(nil)), Resp: tp((*types.InferenceServiceResp)(nil)), Role: "submit"},

	// ---- 训练流水线 ----
	{Method: "POST", Path: "/api/v1/pipelines", Summary: "提交流水线", Req: tp((*types.SubmitPipelineReq)(nil)), Resp: tp((*types.PipelineResp)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/pipelines", Summary: "列出流水线", Role: "viewer"},
	{Method: "GET", Path: "/api/v1/pipelines/:id", Summary: "查流水线详情", Req: tp((*types.GetReq)(nil)), Resp: tp((*types.PipelineResp)(nil)), Role: "viewer"},
	{Method: "POST", Path: "/api/v1/pipelines/:id/retry", Summary: "重试流水线", Req: tp((*types.GetReq)(nil)), Resp: tp((*types.PipelineResp)(nil)), Role: "submit"},

	// ---- 推理服务 ----
	{Method: "POST", Path: "/api/v1/inference-services", Summary: "部署推理服务", Req: tp((*types.SubmitInferenceServiceReq)(nil)), Resp: tp((*types.InferenceServiceResp)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/inference-services", Summary: "列出推理服务", Role: "viewer"},
	{Method: "GET", Path: "/api/v1/inference-services/:id", Summary: "查推理服务详情", Req: tp((*types.GetReq)(nil)), Resp: tp((*types.InferenceServiceResp)(nil)), Role: "viewer"},
	{Method: "PUT", Path: "/api/v1/inference-services/:id", Summary: "更新推理服务", Req: tp((*types.UpdateInferenceServiceReq)(nil)), Resp: tp((*types.InferenceServiceResp)(nil)), Role: "submit"},
	{Method: "DELETE", Path: "/api/v1/inference-services/:id", Summary: "删除推理服务", Req: tp((*types.GetReq)(nil)), Role: "admin"},
	{Method: "POST", Path: "/api/v1/inference-services/:id/scale", Summary: "扩缩容推理服务", Req: tp((*types.ScaleInferenceServiceReq)(nil)), Resp: tp((*types.InferenceServiceResp)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/inference-services/:id/lineage", Summary: "推理服务血缘", Req: tp((*types.GetReq)(nil)), Resp: tp((*types.InferenceLineageResp)(nil)), Role: "viewer"},
	{Method: "POST", Path: "/api/v1/inference-services/:id/release", Summary: "发布推理服务", Req: tp((*types.ReleaseInferenceServiceReq)(nil)), Resp: tp((*types.InferenceServiceResp)(nil)), Role: "submit"},
	{Method: "POST", Path: "/api/v1/inference-services/:id/rollback", Summary: "回滚推理服务", Req: tp((*types.ReleaseInferenceServiceReq)(nil)), Resp: tp((*types.InferenceServiceResp)(nil)), Role: "submit"},

	// ---- 网关治理 ----
	{Method: "GET", Path: "/api/v1/inference/stats", Summary: "推理流量统计", Role: "viewer"},
	{Method: "GET", Path: "/api/v1/inference/requests", Summary: "推理请求日志", Resp: tp((*types.InferenceRequestLogResp)(nil)), Role: "viewer"},
	{Method: "GET", Path: "/api/v1/llm/providers", Summary: "列出 Provider 目录", Role: "viewer"},
	{Method: "GET", Path: "/api/v1/llm/models", Summary: "列出模型目录", Role: "viewer"},
	{Method: "POST", Path: "/api/v1/inference/api-keys", Summary: "创建推理 API Key", Req: tp((*types.CreateInferenceAPIKeyReq)(nil)), Resp: tp((*types.InferenceAPIKeyResp)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/inference/api-keys", Summary: "列出推理 API Key", Role: "viewer"},
	{Method: "DELETE", Path: "/api/v1/inference/api-keys/:id", Summary: "吊销推理 API Key", Req: tp((*types.GetReq)(nil)), Role: "admin"},
	{Method: "POST", Path: "/api/v1/inference/api-keys/:id/rotate", Summary: "轮转推理 API Key（支持旧 Key 宽限期）", Req: tp((*types.RotateInferenceAPIKeyReq)(nil)), Resp: tp((*types.InferenceAPIKeyResp)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/inference/usage", Summary: "推理用量台账", Resp: tp((*types.InferenceUsageResp)(nil)), Role: "viewer"},
	{Method: "GET", Path: "/api/v1/inference/usage/summary", Summary: "推理用量汇总", Role: "viewer"},
	{Method: "GET", Path: "/api/v1/inference/canary/stats", Summary: "灰度统计", Resp: tp((*types.CanaryStatsResp)(nil)), Role: "viewer"},
	{Method: "POST", Path: "/api/v1/inference/evaluations", Summary: "创建评测", Req: tp((*types.CreateInferenceEvaluationReq)(nil)), Resp: tp((*types.InferenceEvaluationResp)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/inference/evaluations", Summary: "列出评测", Role: "viewer"},
	{Method: "GET", Path: "/api/v1/inference/evaluations/:id", Summary: "查评测详情", Req: tp((*types.GetReq)(nil)), Resp: tp((*types.InferenceEvaluationResp)(nil)), Role: "viewer"},

	// ---- Playground / Quick Start / 成本 / 仪表盘 / Webhook / 收藏 ----
	{Method: "POST", Path: "/api/v1/inference/playground", Summary: "在线试模型（Playground）", Req: tp((*types.PlaygroundReq)(nil)), Resp: tp((*types.PlaygroundResp)(nil)), Role: "submit"},
	{Method: "POST", Path: "/api/v1/inference/playground/stream", Summary: "在线试模型（SSE 流式输出）", Req: tp((*types.PlaygroundReq)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/quickstart", Summary: "Quick Start 向导", Req: tp((*types.QuickStartReq)(nil)), Resp: tp((*types.QuickStartResp)(nil)), Role: "viewer"},
	{Method: "GET", Path: "/api/v1/training/cost-estimate", Summary: "训练成本预估", Req: tp((*types.CostEstimateReq)(nil)), Resp: tp((*types.CostEstimateResp)(nil)), Role: "viewer"},
	{Method: "POST", Path: "/api/v1/dashboards", Summary: "创建仪表盘", Req: tp((*types.DashboardReq)(nil)), Resp: tp((*types.DashboardResp)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/dashboards", Summary: "列出仪表盘", Role: "viewer"},
	{Method: "GET", Path: "/api/v1/webhook-templates", Summary: "列出 Webhook 模板", Role: "viewer"},
	{Method: "POST", Path: "/api/v1/webhook-templates", Summary: "创建 Webhook 模板", Req: tp((*types.WebhookTemplateReq)(nil)), Resp: tp((*types.WebhookTemplateResp)(nil)), Role: "submit"},
	{Method: "POST", Path: "/api/v1/favorites", Summary: "收藏资源", Req: tp((*types.FavoriteReq)(nil)), Resp: tp((*types.FavoriteResp)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/favorites", Summary: "列出收藏", Role: "viewer"},
	{Method: "DELETE", Path: "/api/v1/favorites/:id", Summary: "取消收藏", Req: tp((*types.GetReq)(nil)), Role: "submit"},

	// ---- 多租户项目 ----
	{Method: "POST", Path: "/api/v1/projects", Summary: "创建项目", Req: tp((*types.CreateProjectReq)(nil)), Role: "admin"},
	{Method: "GET", Path: "/api/v1/projects", Summary: "列出项目", Role: "viewer"},
	{Method: "GET", Path: "/api/v1/projects/:id", Summary: "查项目详情", Req: tp((*types.GetReq)(nil)), Role: "viewer"},
	{Method: "PUT", Path: "/api/v1/projects/:id", Summary: "更新项目", Req: tp((*types.UpdateProjectReq)(nil)), Role: "admin"},
	{Method: "DELETE", Path: "/api/v1/projects/:id", Summary: "删除项目", Req: tp((*types.GetReq)(nil)), Role: "admin"},
	{Method: "GET", Path: "/api/v1/projects/:id/members", Summary: "列出项目成员", Role: "viewer"},
	{Method: "POST", Path: "/api/v1/projects/:id/members", Summary: "新增/更新项目成员", Req: tp((*types.AddProjectMemberReq)(nil)), Role: "admin"},
	{Method: "DELETE", Path: "/api/v1/projects/:id/members/:username", Summary: "移除项目成员", Role: "admin"},

	// ---- 模型版本管理 / 实验数据 / 导出 ----
	{Method: "POST", Path: "/api/v1/model-versions", Summary: "创建模型版本", Req: tp((*types.CreateModelVersionReq)(nil)), Resp: tp((*types.ModelVersionResp)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/model-versions", Summary: "列出模型版本", Role: "viewer"},
	{Method: "GET", Path: "/api/v1/model-versions/compare", Summary: "消融对比", Resp: tp((*types.AblationCompareResp)(nil)), Role: "viewer"},
	{Method: "GET", Path: "/api/v1/model-versions/ablation-groups", Summary: "消融实验组摘要列表", Resp: reflect.TypeOf([]types.AblationGroupResp{}), Role: "viewer"},
	{Method: "POST", Path: "/api/v1/model-versions/:id/archive", Summary: "校验或补归档模型权重（已归档版本不可变）", Req: tp((*types.GetReq)(nil)), Resp: tp((*types.ModelVersionResp)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/model-versions/:id", Summary: "查模型版本详情", Req: tp((*types.GetReq)(nil)), Resp: tp((*types.ModelVersionResp)(nil)), Role: "viewer"},
	{Method: "DELETE", Path: "/api/v1/model-versions/:id", Summary: "删除平台模型版本（推理服务/实验数据引用时 409）", Req: tp((*types.GetReq)(nil)), Resp: reflect.TypeOf(map[string]bool{}), Role: "submit"},
	{Method: "POST", Path: "/api/v1/experiment-data", Summary: "创建实验数据", Req: tp((*types.CreateExperimentDataReq)(nil)), Resp: tp((*types.ExperimentDataResp)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/experiment-data", Summary: "列出实验数据", Role: "viewer"},
	{Method: "GET", Path: "/api/v1/experiment-data/by-model", Summary: "按模型查实验数据", Role: "viewer"},
	{Method: "GET", Path: "/api/v1/experiment-data/:id/lineage", Summary: "实验数据全链路血缘", Req: tp((*types.GetReq)(nil)), Resp: tp((*types.ExperimentLineageResp)(nil)), Role: "viewer"},
	{Method: "GET", Path: "/api/v1/experiment-data/:id", Summary: "查实验数据详情", Req: tp((*types.GetReq)(nil)), Resp: tp((*types.ExperimentDataResp)(nil)), Role: "viewer"},
	{Method: "POST", Path: "/api/v1/exports", Summary: "创建导出任务", Req: tp((*types.CreateExportJobReq)(nil)), Resp: tp((*types.ExportJobResp)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/exports", Summary: "列出导出任务", Role: "viewer"},
	{Method: "GET", Path: "/api/v1/exports/:id/download", Summary: "下载导出包（附件流）", Req: tp((*types.GetReq)(nil)), Role: "viewer"},
	{Method: "GET", Path: "/api/v1/exports/:id", Summary: "查导出任务详情", Req: tp((*types.GetReq)(nil)), Resp: tp((*types.ExportJobResp)(nil)), Role: "viewer"},
	// ---- 数据集管理：注册 / 上传版本 / 版本快照 / 预览 ----
	{Method: "POST", Path: "/api/v1/datasets", Summary: "注册数据集", Req: tp((*types.CreateDatasetReq)(nil)), Resp: tp((*model.Dataset)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/datasets", Summary: "列出数据集", Role: "viewer"},
	{Method: "GET", Path: "/api/v1/datasets/:id", Summary: "查数据集详情", Req: tp((*types.GetReq)(nil)), Resp: tp((*model.Dataset)(nil)), Role: "viewer"},
	{Method: "DELETE", Path: "/api/v1/datasets/:id", Summary: "删除数据集（对象存储清理；训练作业/实验数据引用时 409）", Req: tp((*types.GetReq)(nil)), Role: "admin"},
	{Method: "POST", Path: "/api/v1/datasets/:id/versions", Summary: "上传数据集新版本（multipart file）", Req: tp((*types.UploadDatasetVersionReq)(nil)), Resp: tp((*model.DatasetVersion)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/datasets/:id/versions", Summary: "列出数据集版本", Role: "viewer"},
	{Method: "GET", Path: "/api/v1/datasets/:id/versions/:version", Summary: "查数据集版本详情", Req: tp((*types.GetReq)(nil)), Resp: tp((*model.DatasetVersion)(nil)), Role: "viewer"},
	{Method: "GET", Path: "/api/v1/datasets/:id/versions/:version/preview", Summary: "分页预览版本样本", Req: tp((*types.DatasetPreviewReq)(nil)), Resp: tp((*types.DatasetPreviewResp)(nil)), Role: "viewer"},

	// ---- IDE 工作台：工作空间 / 仓库 / 文件 / 版本控制 / 实验运行 ----
	{Method: "POST", Path: "/api/v1/workspaces", Summary: "创建工作空间", Req: tp((*types.CreateWorkspaceReq)(nil)), Resp: tp((*types.WorkspaceResp)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/workspaces", Summary: "列出工作空间", Role: "viewer"},
	{Method: "GET", Path: "/api/v1/workspaces/:id", Summary: "查工作空间详情", Req: tp((*types.GetReq)(nil)), Resp: tp((*types.WorkspaceResp)(nil)), Role: "viewer"},
	{Method: "PUT", Path: "/api/v1/workspaces/:id", Summary: "更新工作空间", Req: tp((*types.UpdateWorkspaceReq)(nil)), Resp: tp((*types.WorkspaceResp)(nil)), Role: "submit"},
	{Method: "DELETE", Path: "/api/v1/workspaces/:id", Summary: "删除工作空间", Req: tp((*types.GetReq)(nil)), Role: "submit"},
	{Method: "POST", Path: "/api/v1/workspaces/:id/repos", Summary: "创建仓库", Req: tp((*types.CreateRepositoryReq)(nil)), Resp: tp((*types.RepositoryResp)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/workspaces/:id/repos", Summary: "列出仓库", Role: "viewer"},
	{Method: "GET", Path: "/api/v1/repos/:id", Summary: "查仓库详情", Req: tp((*types.GetReq)(nil)), Resp: tp((*types.RepositoryResp)(nil)), Role: "viewer"},
	{Method: "PUT", Path: "/api/v1/repos/:id", Summary: "更新仓库", Req: tp((*types.UpdateRepositoryReq)(nil)), Resp: tp((*types.RepositoryResp)(nil)), Role: "submit"},
	{Method: "DELETE", Path: "/api/v1/repos/:id", Summary: "删除仓库", Req: tp((*types.GetReq)(nil)), Role: "submit"},
	{Method: "PUT", Path: "/api/v1/repos/:id/files/:path", Summary: "保存仓库文件（路径参数版）", Req: tp((*types.SaveRepoFileReq)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/repos/:id/files/:path", Summary: "读取仓库文件（路径参数版）", Role: "viewer"},
	{Method: "GET", Path: "/api/v1/repos/:id/files", Summary: "列出仓库文件", Role: "viewer"},
	{Method: "DELETE", Path: "/api/v1/repos/:id/files/:path", Summary: "删除仓库文件（路径参数版）", Role: "submit"},
	{Method: "GET", Path: "/api/v1/repos/:id/file", Summary: "读取仓库文件（查询参数版）", Req: tp((*types.GetReq)(nil)), Resp: reflect.TypeOf(model.RepoFile{}), Role: "viewer"},
	{Method: "PUT", Path: "/api/v1/repos/:id/file", Summary: "保存仓库文件（查询参数版）", Req: tp((*types.SaveRepoFileReq)(nil)), Role: "submit"},
	{Method: "DELETE", Path: "/api/v1/repos/:id/file", Summary: "删除仓库文件（查询参数版）", Req: tp((*types.GetReq)(nil)), Role: "submit"},
	{Method: "POST", Path: "/api/v1/repos/:id/fs/mkdir", Summary: "创建目录", Req: tp((*types.CreateDirReq)(nil)), Role: "submit"},
	{Method: "POST", Path: "/api/v1/repos/:id/fs/move", Summary: "移动/重命名文件或目录", Req: tp((*types.MoveRepoPathReq)(nil)), Role: "submit"},
	{Method: "POST", Path: "/api/v1/repos/:id/commits", Summary: "创建提交", Req: tp((*types.CreateCommitReq)(nil)), Resp: tp((*types.CommitResp)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/repos/:id/commits", Summary: "列出提交", Role: "viewer"},
	{Method: "GET", Path: "/api/v1/repos/:id/commits/:hash", Summary: "查提交详情（含快照）", Req: tp((*types.GetReq)(nil)), Resp: tp((*types.CommitResp)(nil)), Role: "viewer"},
	{Method: "GET", Path: "/api/v1/repos/:id/commits/:hash/diff", Summary: "查提交 diff", Req: tp((*types.GetReq)(nil)), Resp: tp((*types.DiffResp)(nil)), Role: "viewer"},
	{Method: "POST", Path: "/api/v1/repos/:id/commits/:hash/rollback", Summary: "回滚到历史版本（追加新提交）", Req: tp((*types.GetReq)(nil)), Resp: tp((*types.CommitResp)(nil)), Role: "submit"},
	{Method: "POST", Path: "/api/v1/repos/:id/experiment-runs", Summary: "创建实验运行", Req: tp((*types.CreateExperimentRunReq)(nil)), Resp: tp((*types.ExperimentRunResp)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/repos/:id/experiment-runs", Summary: "列出实验运行", Role: "viewer"},
	{Method: "GET", Path: "/api/v1/repos/:id/experiment-runs/:runId", Summary: "查实验运行详情", Req: tp((*types.GetReq)(nil)), Resp: tp((*types.ExperimentRunResp)(nil)), Role: "viewer"},
	{Method: "POST", Path: "/api/v1/repos/:id/experiment-runs/:runId/cancel", Summary: "取消实验运行", Req: tp((*types.GetReq)(nil)), Resp: tp((*types.ExperimentRunResp)(nil)), Role: "submit"},

	// ---- AI 辅助 ----
	{Method: "POST", Path: "/api/v1/ai/assist", Summary: "AI 代码辅助", Req: tp((*types.AIAssistReq)(nil)), Resp: tp((*types.AIAssistResp)(nil)), Role: "submit"},
	{Method: "GET", Path: "/api/v1/ai/assist/config", Summary: "AI 辅助配置状态", Resp: tp((*types.AIAssistConfigResp)(nil)), Role: "viewer"},
	{Method: "GET", Path: "/api/v1/ai/conversations", Summary: "当前用户 AI 历史会话列表", Resp: tp((*types.AIConversationListResp)(nil)), Role: "viewer"},
	{Method: "GET", Path: "/api/v1/ai/conversations/:id/messages", Summary: "获取 AI 会话消息", Resp: tp((*types.AIConversationMessagesResp)(nil)), Role: "viewer"},
	{Method: "PUT", Path: "/api/v1/ai/conversations/:id", Summary: "重命名 AI 会话", Req: tp((*types.AIConversationRenameReq)(nil)), Resp: tp((*types.AIConversationResp)(nil)), Role: "submit"},
	{Method: "DELETE", Path: "/api/v1/ai/conversations/:id", Summary: "删除 AI 会话", Role: "submit"},
	{Method: "GET", Path: "/api/v1/ai/providers", Summary: "当前用户自定义 API 模型列表", Resp: tp((*types.AIProviderListResp)(nil)), Role: "viewer"},
	{Method: "POST", Path: "/api/v1/ai/providers", Summary: "接入自定义 API 模型", Req: tp((*types.AIProviderReq)(nil)), Resp: tp((*types.AIProviderResp)(nil)), Role: "submit"},
	{Method: "PUT", Path: "/api/v1/ai/providers/:id", Summary: "更新自定义 API 模型", Req: tp((*types.AIProviderReq)(nil)), Resp: tp((*types.AIProviderResp)(nil)), Role: "submit"},
	{Method: "DELETE", Path: "/api/v1/ai/providers/:id", Summary: "删除自定义 API 模型", Role: "submit"},

	// ---- 鉴权扩展 ----
	{Method: "GET", Path: "/api/v1/auth/me", Summary: "当前用户信息", Resp: tp((*types.MeResp)(nil)), Role: "viewer"},
	{Method: "GET", Path: "/api/v1/users", Summary: "列出用户", Req: tp((*types.UserListReq)(nil)), Resp: tp((*types.UserListResp)(nil)), Role: "admin"},
	{Method: "POST", Path: "/api/v1/users", Summary: "创建用户", Req: tp((*types.CreateUserReq)(nil)), Resp: tp((*types.RegisterResp)(nil)), Role: "admin"},
	{Method: "PUT", Path: "/api/v1/users/:id", Summary: "更新用户资料与状态", Req: tp((*types.UpdateUserReq)(nil)), Role: "admin"},
	{Method: "DELETE", Path: "/api/v1/users/:id", Summary: "软删除用户", Role: "admin"},
	{Method: "PUT", Path: "/api/v1/users/:id/roles", Summary: "更新用户角色", Req: tp((*types.UpdateRolesReq)(nil)), Role: "admin"},
	{Method: "GET", Path: "/api/v1/roles", Summary: "列出角色（含权限码）", Resp: tp((*types.RoleRowResp)(nil)), Role: "viewer"},
	{Method: "GET", Path: "/api/v1/permissions", Summary: "列出权限目录", Resp: tp((*types.PermissionDef)(nil)), Role: "admin"},
	{Method: "POST", Path: "/api/v1/roles", Summary: "创建自定义角色", Req: tp((*types.CreateRoleReq)(nil)), Role: "admin"},
	{Method: "PUT", Path: "/api/v1/roles/:name", Summary: "更新角色说明与权限", Req: tp((*types.UpdateRoleReq)(nil)), Role: "admin"},
	{Method: "DELETE", Path: "/api/v1/roles/:name", Summary: "删除自定义角色", Role: "admin"},

	// ---- OpenAI 兼容推理网关（独立 API Key 鉴权）----
	{Method: "POST", Path: "/v1/chat/completions", Summary: "Chat 补全（OpenAI 兼容，请求体同 OpenAI schema）"},
	{Method: "GET", Path: "/v1/models", Summary: "模型目录（OpenAI 兼容）"},
	{Method: "POST", Path: "/v1/chat/completions/batch", Summary: "批量推理", Req: tp((*types.BatchInferenceReq)(nil)), Resp: tp((*types.BatchInferenceResp)(nil))},
	{Method: "GET", Path: "/v1/batch/:id", Summary: "查批量任务状态", Resp: tp((*types.BatchInferenceResp)(nil))},
}
