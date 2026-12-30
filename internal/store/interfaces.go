package store

import (
	"context"
	"encoding/json"
	"time"

	"base/internal/eventbus"
	"base/internal/model"
)

// 本文件按领域拆分原 Store 上帝接口（138 方法）：各领域接口可独立 mock / 按需注入，
// Store 组合接口保留用于 ServiceContext 过渡兼容（新代码应优先依赖具体领域窄接口）。

// TaskStore 任务状态机与调度相关仓储。
type TaskStore interface {
	Submit(ctx context.Context, t *model.Task) (bool, error)
	Get(ctx context.Context, id string) (*model.Task, error)
	List(ctx context.Context, phase string, limit, offset int) ([]*model.Task, error)
	ListFiltered(ctx context.Context, phase string, labels map[string]string, limit, offset int) ([]*model.Task, error)
	CountFiltered(ctx context.Context, phase string, labels map[string]string, submitter string) (int, error)
	Transition(ctx context.Context, id string, from, to model.Phase, msg string) error
	RequestCancel(ctx context.Context, id string) error
	ListCancelRequested(ctx context.Context, limit int) ([]*model.Task, error)
	SetJobName(ctx context.Context, id string, jobName string) error
	CountByPhase(ctx context.Context) (map[string]int, error)
	SetInitialPhase(ctx context.Context, id string, depsMet bool, hasConcurrencyGroup bool, limit int) error
	AcquireSlot(ctx context.Context, group string, limit, count int) (bool, error)
	ReleaseSlot(ctx context.Context, group string, count int) error
	Complete(ctx context.Context, id string, to model.Phase, msg string) error
	FailDispatch(ctx context.Context, id, msg string) error
	WakeDependents(ctx context.Context, id string) error
	CheckDeps(ctx context.Context, id string) (bool, error)
	Stats(ctx context.Context) (map[string]any, error)
	SubmitArray(ctx context.Context, baseID string, t *model.Task, arraySize int) ([]*model.Task, int, error)
	CleanupTerminal(ctx context.Context, ttlHours int) (int, error)
	ListFailed(ctx context.Context, limit int) ([]*model.Task, error)
	RetryFailed(ctx context.Context, id string) error
	SetPublisher(p *eventbus.Publisher)
}

// CronStore Cron 定时任务仓储。
type CronStore interface {
	CreateCronJob(ctx context.Context, id, name, expression, submitter string, spec any) error
	GetCronJob(ctx context.Context, id string) (any, error)
	ListCronJobs(ctx context.Context) ([]any, error)
	ListCronJobsBySubmitter(ctx context.Context, submitter string) ([]any, error)
	DeleteCronJob(ctx context.Context, id string) error
	ListDueCronJobs(ctx context.Context) ([]any, error)
	UpdateCronJobLastRun(ctx context.Context, id string) error
}

// TemplateStore 任务模板仓储。
type TemplateStore interface {
	CreateTemplate(ctx context.Context, t any) error
	GetTemplate(ctx context.Context, id string) (any, error)
	ListTemplates(ctx context.Context) ([]any, error)
	ListTemplatesBySubmitter(ctx context.Context, submitter string) ([]any, error)
	DeleteTemplate(ctx context.Context, id string) error
}

// QueueStore 层级队列仓储。
type QueueStore interface {
	CreateQueue(ctx context.Context, id, name, parentID string, quota int) error
	GetQueue(ctx context.Context, id string) (any, error)
	ListQueues(ctx context.Context) ([]any, error)
	DeleteQueue(ctx context.Context, id string) error
}

// SensorStore 外部事件 Sensor 仓储。
type SensorStore interface {
	CreateSensor(ctx context.Context, id, name, typ, source string, spec any) error
	ListSensors(ctx context.Context) ([]any, error)
	DeleteSensor(ctx context.Context, id string) error
	UpdateSensorLastCheck(ctx context.Context, id string) error
}

// AuditStore 审计日志仓储。
type AuditStore interface {
	CreateAuditLog(ctx context.Context, actor, action, resource, resourceID string, detail any, ip string) error
	ListAuditLogs(ctx context.Context, resource, resourceID, actor, action string, from, to *time.Time, limit int) ([]any, error)
}

// ClusterStore 多集群注册仓储。
type ClusterStore interface {
	CreateCluster(ctx context.Context, id, name, namespace, endpoint string, enabled bool) error
	GetCluster(ctx context.Context, id string) (*model.Cluster, error)
	ListClusters(ctx context.Context) ([]*model.Cluster, error)
	DeleteCluster(ctx context.Context, id string) error
}

// TrainingStore 训练任务仓储。
type TrainingStore interface {
	CreateTrainingJob(ctx context.Context, t *model.TrainingJob) error
	GetTrainingJob(ctx context.Context, id string) (*model.TrainingJob, error)
	ListTrainingJobs(ctx context.Context, phase string, limit, offset int) ([]*model.TrainingJob, error)
	ListPendingTrainingJobs(ctx context.Context, limit int) ([]*model.TrainingJob, error)
	ListCancellingTrainingJobs(ctx context.Context, limit int) ([]*model.TrainingJob, error)
	SetTrainingJobCRD(ctx context.Context, id, crdName string) error
	UpdateTrainingJobStatus(ctx context.Context, id string, to model.Phase, msg string) (bool, error)
	RequestCancelTrainingJob(ctx context.Context, id string) error
	RetryTrainingJob(ctx context.Context, id string) error
	ResetTrainingJobForAutoRetry(ctx context.Context, id string) error
	UpdateTrainingJobArtifacts(ctx context.Context, id, checkpointURI, modelName, modelVersion string) error
	CountTrainingJobsByPhase(ctx context.Context) (map[string]int, error)
	HasActiveTrainingJobsByDataset(ctx context.Context, datasetID string) (bool, error)
}

// PipelineStore 训练流水线仓储。
type PipelineStore interface {
	CreatePipeline(ctx context.Context, p *model.Pipeline) error
	GetPipeline(ctx context.Context, id string) (*model.Pipeline, error)
	ListPipelines(ctx context.Context, limit, offset int) ([]*model.Pipeline, error)
	ListActivePipelines(ctx context.Context, limit int) ([]*model.Pipeline, error)
	UpdatePipeline(ctx context.Context, p *model.Pipeline) error
	RetryPipeline(ctx context.Context, id string) error
	AddPipelineStep(ctx context.Context, pipelineID, step, phase, message string) error
	AdvancePipelineStep(ctx context.Context, p *model.Pipeline, step, phase, message string) error
	ListPipelineSteps(ctx context.Context, pipelineID string) ([]*model.PipelineStep, error)
	ListPipelineStepsBatch(ctx context.Context, pipelineIDs []string) (map[string][]*model.PipelineStep, error)
}

// InferenceStore 推理服务与调用日志仓储。
type InferenceStore interface {
	CreateInferenceService(ctx context.Context, svc *model.InferenceService) error
	GetInferenceService(ctx context.Context, id string) (*model.InferenceService, error)
	GetInferenceServiceByModel(ctx context.Context, modelName string) (*model.InferenceService, error)
	ListInferenceServices(ctx context.Context, phase string, limit, offset int) ([]*model.InferenceService, error)
	CountInferenceServicesByModelVersion(ctx context.Context, ref, modelName, version string) (int, error)
	ListActiveInferenceServices(ctx context.Context) ([]*model.InferenceService, error)
	ListPendingInferenceServices(ctx context.Context, limit int) ([]*model.InferenceService, error)
	UpdateInferenceServiceSpec(ctx context.Context, svc *model.InferenceService) error
	SetInferenceServiceCRD(ctx context.Context, id, crdName string) error
	UpdateInferenceServiceStatus(ctx context.Context, id, phase, endpoint string, ready, current int32, message string) error
	DeleteInferenceService(ctx context.Context, id string) error
	LogInferenceRequest(ctx context.Context, l *model.InferenceRequestLog) error
	ListInferenceRequestLogs(ctx context.Context, modelName string, limit int) ([]*model.InferenceRequestLog, error)
	PromptLengthDistribution(ctx context.Context, minutes int) ([]PromptLengthDistribution, error)
}

// InferenceGovernanceStore 网关治理（API Key / Usage / 评测）仓储。
type InferenceGovernanceStore interface {
	CreateInferenceAPIKey(ctx context.Context, k *model.InferenceAPIKey) error
	GetInferenceAPIKey(ctx context.Context, id string) (*model.InferenceAPIKey, error)
	GetInferenceAPIKeyByHash(ctx context.Context, hash string) (*model.InferenceAPIKey, error)
	ListInferenceAPIKeys(ctx context.Context, project string, limit int) ([]*model.InferenceAPIKey, error)
	// ListAllInferenceAPIKeys 跨项目列出 API Key，仅允许 admin 鉴权通过的业务分支调用；普通项目查询继续走 ListInferenceAPIKeys。
	ListAllInferenceAPIKeys(ctx context.Context, limit int) ([]*model.InferenceAPIKey, error)
	RevokeInferenceAPIKey(ctx context.Context, id string) error
	SetInferenceAPIKeyExpiresAt(ctx context.Context, id string, expiresAt *time.Time) error
	SaveInferenceUsage(ctx context.Context, u *model.InferenceUsage) error
	ListInferenceUsage(ctx context.Context, modelName, project string, limit int) ([]*model.InferenceUsage, error)
	// ListInferenceUsageByOwner 列出归属指定用户的用量流水（AI 助手 / Playground 等）。
	ListInferenceUsageByOwner(ctx context.Context, owner, modelName string, limit int) ([]*model.InferenceUsage, error)
	// ListAllInferenceUsage 跨项目列出用量台账，仅限 admin 未指定 project 时使用。
	ListAllInferenceUsage(ctx context.Context, modelName string, limit int) ([]*model.InferenceUsage, error)
	SummarizeInferenceUsage(ctx context.Context, project string) ([]*InferenceUsageSummary, error)
	// SummarizeAllInferenceUsage 跨项目汇总用量台账，仅限 admin 未指定 project 时使用。
	SummarizeAllInferenceUsage(ctx context.Context) ([]*InferenceUsageSummary, error)
	// SummarizeInferenceUsageByOwner 按归属用户汇总用量台账。
	SummarizeInferenceUsageByOwner(ctx context.Context, owner string) ([]*InferenceUsageSummary, error)
	CreateInferenceEvaluation(ctx context.Context, e *model.InferenceEvaluation) error
	UpdateInferenceEvaluation(ctx context.Context, e *model.InferenceEvaluation) error
	GetInferenceEvaluation(ctx context.Context, id string) (*model.InferenceEvaluation, error)
	ListInferenceEvaluations(ctx context.Context, modelName string, limit int) ([]*model.InferenceEvaluation, error)
	ListInferenceEvaluationsScoped(ctx context.Context, modelName, subject string, limit int) ([]*model.InferenceEvaluation, error)
}

// ProjectStore 多租户项目与命名空间隔离仓储。
type ProjectStore interface {
	CreateProject(ctx context.Context, p *model.Project) error
	GetProject(ctx context.Context, id string) (*model.Project, error)
	GetProjectByName(ctx context.Context, name string) (*model.Project, error)
	GetProjectByNamespace(ctx context.Context, namespace string) (*model.Project, error)
	ListProjects(ctx context.Context, limit, offset int) ([]*model.Project, error)
	ListProjectsByOwner(ctx context.Context, owner string, limit, offset int) ([]*model.Project, error)
	// ListProjectsForUser 返回用户作为 owner 或 project_members 成员可访问的项目（分页，按创建时间倒序）。
	ListProjectsForUser(ctx context.Context, username string, limit, offset int) ([]*model.Project, error)
	UpdateProject(ctx context.Context, p *model.Project) error
	DeleteProject(ctx context.Context, id string) error
	// 项目成员关系（S-05 多租户数据模型基础）
	AddProjectMember(ctx context.Context, projectID, username, role string) error
	RemoveProjectMember(ctx context.Context, projectID, username string) error
	ListProjectMembers(ctx context.Context, projectID string) ([]*model.ProjectMember, error)
	IsProjectMember(ctx context.Context, projectID, username string) (bool, error)
	// GetProjectMemberRole 返回项目成员角色（admin/developer/viewer），非成员返回 ErrNotFound。
	GetProjectMemberRole(ctx context.Context, projectID, username string) (string, error)
}

// DashboardStore 自定义仪表盘仓储。
type DashboardStore interface {
	CreateDashboard(ctx context.Context, d *model.Dashboard) error
	GetDashboard(ctx context.Context, id string) (*model.Dashboard, error)
	ListDashboards(ctx context.Context, userID string, limit, offset int) ([]*model.Dashboard, error)
	DeleteDashboard(ctx context.Context, id string) error
}

// FavoriteStore 收藏与快捷访问仓储。
type FavoriteStore interface {
	CreateFavorite(ctx context.Context, f *model.Favorite) (bool, error)
	ListFavorites(ctx context.Context, userID string, limit, offset int) ([]*model.Favorite, error)
	DeleteFavorite(ctx context.Context, userID, id string) error
}

// BatchInferenceStore 批量推理任务仓储。
type BatchInferenceStore interface {
	SaveBatchInference(ctx context.Context, b *model.BatchInference) error
	CompleteBatchInference(ctx context.Context, id, status string, results json.RawMessage) error
	GetBatchInference(ctx context.Context, id string) (*model.BatchInference, error)
}

// WebhookTemplateStore Webhook 模板库仓储。
type WebhookTemplateStore interface {
	SaveWebhookTemplate(ctx context.Context, t *model.WebhookTemplate) error
	ListWebhookTemplates(ctx context.Context) ([]*model.WebhookTemplate, error)
}

// ModelVersionStore 模型版本管理仓储。
type ModelVersionStore interface {
	CreateModelVersion(ctx context.Context, mv *model.ModelVersion) error
	GetModelVersion(ctx context.Context, id string) (*model.ModelVersion, error)
	GetModelVersionByModelAndVersion(ctx context.Context, modelName, version string) (*model.ModelVersion, error)
	GetModelVersionsByIDs(ctx context.Context, ids []string) (map[string]*model.ModelVersion, error)
	ListModelVersions(ctx context.Context, modelName string, limit, offset int) ([]*model.ModelVersion, error)
	ListModelVersionsFiltered(ctx context.Context, filter model.ModelVersionFilter) ([]*model.ModelVersion, error)
	ListModelVersionsByAblationGroup(ctx context.Context, group string, limit int) ([]*model.ModelVersion, error)
	ListAblationGroups(ctx context.Context, modelName string, limit int) ([]*model.AblationGroupSummary, error)
	ListAblationGroupsScoped(ctx context.Context, modelName, subject string, limit int) ([]*model.AblationGroupSummary, error)
	GetAblationBaseline(ctx context.Context, group string) (*model.ModelVersion, error)
	NextModelVersionNumber(ctx context.Context, modelName string) (int, error)
	UpdateModelVersionArchive(ctx context.Context, id, archivePath, sha256, status string, size int64) error
	DeleteModelVersion(ctx context.Context, id string) error
}

// ExperimentDataStore 实验数据全链路关联仓储。
type ExperimentDataStore interface {
	CreateExperimentData(ctx context.Context, ed *model.ExperimentData) error
	GetExperimentData(ctx context.Context, id string) (*model.ExperimentData, error)
	GetExperimentDataByIDs(ctx context.Context, ids []string) (map[string]*model.ExperimentData, error)
	ListExperimentData(ctx context.Context, experimenter, modelVersionID string, limit, offset int) ([]*model.ExperimentData, error)
	ListExperimentDataFiltered(ctx context.Context, filter model.ExperimentDataFilter) ([]*model.ExperimentData, error)
	FindExperimentDataByModelVersion(ctx context.Context, modelVersionID string, limit int) ([]*model.ExperimentData, error)
	NextExperimentDataNumber(ctx context.Context) (int, error)
	CreateExperimentLineage(ctx context.Context, edges []*model.ExperimentLineageEdge) error
	ListExperimentLineage(ctx context.Context, targetID string) ([]*model.ExperimentLineageEdge, error)
}

// ExportStore 导出任务仓储。
type ExportStore interface {
	SaveExportJob(ctx context.Context, ej *model.ExportJob) error
	GetExportJob(ctx context.Context, id string) (*model.ExportJob, error)
	ListExportJobs(ctx context.Context, limit, offset int) ([]*model.ExportJob, error)
	ListExportJobsScoped(ctx context.Context, subject string, limit, offset int) ([]*model.ExportJob, error)
}

// DatasetStore 数据集与版本快照仓储（内容存 MinIO，DB 只存元数据）。
type DatasetStore interface {
	CreateDataset(ctx context.Context, d *model.Dataset) error
	GetDataset(ctx context.Context, id string) (*model.Dataset, error)
	ListDatasetsScoped(ctx context.Context, subject, projectID string, limit, offset int) ([]*model.Dataset, error)
	DeleteDataset(ctx context.Context, id string) error
	CreateDatasetVersion(ctx context.Context, v *model.DatasetVersion) error
	GetDatasetVersion(ctx context.Context, datasetID, version string) (*model.DatasetVersion, error)
	ListDatasetVersions(ctx context.Context, datasetID string, limit int) ([]*model.DatasetVersion, error)
	NextDatasetVersionNumber(ctx context.Context, datasetID string) (int, error)
	UpdateDatasetLatest(ctx context.Context, datasetID, version string, rowCount int64, format string) error
	CountExperimentDataByDataset(ctx context.Context, datasetID string) (int, error)
}

// IDEStore IDE 工作空间/仓库/文件/提交/实验运行仓储。
type IDEStore interface {
	CreateWorkspace(ctx context.Context, w *model.Workspace) error
	GetWorkspace(ctx context.Context, id string) (*model.Workspace, error)
	ListWorkspaces(ctx context.Context, userID string, limit, offset int) ([]*model.Workspace, error)
	UpdateWorkspace(ctx context.Context, w *model.Workspace) error
	DeleteWorkspace(ctx context.Context, id string) error
	CreateRepository(ctx context.Context, r *model.Repository) error
	GetRepository(ctx context.Context, id string) (*model.Repository, error)
	ListRepositories(ctx context.Context, workspaceID string, limit, offset int) ([]*model.Repository, error)
	UpdateRepository(ctx context.Context, r *model.Repository) error
	DeleteRepository(ctx context.Context, id string) error
	SaveRepoFile(ctx context.Context, repoID, path, content string, isDir bool) error
	GetRepoFile(ctx context.Context, repoID, path string) (*model.RepoFile, error)
	ListRepoFiles(ctx context.Context, repoID string) ([]*model.RepoFile, error)
	DeleteRepoFile(ctx context.Context, repoID, path string) error
	MoveRepoPath(ctx context.Context, repoID, oldPath, newPath string) error
	CreateCommit(ctx context.Context, repoID, message, author string, filesChanged []map[string]any) (*model.RepoCommit, error)
	CreateCommitSnapshot(ctx context.Context, repoID, message, author string, filesChanged []map[string]any, snapshot map[string]string) (*model.RepoCommit, error)
	GetCommit(ctx context.Context, repoID, hash string) (*model.RepoCommit, error)
	ListCommits(ctx context.Context, repoID string, limit, offset int) ([]*model.RepoCommit, error)
	GetCommitDiff(ctx context.Context, repoID, hash string) ([]map[string]any, error)
	RollbackCommit(ctx context.Context, repoID, targetHash, author string) (*model.RepoCommit, error)
	SaveExperimentRun(ctx context.Context, er *model.ExperimentRun) error
	GetExperimentRun(ctx context.Context, id string) (*model.ExperimentRun, error)
	ListExperimentRuns(ctx context.Context, repoID string, limit, offset int) ([]*model.ExperimentRun, error)
	UpdateExperimentRunStatus(ctx context.Context, id, status string, result any) error
}

// Store 组合仓储接口（过渡兼容：保留给 ServiceContext；新代码按需依赖上面的领域窄接口）。
type Store interface {
	TaskStore
	CronStore
	TemplateStore
	QueueStore
	SensorStore
	AuditStore
	ClusterStore
	TrainingStore
	PipelineStore
	InferenceStore
	InferenceGovernanceStore
	ProjectStore
	DashboardStore
	FavoriteStore
	BatchInferenceStore
	WebhookTemplateStore
	ModelVersionStore
	ExperimentDataStore
	ExportStore
	IDEStore
	DatasetStore
}
