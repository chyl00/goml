// Package store 封装 PostgreSQL 访问：任务状态机的"业务真相源"。
// 设计要点：
//   - 状态转移用"带条件的 UPDATE"实现乐观锁（WHERE phase = 期望的前态）
//   - 转移 + 事件记录在同一事务里，保证状态机与时间线原子一致
//   - phase 合法性由 UPDATE 条件兜底，而不是先 SELECT 再 UPDATE（防并发双写）
package store // store 层：唯一允许写 SQL 的地方，上层只见 Store 接口

import (
	"context"       // 请求上下文：取消信号/超时透传到 SQL（WithTimeout 控制查询超时）
	"database/sql"  // database/sql：Go 标准库 SQL 接口（连接池/事务/查询）
	"encoding/json" // JSON 编解码：command/depends_on/labels 是 JSONB 列，需 Marshal/Unmarshal
	"errors"        // 哨兵错误：errors.Is 判断错误类型（ErrNotFound/ErrIllegalTransition）
	"fmt"           // 错误包装：fmt.Errorf("...: %w", err) 保留原始错误链
	"log"           // 日志：WakeDependents 失败记日志交由对账循环补偿
	"time"          // 时间处理：sql.NullTime / make_interval

	"base/internal/eventbus" // 事件发布器：状态变更后发布到 Redis Pub/Sub（对标 EventBridge）
	"base/internal/model"    // 领域模型：Task/Phase（业务视角，不依赖 IO）
	"base/internal/types"    // HTTP 契约：TemplateReq（请求体类型）
	"base/internal/util"     // 公共工具：分页归一化
)

// ErrNotFound 查询未命中（handler 据此返回 404）
var ErrNotFound = errors.New("task not found")

// ErrIllegalTransition 状态转移非法（当前 phase 与期望前态不符，并发下被改走）
var ErrIllegalTransition = errors.New("illegal phase transition")

// ErrNoSlot 并发分组名额已满（AcquireSlot 失败）
var ErrNoSlot = errors.New("no slot available")

// ErrCommitConflict commit 哈希碰撞（同 repo 下 hash 重复）
var ErrCommitConflict = errors.New("commit hash conflict")

// Store 是 PG 状态机的仓储接口（便于测试时替换为内存实现）。
// 设计：上层（logic/handler/scheduler）只见接口不见实现，依赖倒置便于单测 mock。
type Store interface {
	// Submit 幂等提交：task 已存在则直接返回既有任务，不重复创建
	// 参数：ctx → 上下文；t → 任务（ID 是幂等键，ON CONFLICT DO NOTHING 去重）
	// 返回：error
	Submit(ctx context.Context, t *model.Task) error
	// Get 按 id 查单任务：未命中返回 ErrNotFound（handler 据此返回 404）
	Get(ctx context.Context, id string) (*model.Task, error)
	// List 分页查询：phase 非空时按状态过滤，按 created_at 倒序
	List(ctx context.Context, phase string, limit, offset int) ([]*model.Task, error)
	// Transition 带条件转移：from != 当前 phase 时返回 ErrIllegalTransition（乐观锁）
	// 参数：id → 任务 id；from → 期望前态；to → 目标态；msg → 转移原因（记入 task_event）
	Transition(ctx context.Context, id string, from, to model.Phase, msg string) error
	// RequestCancel 幂等置取消标记：终态任务重复取消无副作用
	RequestCancel(ctx context.Context, id string) error
	// ListCancelRequested 列出已置取消标记但未进入终态的任务（对账循环据此收尾）
	ListCancelRequested(ctx context.Context, limit int) ([]*model.Task, error)
	// SetJobName 回写 K8s Job 名（worker 下发成功后调用，审计 + 对账定位）
	SetJobName(ctx context.Context, id string, jobName string) error
	// CountByPhase 按阶段聚合任务数（监控层采样 tasks_by_phase 指标）
	CountByPhase(ctx context.Context) (map[string]int, error)
	// SetInitialPhase 提交后立即置初始态：依赖未满足→Blocked，否则保持 Pending
	SetInitialPhase(ctx context.Context, id string, depsMet bool, hasConcurrencyGroup bool, limit int) error
	// AcquireSlot 尝试占用并发分组名额：成功返回 true，名额满返回 false
	// 参数：group → 并发分组名；limit → 分组上限（running < limit 才 +1）
	AcquireSlot(ctx context.Context, group string, limit, count int) (bool, error)
	// ReleaseSlot 释放并发分组名额（与 AcquireSlot 配对，任务完成时调用）
	ReleaseSlot(ctx context.Context, group string, count int) error
	// Complete 任务完成（终态）：同事务释放 slot + 唤醒依赖此任务的下游
	// 与 Transition 的区别：Complete 额外处理并发计数和 DAG 唤醒
	Complete(ctx context.Context, id string, to model.Phase, msg string) error
	// WakeDependents 查询 depends_on 包含 id 的 Blocked 任务，逐个检查依赖是否满足
	WakeDependents(ctx context.Context, id string) error
	// CheckDeps 检查指定任务的 depends_on 是否全部 Succeeded（缺失 id 视为未满足）
	CheckDeps(ctx context.Context, id string) (bool, error)
	// Stats 按 phase 计数 + 按 concurrency_group 统计 running 数
	Stats(ctx context.Context) (map[string]any, error)
	// SubmitArray 数组作业：一次创建 N 个 task，id = baseId-{index}（对标 AWS Batch array jobs）
	SubmitArray(ctx context.Context, baseID string, t *model.Task, arraySize int) ([]*model.Task, error)
	// CleanupTerminal 清理终态超时任务（terminal_at < now - TTL），返回清理数量
	CleanupTerminal(ctx context.Context, ttlHours int) (int, error)
	// ListFailed 列出 Failed 任务（重试退避用，按 updated_at 升序）
	ListFailed(ctx context.Context, limit int) ([]*model.Task, error)
	// RetryFailed 将 Failed 任务重置为 Pending 并清空 job_name（退避到期后重新派发）
	// attempt 保留累计，供调用方判断是否已达 BackoffLimit
	RetryFailed(ctx context.Context, id string) error
	// SetPublisher 注入事件发布器（main 组装时调用，对标 EventBridge）
	SetPublisher(p *eventbus.Publisher)
	// ---- Cron 定时任务（第一梯队-1，对标 Argo Workflows CronWorkflows）----
	// CreateCronJob 幂等创建定时任务：id/name/expression(cron 表达式)/spec(JSON)
	CreateCronJob(ctx context.Context, id, name, expression string, spec any) error
	GetCronJob(ctx context.Context, id string) (any, error)    // 按 id 查
	ListCronJobs(ctx context.Context) ([]any, error)           // 列出全部
	DeleteCronJob(ctx context.Context, id string) error        // 删除
	ListDueCronJobs(ctx context.Context) ([]any, error)        // 列出到期应触发的（enabled 且本分钟未触发）
	UpdateCronJobLastRun(ctx context.Context, id string) error // 更新 last_run_at（防同分钟重复触发）
	// ---- 任务模板（第一梯队-2，对标 Argo Workflows WorkflowTemplate）----
	CreateTemplate(ctx context.Context, t any) error // t 是 *types.TemplateReq
	GetTemplate(ctx context.Context, id string) (any, error)
	ListTemplates(ctx context.Context) ([]any, error)
	DeleteTemplate(ctx context.Context, id string) error
	// ---- 层级队列（第二梯队-8，对标 Kueue ClusterQueue）----
	CreateQueue(ctx context.Context, id, name, parentID string, quota int) error // parentID 空 = 根队列
	GetQueue(ctx context.Context, id string) (any, error)
	ListQueues(ctx context.Context) ([]any, error)
	DeleteQueue(ctx context.Context, id string) error
	// ---- Sensors（第二梯队-9，对标 Argo Sensors）----
	CreateSensor(ctx context.Context, id, name, typ, source string, spec any) error // typ=http，source=轮询 URL
	ListSensors(ctx context.Context) ([]any, error)
	DeleteSensor(ctx context.Context, id string) error
	UpdateSensorLastCheck(ctx context.Context, id string) error // 更新 last_check 时间戳
	// ---- 审计日志（第三梯队-15，对标 CloudTrail）----
	CreateAuditLog(ctx context.Context, actor, action, resource, resourceID string, detail any, ip string) error
	ListAuditLogs(ctx context.Context, resource, resourceID string, limit int) ([]any, error)
	// ---- 多集群（第三梯队-11，对标 K8s Federation）----
	CreateCluster(ctx context.Context, id, name, namespace, endpoint string, enabled bool) error
	GetCluster(ctx context.Context, id string) (any, error)
	ListClusters(ctx context.Context) ([]any, error)
	DeleteCluster(ctx context.Context, id string) error
	// ---- 阶段 B：训练任务（TrainingJob 状态机）----
	CreateTrainingJob(ctx context.Context, t *model.TrainingJob) error
	GetTrainingJob(ctx context.Context, id string) (*model.TrainingJob, error)
	ListTrainingJobs(ctx context.Context, phase string, limit, offset int) ([]*model.TrainingJob, error)
	ListPendingTrainingJobs(ctx context.Context, limit int) ([]*model.TrainingJob, error)
	SetTrainingJobCRD(ctx context.Context, id, crdName string) error
	UpdateTrainingJobStatus(ctx context.Context, id string, to model.Phase, msg string) (bool, error)
	RequestCancelTrainingJob(ctx context.Context, id string) error
	RetryTrainingJob(ctx context.Context, id string) error
	ResetTrainingJobForAutoRetry(ctx context.Context, id string) error
	UpdateTrainingJobArtifacts(ctx context.Context, id, checkpointURI, modelName, modelVersion string) error
	CountTrainingJobsByPhase(ctx context.Context) (map[string]int, error)
	// ---- 阶段 B4：训练流水线（数据准备 → 训练 → 评估 → 注册）----
	CreatePipeline(ctx context.Context, p *model.Pipeline) error
	GetPipeline(ctx context.Context, id string) (*model.Pipeline, error)
	ListPipelines(ctx context.Context, limit, offset int) ([]*model.Pipeline, error)
	ListActivePipelines(ctx context.Context, limit int) ([]*model.Pipeline, error)
	UpdatePipeline(ctx context.Context, p *model.Pipeline) error
	RetryPipeline(ctx context.Context, id string) error
	AddPipelineStep(ctx context.Context, pipelineID, step, phase, message string) error
	// AdvancePipelineStep 原子推进：步骤事件 + 流水线状态同事务写入
	AdvancePipelineStep(ctx context.Context, p *model.Pipeline, step, phase, message string) error
	ListPipelineSteps(ctx context.Context, pipelineID string) ([]*model.PipelineStep, error)
	// ---- 阶段 C：推理服务（InferenceService CRD + 网关）----
	CreateInferenceService(ctx context.Context, svc *model.InferenceService) error
	GetInferenceService(ctx context.Context, id string) (*model.InferenceService, error)
	GetInferenceServiceByModel(ctx context.Context, modelName string) (*model.InferenceService, error)
	ListInferenceServices(ctx context.Context, phase string, limit, offset int) ([]*model.InferenceService, error)
	ListActiveInferenceServices(ctx context.Context) ([]*model.InferenceService, error)
	ListPendingInferenceServices(ctx context.Context, limit int) ([]*model.InferenceService, error)
	UpdateInferenceServiceSpec(ctx context.Context, svc *model.InferenceService) error
	SetInferenceServiceCRD(ctx context.Context, id, crdName string) error
	UpdateInferenceServiceStatus(ctx context.Context, id, phase, endpoint string, ready, current int32, message string) error
	DeleteInferenceService(ctx context.Context, id string) error
	LogInferenceRequest(ctx context.Context, l *model.InferenceRequestLog) error
	ListInferenceRequestLogs(ctx context.Context, modelName string, limit int) ([]*model.InferenceRequestLog, error)
	PromptLengthDistribution(ctx context.Context, minutes int) ([]PromptLengthDistribution, error)
	// ---- 阶段 C 优化：网关治理（API Key / Usage / 评测）----
	CreateInferenceAPIKey(ctx context.Context, k *model.InferenceAPIKey) error
	GetInferenceAPIKey(ctx context.Context, id string) (*model.InferenceAPIKey, error)
	GetInferenceAPIKeyByHash(ctx context.Context, hash string) (*model.InferenceAPIKey, error)
	ListInferenceAPIKeys(ctx context.Context, project string, limit int) ([]*model.InferenceAPIKey, error)
	RevokeInferenceAPIKey(ctx context.Context, id string) error
	SaveInferenceUsage(ctx context.Context, u *model.InferenceUsage) error
	ListInferenceUsage(ctx context.Context, modelName, project string, limit int) ([]*model.InferenceUsage, error)
	SummarizeInferenceUsage(ctx context.Context, project string) ([]*InferenceUsageSummary, error)
	CreateInferenceEvaluation(ctx context.Context, e *model.InferenceEvaluation) error
	UpdateInferenceEvaluation(ctx context.Context, e *model.InferenceEvaluation) error
	GetInferenceEvaluation(ctx context.Context, id string) (*model.InferenceEvaluation, error)
	ListInferenceEvaluations(ctx context.Context, modelName string, limit int) ([]*model.InferenceEvaluation, error)
	// ---- 多租户命名空间隔离 ----
	CreateProject(ctx context.Context, p *model.Project) error
	GetProject(ctx context.Context, id string) (*model.Project, error)
	GetProjectByName(ctx context.Context, name string) (*model.Project, error)
	ListProjects(ctx context.Context, limit, offset int) ([]*model.Project, error)
	UpdateProject(ctx context.Context, p *model.Project) error
	DeleteProject(ctx context.Context, id string) error
	// ---- F9：自定义仪表盘（对标 Grafana Dashboard）----
	CreateDashboard(ctx context.Context, d *model.Dashboard) error
	GetDashboard(ctx context.Context, id string) (*model.Dashboard, error)
	ListDashboards(ctx context.Context, userID string, limit, offset int) ([]*model.Dashboard, error)
	DeleteDashboard(ctx context.Context, id string) error
	// ---- F12：收藏与快捷访问（对标 Grafana 收藏夹）----
	CreateFavorite(ctx context.Context, f *model.Favorite) (bool, error)
	ListFavorites(ctx context.Context, userID string, limit, offset int) ([]*model.Favorite, error)
	DeleteFavorite(ctx context.Context, userID, id string) error
	// ---- F5：批量推理 API ----
	SaveBatchInference(ctx context.Context, b *model.BatchInference) error
	GetBatchInference(ctx context.Context, id string) (*model.BatchInference, error)
	// ---- F11：Webhook 模板库 ----
	SaveWebhookTemplate(ctx context.Context, t *model.WebhookTemplate) error
	ListWebhookTemplates(ctx context.Context) ([]*model.WebhookTemplate, error)
	// ---- M1：模型版本管理（消融实验/变量控制）----
	CreateModelVersion(ctx context.Context, mv *model.ModelVersion) error
	GetModelVersion(ctx context.Context, id string) (*model.ModelVersion, error)
	ListModelVersions(ctx context.Context, modelName string, limit, offset int) ([]*model.ModelVersion, error)
	ListModelVersionsByAblationGroup(ctx context.Context, group string, limit int) ([]*model.ModelVersion, error)
	// ---- M2：实验数据全链路关联 ----
	CreateExperimentData(ctx context.Context, ed *model.ExperimentData) error
	GetExperimentData(ctx context.Context, id string) (*model.ExperimentData, error)
	ListExperimentData(ctx context.Context, experimenter, modelVersionID string, limit, offset int) ([]*model.ExperimentData, error)
	FindExperimentDataByModelVersion(ctx context.Context, modelVersionID string, limit int) ([]*model.ExperimentData, error)
	// ---- M3：导出任务 ----
	SaveExportJob(ctx context.Context, ej *model.ExportJob) error
	GetExportJob(ctx context.Context, id string) (*model.ExportJob, error)
	ListExportJobs(ctx context.Context, limit, offset int) ([]*model.ExportJob, error)
	// ---- IDE：工作空间 ----
	CreateWorkspace(ctx context.Context, w *model.Workspace) error
	GetWorkspace(ctx context.Context, id string) (*model.Workspace, error)
	ListWorkspaces(ctx context.Context, userID string, limit, offset int) ([]*model.Workspace, error)
	UpdateWorkspace(ctx context.Context, w *model.Workspace) error
	DeleteWorkspace(ctx context.Context, id string) error
	// ---- IDE：仓库 ----
	CreateRepository(ctx context.Context, r *model.Repository) error
	GetRepository(ctx context.Context, id string) (*model.Repository, error)
	ListRepositories(ctx context.Context, workspaceID string, limit, offset int) ([]*model.Repository, error)
	DeleteRepository(ctx context.Context, id string) error
	// ---- IDE：文件 ----
	SaveRepoFile(ctx context.Context, repoID, path, content string, isDir bool) error
	GetRepoFile(ctx context.Context, repoID, path string) (*model.RepoFile, error)
	ListRepoFiles(ctx context.Context, repoID string) ([]*model.RepoFile, error)
	DeleteRepoFile(ctx context.Context, repoID, path string) error
	// ---- IDE：版本控制 ----
	CreateCommit(ctx context.Context, repoID, message, author string, filesChanged []map[string]any) (*model.RepoCommit, error)
	GetCommit(ctx context.Context, repoID, hash string) (*model.RepoCommit, error)
	ListCommits(ctx context.Context, repoID string, limit, offset int) ([]*model.RepoCommit, error)
	GetCommitDiff(ctx context.Context, repoID, hash string) ([]map[string]any, error)
	// ---- IDE：实验运行 ----
	SaveExperimentRun(ctx context.Context, er *model.ExperimentRun) error
	GetExperimentRun(ctx context.Context, id string) (*model.ExperimentRun, error)
	ListExperimentRuns(ctx context.Context, repoID string, limit, offset int) ([]*model.ExperimentRun, error)
	UpdateExperimentRunStatus(ctx context.Context, id, status string, result any) error
}

// pgStore 是 Store 的 PG 实现
type pgStore struct {
	db        *sql.DB             // 共享连接池（由 main 注入）
	publisher *eventbus.Publisher // 事件发布器（nil = 不发布，对标 EventBridge）
}

// New 创建 Store（db 需已执行 migrations/001_init.sql + 002_extensions.sql）
func New(db *sql.DB) Store { return &pgStore{db: db} } // 返回接口：隐藏实现

// SetPublisher 注入事件发布器（main 组装时调用，对标 EventBridge 事件总线）
func (s *pgStore) SetPublisher(p *eventbus.Publisher) { s.publisher = p }

// taskColumns SELECT 列清单（顺序与 rowToTask 的 Scan 严格对应）
const taskColumns = `id, uid, job_name, queue_id, phase, attempt, message, priority, depends_on, image,
	command, timeout_seconds, backoff_limit, concurrency_group, spot,
	webhook_url, labels, gang_size, resources,
	cancel_requested, submitter, created_at, updated_at`

// rowToTask 把一行 PG 记录扫描到领域模型（row/rows 共用）。
// sc 参数用 Scan 接口：sql.Row 与 sql.Rows 都满足（duck typing，避免重复扫描代码）。
// 设计：JSONB 列（command/depends_on/labels/resources）扫描为 []byte 后 Unmarshal；
//
//	NULL 列（uid/job_name/queue_id/webhook_url/gang_size）用 sql.Null* 类型安全接收。
func (s *pgStore) rowToTask(sc interface{ Scan(...any) error }) (*model.Task, error) {
	var t model.Task
	var cmd, deps, labelsJSON, resourcesJSON []byte // JSONB 列扫描为 []byte 再 Unmarshal
	var uid, jobName, queueID sql.NullString        // NullString：NULL → Valid=false，非 NULL → Valid=true
	var webhookURL sql.NullString                   // webhook_url 可为 NULL（空 = 不回调）
	var gangSize sql.NullInt64                      // gang_size 可为 NULL（NULL = 非 Gang 任务）
	err := sc.Scan(
		&t.ID, &uid, &jobName, &queueID, &t.Phase, &t.Attempt, &t.Message, &t.Priority, &deps, &t.Image, // 基础字段
		&cmd, &t.TimeoutSeconds, &t.BackoffLimit, &t.ConcurrencyGroup, &t.Spot, // spec 快照
		&webhookURL, &labelsJSON, &gangSize, &resourcesJSON, // 第一梯队-3/4 + 第二梯队-6 + 第三梯队-12
		&t.CancelRequested, &t.Submitter, &t.CreatedAt, &t.UpdatedAt, // 审计字段
	)
	if err != nil {
		return nil, err
	}
	// Null* → 具体类型转换（Valid=false 时取零值空串）
	t.UID = uid.String
	t.JobName = jobName.String
	t.QueueID = queueID.String
	t.CallbackURL = webhookURL.String
	if gangSize.Valid { // gang_size 非 NULL 时转 int
		t.GangSize = int(gangSize.Int64)
	}
	// JSONB → Go 结构体（空数组跳过，避免 Unmarshal 空 []byte 报错）
	if len(cmd) > 0 {
		if err := json.Unmarshal(cmd, &t.Command); err != nil {
			log.Printf("unmarshal command: %v", err)
		}
	}
	if len(deps) > 0 {
		if err := json.Unmarshal(deps, &t.DependsOn); err != nil {
			log.Printf("unmarshal depends_on: %v", err)
		}
	}
	if len(labelsJSON) > 0 {
		if err := json.Unmarshal(labelsJSON, &t.Labels); err != nil {
			log.Printf("unmarshal labels: %v", err)
		}
	}
	if len(resourcesJSON) > 0 {
		if err := json.Unmarshal(resourcesJSON, &t.Resources); err != nil {
			log.Printf("unmarshal resources: %v", err)
		}
	}
	return &t, nil
}

// Submit 幂等提交：同一 id 重复提交直接返回既有任务（幂等性的落地点）。
// 实现：INSERT ... ON CONFLICT (id) DO NOTHING —— id 冲突时静默跳过，不报错。
// 参数：ctx → 上下文；t → 任务（ID 是幂等键，客户端生成）
// 返回：error（SQL 执行失败时；重复提交不算错误）
func (s *pgStore) Submit(ctx context.Context, t *model.Task) error {
	// JSONB 列需 Marshal 成 JSON 字符串存入 PG（command/depends_on/labels/resources）
	cmd, _ := json.Marshal(t.Command)
	deps, _ := json.Marshal(t.DependsOn)
	labelsJSON, _ := json.Marshal(t.Labels)
	resourcesJSON, _ := json.Marshal(t.Resources)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO task (id, phase, attempt, image, command, timeout_seconds,
		                 backoff_limit, concurrency_group, submitter,
		                 priority, depends_on, spot, webhook_url, labels, gang_size, resources, queue_id)
		VALUES ($1, 'Pending', 0, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
		ON CONFLICT (id) DO NOTHING`,
		t.ID, t.Image, cmd, t.TimeoutSeconds, t.BackoffLimit,
		t.ConcurrencyGroup, t.Submitter, t.Priority, deps, t.Spot,
		t.CallbackURL, labelsJSON, t.GangSize, resourcesJSON, t.QueueID)
	if err != nil {
		return fmt.Errorf("insert task: %w", err)
	}
	return nil
}

// Get 按 id 查单任务（handler 幂等快速路径与详情查询共用）
func (s *pgStore) Get(ctx context.Context, id string) (*model.Task, error) {
	row := s.db.QueryRowContext(ctx, // QueryRow：单行查询的便捷封装
		`SELECT `+taskColumns+` FROM task WHERE id = $1`, id)
	t, err := s.rowToTask(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound // 转换哨兵错误：handler 只认 ErrNotFound
	}
	return t, err
}

// List 分页查询：phase 非空时按状态过滤，按创建时间倒序
func (s *pgStore) List(ctx context.Context, phase string, limit, offset int) ([]*model.Task, error) {
	limit = util.NormalizeListLimit(limit)
	if offset < 0 {
		offset = 0
	}
	q := `SELECT ` + taskColumns + ` FROM task` // 基础查询
	args := []any{}
	if phase != "" { // 动态拼 WHERE（phase 来自 handler 已收敛，直接拼接安全）
		q += ` WHERE phase = $1`
		args = append(args, phase)
	}
	q += ` ORDER BY created_at DESC LIMIT $` + fmt.Sprint(len(args)+1) + ` OFFSET $` + fmt.Sprint(len(args)+2)
	args = append(args, limit, offset)
	rows, err := s.db.QueryContext(ctx, q, args...) // 多行查询
	if err != nil {
		return nil, err
	}
	defer rows.Close() // 释放连接回池（必须，否则池耗尽）
	var out []*model.Task
	for rows.Next() { // 逐行扫描
		t, err := s.rowToTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err() // rows.Next 结束后的错误（网络中断等）必须检查
}

// Transition 带条件转移：UPDATE 的 WHERE 就是乐观锁——
// 影响行数=0 说明 phase 已被并发请求改走，转移作废（重读重试或报错）。
func (s *pgStore) Transition(ctx context.Context, id string, from, to model.Phase, msg string) error {
	tx, err := s.db.BeginTx(ctx, nil) // 开事务：状态更新与事件记录原子绑定
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // Commit 成功后 Rollback 是无害 no-op

	// 状态机闸门：终态不可复活 + 转移合法性校验（与 Complete 一致）。
	// 仅靠 WHERE phase=$4 乐观锁不足以防"复活终态任务"或走非法转移路径。
	if from.IsTerminal() {
		return ErrIllegalTransition
	}
	if !model.IsValidTransition(from, to) {
		return ErrIllegalTransition
	}

	// CASE WHEN Failed THEN attempt+1：只有失败才累计尝试次数（重试语义）
	res, err := tx.ExecContext(ctx, `
		UPDATE task
		SET phase = $2, message = $3,
		    attempt = CASE WHEN $2 = 'Failed' THEN attempt + 1 ELSE attempt END,
		    updated_at = now(),
		    terminal_at = CASE WHEN $2 IN ('Succeeded','Failed','Cancelled','TimedOut')
		                      THEN now() ELSE terminal_at END
		WHERE id = $1 AND phase = $4`,
		id, string(to), msg, string(from)) // $4 = from：前态守卫（乐观锁核心）
	if err != nil {
		return err
	}
	n, err := res.RowsAffected() // 受影响行数：乐观锁的判据
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrIllegalTransition // 前态不匹配：并发下别人先改了，转移作废
	}
	// 事件表与状态更新同事务：时间线与状态机永远一致（排障靠它还原）
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO task_event (task_id, from_phase, to_phase, reason)
		VALUES ($1, $2, $3, $4)`,
		id, string(from), string(to), msg); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// 事件发布（对标 EventBridge）：状态变更后发布到 Redis Pub/Sub
	if s.publisher != nil {
		s.publisher.Publish(ctx, id, string(from), string(to), msg)
	}
	return nil
}

// SetJobName 回写 K8s Job 名：只在任务尚未下发过时写入（幂等防覆盖）
func (s *pgStore) SetJobName(ctx context.Context, id string, jobName string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE task SET job_name = $2, updated_at = now()
		WHERE id = $1 AND job_name IS NULL`,
		id, jobName)
	if err != nil {
		return fmt.Errorf("set job name: %w", err)
	}
	return nil
}

// CountByPhase 按 phase 聚合任务数：一条 GROUP BY SQL，监控面板的核心输入
func (s *pgStore) CountByPhase(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT phase, count(*) FROM task GROUP BY phase`)
	if err != nil {
		return nil, fmt.Errorf("count by phase: %w", err)
	}
	defer rows.Close() // 释放连接回池
	out := make(map[string]int)
	for rows.Next() {
		var phase string
		var n int
		if err := rows.Scan(&phase, &n); err != nil {
			return nil, err
		}
		out[phase] = n
	}
	return out, rows.Err() // Next 结束后的错误必须检查
}

// RequestCancel 幂等置取消标记：Pending 可直接取消为终态，
// Running 由 Controller 侧感知标记后收尾（阶段 2 补 K8s 联动）。
func (s *pgStore) RequestCancel(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // 同上

	// 终态守卫：已进入终态的任务不再更新（幂等：重复取消无副作用）
	// 真正的状态转移由对账循环 ListCancelRequested 收尾（并清理 K8s 资源、释放名额）
	if _, err := tx.ExecContext(ctx, `
		UPDATE task SET cancel_requested = TRUE, updated_at = now()
		WHERE id = $1 AND phase NOT IN ('Succeeded','Failed','Cancelled','TimedOut')`,
		id); err != nil {
		return err
	}
	return tx.Commit()
}

// ListCancelRequested 列出已请求取消但尚未进入终态的任务（对账/派发循环收尾用）。
func (s *pgStore) ListCancelRequested(ctx context.Context, limit int) ([]*model.Task, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+taskColumns+` FROM task
		WHERE cancel_requested = TRUE
		  AND phase NOT IN ('Succeeded','Failed','Cancelled','TimedOut')
		ORDER BY updated_at ASC LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list cancel requested: %w", err)
	}
	defer rows.Close()
	var out []*model.Task
	for rows.Next() {
		t, err := s.rowToTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SetInitialPhase 提交后立即置初始态：
//   - 依赖未满足（depsMet=false）→ Blocked
//   - 有并发分组且名额满 → Queued（调用方先 AcquireSlot 失败再调）
//   - 否则保持 Pending（调度器后续处理）
func (s *pgStore) SetInitialPhase(ctx context.Context, id string, depsMet bool, hasConcurrencyGroup bool, _ int) error {
	// 没有依赖或依赖已满足，且无并发限制 → 保持 Pending，不操作
	if depsMet && !hasConcurrencyGroup {
		return nil
	}
	var to model.Phase
	if !depsMet {
		to = model.PhaseBlocked // 依赖未满足：阻塞等待上游
	} else {
		to = model.PhaseQueued // 依赖满足但有并发限制：排队等名额
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE task SET phase = $2, updated_at = now()
		WHERE id = $1 AND phase = 'Pending'`,
		id, string(to))
	return err
}

// AcquireSlot 尝试占用并发分组名额：
//   - 先 INSERT ON CONFLICT DO NOTHING 确保 counter 行存在
//   - 再 UPDATE concurrency_counter SET running = running + 1 WHERE running < limit
//   - 影响行数 0 = 名额已满，返回 false
func (s *pgStore) AcquireSlot(ctx context.Context, group string, limit, count int) (bool, error) {
	if group == "" || count <= 0 {
		return true, nil // 无分组或零需求：不受限
	}
	if count > limit {
		count = limit // 需求超上限不可能满足，直接按上限判定
	}
	// 确保 counter 行存在（并发下多请求同时 INSERT，ON CONFLICT 保证不报错）
	_, _ = s.db.ExecContext(ctx, `
		INSERT INTO concurrency_counter (concurrency_group, running)
		VALUES ($1, 0)
		ON CONFLICT (concurrency_group) DO NOTHING`, group)

	// 条件 UPDATE：running + count <= limit 才加 count，影响行数 0 = 名额不足。
	// gang 任务（count=GangSize）必须一次拿全，否则破坏"全有或全无"语义。
	res, err := s.db.ExecContext(ctx, `
		UPDATE concurrency_counter
		SET running = running + $2
		WHERE concurrency_group = $1 AND running + $2 <= $3`,
		group, count, limit)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil // n>0 = 拿到全部名额
}

// ReleaseSlot 释放并发分组名额（与 AcquireSlot 配对，count 与获取时一致）
func (s *pgStore) ReleaseSlot(ctx context.Context, group string, count int) error {
	if group == "" || count <= 0 {
		return nil // 无分组或零需求：无需释放
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE concurrency_counter
		SET running = running - $2
		WHERE concurrency_group = $1 AND running >= $2`,
		group, count)
	return err
}

// Complete 任务完成（终态）：同事务释放 slot + 唤醒依赖此任务的下游。
// 与 Transition 的区别：Complete 额外处理并发计数和 DAG 唤醒。
func (s *pgStore) Complete(ctx context.Context, id string, to model.Phase, msg string) error {
	t, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if t.Phase != model.PhaseRunning {
		return ErrIllegalTransition // 只有 Running 能完成
	}
	if !model.IsValidTransition(t.Phase, to) {
		return ErrIllegalTransition // 业务闸门
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	// 1. 状态转移
	res, err := tx.ExecContext(ctx, `
		UPDATE task
		SET phase = $2, message = $3,
		    attempt = CASE WHEN $2 = 'Failed' THEN attempt + 1 ELSE attempt END,
		    updated_at = now(),
		    terminal_at = CASE WHEN $2 IN ('Succeeded','Failed','Cancelled','TimedOut')
		                      THEN now() ELSE terminal_at END
		WHERE id = $1 AND phase = 'Running'`,
		id, string(to), msg)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrIllegalTransition // 并发下 phase 已被改走
	}

	// 2. 事件记录
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO task_event (task_id, from_phase, to_phase, reason)
		VALUES ($1, 'Running', $2, $3)`,
		id, string(to), msg); err != nil {
		return err
	}

	// 3. 释放并发名额（同事务，保证计数不漂移）。
	// gang 任务获取时占 GangSize 席，必须按 GangSize 释放，否则计数永久漂移。
	if t.ConcurrencyGroup != "" {
		release := 1
		if t.GangSize > 1 {
			release = t.GangSize
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE concurrency_counter
			SET running = running - $2
			WHERE concurrency_group = $1 AND running >= $2`,
			t.ConcurrencyGroup, release); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}

	// 4. 唤醒下游（commit 后 best-effort，失败记日志交由对账循环补偿）
	if err := s.WakeDependents(ctx, id); err != nil {
		log.Printf("task complete %s: wake dependents: %v", id, err)
	}
	// 5. 事件发布（对标 EventBridge）
	if s.publisher != nil {
		s.publisher.Publish(ctx, id, "Running", string(to), msg)
	}
	return nil
}

// WakeDependents 查询 depends_on 包含 id 的 Blocked 任务，逐个检查依赖是否满足。
// 依赖满足的任务：根据并发分组情况进入 Queued 或 Running。
func (s *pgStore) WakeDependents(ctx context.Context, id string) error {
	// 反查：哪些 Blocked 任务的 depends_on 数组包含 id
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, depends_on, concurrency_group FROM task
		WHERE phase = 'Blocked' AND depends_on ? $1`,
		id)
	if err != nil {
		return fmt.Errorf("wake dependents: %w", err)
	}
	defer rows.Close()

	type blockedTask struct {
		ID               string
		DependsOn        []string
		ConcurrencyGroup string
	}
	var toWake []blockedTask
	for rows.Next() {
		var bt blockedTask
		var deps []byte
		if err := rows.Scan(&bt.ID, &deps, &bt.ConcurrencyGroup); err != nil {
			return err
		}
		_ = json.Unmarshal(deps, &bt.DependsOn)
		toWake = append(toWake, bt)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	// 逐个检查依赖是否全部满足，事务内批量推进（防部分成功 + 补事件记录）
	var wakeErrs []error
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	for _, bt := range toWake {
		allMet, err := s.CheckDeps(ctx, bt.ID)
		if err != nil || !allMet {
			continue // 依赖还没全满足，跳过
		}
		// 依赖满足：尝试推进
		var toPhase = model.PhaseQueued
		if bt.ConcurrencyGroup == "" {
			toPhase = model.PhaseRunning
		}
		res, err := tx.ExecContext(ctx, `
			UPDATE task SET phase = $2, updated_at = now()
			WHERE id = $1 AND phase = 'Blocked'`, bt.ID, string(toPhase))
		if err != nil {
			wakeErrs = append(wakeErrs, fmt.Errorf("wake %s: %w", bt.ID, err))
			continue
		}
		if n, _ := res.RowsAffected(); n > 0 {
			// 补事件记录（保持"转移 + 事件"不变量）
			_, _ = tx.ExecContext(ctx, `
				INSERT INTO task_event (task_id, from_phase, to_phase, reason)
				VALUES ($1, 'Blocked', $2, 'dependencies satisfied')`, bt.ID, string(toPhase))
		}
	}
	if len(wakeErrs) > 0 {
		return fmt.Errorf("wake dependents: %d failures: %v", len(wakeErrs), wakeErrs)
	}
	return tx.Commit()
}

// CheckDeps 检查指定任务的 depends_on 是否全部 Succeeded。
// 缺失的 id（上游还没提交）视为未满足。
func (s *pgStore) CheckDeps(ctx context.Context, id string) (bool, error) {
	t, err := s.Get(ctx, id)
	if err != nil {
		return false, err
	}
	if len(t.DependsOn) == 0 {
		return true, nil // 无依赖：满足
	}
	for _, depID := range t.DependsOn {
		dep, err := s.Get(ctx, depID)
		if err != nil || dep.Phase != model.PhaseSucceeded {
			return false, nil // 上游不存在或未成功：未满足
		}
	}
	return true, nil // 全部上游 Succeeded
}

// Stats 按 phase 计数 + 按 concurrency_group 统计 running 数
func (s *pgStore) Stats(ctx context.Context) (map[string]any, error) {
	// phase 计数
	phaseCounts, err := s.CountByPhase(ctx)
	if err != nil {
		return nil, fmt.Errorf("stats: count by phase: %w", err)
	}
	// 各分组 running 数
	rows, err := s.db.QueryContext(ctx, `
		SELECT concurrency_group, running FROM concurrency_counter WHERE running > 0`)
	if err != nil {
		return nil, fmt.Errorf("stats: running by group: %w", err)
	}
	defer rows.Close()
	runningByGroup := make(map[string]int)
	for rows.Next() {
		var group string
		var n int
		if err := rows.Scan(&group, &n); err != nil {
			return nil, err
		}
		runningByGroup[group] = n
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return map[string]any{
		"byPhase":        phaseCounts,
		"runningByGroup": runningByGroup,
	}, nil
}

// Ping 供 main 做启动健康检查
func (s *pgStore) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

// SubmitArray 数组作业：一次创建 N 个 task，id = baseId-{index}（对标 AWS Batch array jobs）。
// 返回创建的全部任务（已落 PG）。
func (s *pgStore) SubmitArray(ctx context.Context, baseID string, t *model.Task, arraySize int) ([]*model.Task, error) {
	if arraySize <= 0 {
		arraySize = 1
	}
	if arraySize > 10000 { // AWS Batch 上限 10,000
		arraySize = 10000
	}
	var out []*model.Task
	for i := 0; i < arraySize; i++ {
		taskID := fmt.Sprintf("%s-%d", baseID, i) // 数组索引：baseId-0, baseId-1, ...
		task := &model.Task{
			ID: taskID, Image: t.Image, Command: t.Command,
			TimeoutSeconds: t.TimeoutSeconds, BackoffLimit: t.BackoffLimit,
			ConcurrencyGroup: t.ConcurrencyGroup, Submitter: t.Submitter,
			Priority: t.Priority, DependsOn: t.DependsOn, Spot: t.Spot,
			CallbackURL: t.CallbackURL, Labels: t.Labels, GangSize: t.GangSize,
			Resources: t.Resources,
			Phase:     model.PhasePending,
		}
		if err := s.Submit(ctx, task); err != nil {
			return out, err // 某个失败即返回已创建的（部分成功）
		}
		// 初始态路由（与 Submit 一致）
		depsMet := len(task.DependsOn) == 0
		if len(task.DependsOn) > 0 {
			if allMet, err := s.CheckDeps(ctx, task.ID); err == nil {
				depsMet = allMet
			}
		}
		hasConc := task.ConcurrencyGroup != ""
		if err := s.SetInitialPhase(ctx, task.ID, depsMet, hasConc, 0); err != nil {
			log.Printf("set initial phase for array task %s: %v", task.ID, err)
		}
		// 回读拿全字段
		if created, err := s.Get(ctx, taskID); err == nil {
			out = append(out, created)
		}
	}
	return out, nil
}

// CleanupTerminal 清理终态超时任务：terminal_at < now - TTL 的任务从 task 表删除。
// task_event 表保留（审计追溯）。
func (s *pgStore) CleanupTerminal(ctx context.Context, ttlHours int) (int, error) {
	if ttlHours <= 0 {
		ttlHours = 24 // 默认 24h
	}
	// 先删 task_event（FK 约束），再删 task，避免 FK 违规
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("cleanup terminal: begin tx: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck //nolint:errcheck
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM task_event WHERE task_id IN (
			SELECT id FROM task
			WHERE phase IN ('Succeeded','Failed','Cancelled','TimedOut')
			  AND terminal_at < now() - make_interval(hours => $1)
		)`, ttlHours); err != nil {
		return 0, fmt.Errorf("cleanup terminal: delete events: %w", err)
	}
	res, err := tx.ExecContext(ctx, `
		DELETE FROM task
		WHERE phase IN ('Succeeded','Failed','Cancelled','TimedOut')
		  AND terminal_at < now() - make_interval(hours => $1)`,
		ttlHours)
	if err != nil {
		return 0, fmt.Errorf("cleanup terminal: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("cleanup terminal: commit: %w", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// ListFailed 列出 Failed 任务（重试退避用，按 updated_at 升序）
func (s *pgStore) ListFailed(ctx context.Context, limit int) ([]*model.Task, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+taskColumns+` FROM task WHERE phase = 'Failed'
		ORDER BY updated_at ASC LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list failed: %w", err)
	}
	defer rows.Close()
	var out []*model.Task
	for rows.Next() {
		t, err := s.rowToTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// RetryFailed 将 Failed 任务重置为 Pending（退避到期后重试）。
// 保留 attempt 累计（是否超过 BackoffLimit 由调用方判断），清空 job_name 以便重新派发。
func (s *pgStore) RetryFailed(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	res, err := tx.ExecContext(ctx, `
		UPDATE task SET phase = 'Pending', job_name = NULL, terminal_at = NULL,
		               message = '', cancel_requested = FALSE, updated_at = now()
		WHERE id = $1 AND phase = 'Failed'`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO task_event (task_id, from_phase, to_phase, reason)
			VALUES ($1, 'Failed', 'Pending', 'retry after backoff')`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

var _ = time.Now // 预留：阶段 3 超时扫描（定时器发现 Running 超时 → Transition TimedOut）

// ---- Cron 定时任务（第一梯队-1，对标 Argo Workflows CronWorkflows）----

// CronJobRow 是 cron_job 表的一行（导出供 logic 层使用）
type CronJobRow struct {
	ID         string
	Name       string
	Expression string
	TaskSpec   []byte
	Enabled    bool
	LastRunAt  sql.NullTime
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// CreateCronJob 幂等创建定时任务
func (s *pgStore) CreateCronJob(ctx context.Context, id, name, expression string, spec any) error {
	specJSON, _ := json.Marshal(spec)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO cron_job (id, name, expression, task_spec)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (id) DO NOTHING`,
		id, name, expression, specJSON)
	if err != nil {
		return fmt.Errorf("create cron job: %w", err)
	}
	return nil
}

// GetCronJob 按 id 查定时任务
func (s *pgStore) GetCronJob(ctx context.Context, id string) (any, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, expression, task_spec, enabled, last_run_at, created_at, updated_at
		FROM cron_job WHERE id = $1`, id)
	var r CronJobRow
	if err := row.Scan(&r.ID, &r.Name, &r.Expression, &r.TaskSpec, &r.Enabled, &r.LastRunAt, &r.CreatedAt, &r.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return r, nil
}

// ListCronJobs 列出所有定时任务
func (s *pgStore) ListCronJobs(ctx context.Context) ([]any, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, expression, task_spec, enabled, last_run_at, created_at, updated_at
		FROM cron_job ORDER BY created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list cron jobs: %w", err)
	}
	defer rows.Close()
	var out []any
	for rows.Next() {
		var r CronJobRow
		if err := rows.Scan(&r.ID, &r.Name, &r.Expression, &r.TaskSpec, &r.Enabled, &r.LastRunAt, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteCronJob 删除定时任务
func (s *pgStore) DeleteCronJob(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM cron_job WHERE id = $1`, id)
	return err
}

// ListDueCronJobs 列出 enabled 且本分钟应触发的定时任务（表达式匹配 + 没在本分钟触发过）
func (s *pgStore) ListDueCronJobs(ctx context.Context) ([]any, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, expression, task_spec, enabled, last_run_at, created_at, updated_at
		FROM cron_job
		WHERE enabled = TRUE
		  AND (last_run_at IS NULL OR last_run_at < date_trunc('minute', now()))
		ORDER BY created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list due cron jobs: %w", err)
	}
	defer rows.Close()
	var out []any
	for rows.Next() {
		var r CronJobRow
		if err := rows.Scan(&r.ID, &r.Name, &r.Expression, &r.TaskSpec, &r.Enabled, &r.LastRunAt, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// UpdateCronJobLastRun 更新上次触发时间（防同一分钟重复触发）
func (s *pgStore) UpdateCronJobLastRun(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE cron_job SET last_run_at = now(), updated_at = now() WHERE id = $1`, id)
	return err
}

// ---- 任务模板（第一梯队-2，对标 Argo Workflows WorkflowTemplate）----

// TemplateRow 是 task_template 表的一行（导出供 logic 层使用）
type TemplateRow struct {
	ID               string
	Name             string
	Image            string
	Command          []byte
	TimeoutSeconds   int32
	BackoffLimit     int32
	ConcurrencyGroup string
	Submitter        string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// CreateTemplate 幂等创建任务模板
func (s *pgStore) CreateTemplate(ctx context.Context, t any) error {
	// t 是 *types.TemplateReq
	req, ok := t.(*types.TemplateReq)
	if !ok {
		return fmt.Errorf("CreateTemplate: unexpected type %T", t)
	}
	cmdJSON, _ := json.Marshal(req.Command)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO task_template (id, name, image, command, timeout_seconds, backoff_limit, concurrency_group, submitter)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (id) DO NOTHING`,
		req.ID, req.Name, req.Image, cmdJSON, req.TimeoutSeconds, req.BackoffLimit, req.ConcurrencyGroup, req.Submitter)
	if err != nil {
		return fmt.Errorf("create template: %w", err)
	}
	return nil
}

// GetTemplate 按 id 查模板
func (s *pgStore) GetTemplate(ctx context.Context, id string) (any, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, image, command, timeout_seconds, backoff_limit, concurrency_group, submitter, created_at, updated_at
		FROM task_template WHERE id = $1`, id)
	var r TemplateRow
	if err := row.Scan(&r.ID, &r.Name, &r.Image, &r.Command, &r.TimeoutSeconds, &r.BackoffLimit, &r.ConcurrencyGroup, &r.Submitter, &r.CreatedAt, &r.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return r, nil
}

// ListTemplates 列出所有模板
func (s *pgStore) ListTemplates(ctx context.Context) ([]any, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, image, command, timeout_seconds, backoff_limit, concurrency_group, submitter, created_at, updated_at
		FROM task_template ORDER BY created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list templates: %w", err)
	}
	defer rows.Close()
	var out []any
	for rows.Next() {
		var r TemplateRow
		if err := rows.Scan(&r.ID, &r.Name, &r.Image, &r.Command, &r.TimeoutSeconds, &r.BackoffLimit, &r.ConcurrencyGroup, &r.Submitter, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteTemplate 删除模板
func (s *pgStore) DeleteTemplate(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM task_template WHERE id = $1`, id)
	return err
}

// ---- 层级队列（第二梯队-8，对标 Kueue ClusterQueue）----

// QueueRow 是 queue 表的一行
type QueueRow struct {
	ID        string
	Name      string
	ParentID  sql.NullString
	Quota     int
	CreatedAt time.Time
	UpdatedAt time.Time
}

// CreateQueue 幂等创建队列
func (s *pgStore) CreateQueue(ctx context.Context, id, name, parentID string, quota int) error {
	var parentArg any
	if parentID != "" {
		parentArg = parentID
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO queue (id, name, parent_id, quota)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (id) DO NOTHING`,
		id, name, parentArg, quota)
	return err
}

// GetQueue 按 id 查队列
func (s *pgStore) GetQueue(ctx context.Context, id string) (any, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, parent_id, quota, created_at, updated_at
		FROM queue WHERE id = $1`, id)
	var r QueueRow
	if err := row.Scan(&r.ID, &r.Name, &r.ParentID, &r.Quota, &r.CreatedAt, &r.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return r, nil
}

// ListQueues 列出所有队列
func (s *pgStore) ListQueues(ctx context.Context) ([]any, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, parent_id, quota, created_at, updated_at
		FROM queue ORDER BY created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list queues: %w", err)
	}
	defer rows.Close()
	var out []any
	for rows.Next() {
		var r QueueRow
		if err := rows.Scan(&r.ID, &r.Name, &r.ParentID, &r.Quota, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteQueue 删除队列
func (s *pgStore) DeleteQueue(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM queue WHERE id = $1`, id)
	return err
}

// ---- Sensors（第二梯队-9，对标 Argo Sensors）----

// SensorRow 是 sensor 表的一行
type SensorRow struct {
	ID        string
	Name      string
	Type      string
	Source    string
	TaskSpec  []byte
	Enabled   bool
	LastCheck sql.NullTime
	CreatedAt time.Time
	UpdatedAt time.Time
}

// CreateSensor 幂等创建 sensor
func (s *pgStore) CreateSensor(ctx context.Context, id, name, typ, source string, spec any) error {
	specJSON, _ := json.Marshal(spec)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO sensor (id, name, type, source, task_spec)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (id) DO NOTHING`,
		id, name, typ, source, specJSON)
	return err
}

// ListSensors 列出所有 sensor
func (s *pgStore) ListSensors(ctx context.Context) ([]any, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, type, source, task_spec, enabled, last_check, created_at, updated_at
		FROM sensor WHERE enabled = TRUE ORDER BY created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list sensors: %w", err)
	}
	defer rows.Close()
	var out []any
	for rows.Next() {
		var r SensorRow
		if err := rows.Scan(&r.ID, &r.Name, &r.Type, &r.Source, &r.TaskSpec, &r.Enabled, &r.LastCheck, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteSensor 删除 sensor
func (s *pgStore) DeleteSensor(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sensor WHERE id = $1`, id)
	return err
}

// UpdateSensorLastCheck 更新 sensor 上次检查时间
func (s *pgStore) UpdateSensorLastCheck(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sensor SET last_check = now(), updated_at = now() WHERE id = $1`, id)
	return err
}

// ---- 审计日志（第三梯队-15，对标 CloudTrail）----

// AuditLogRow 是 audit_log 表的一行
type AuditLogRow struct {
	ID         int64
	Actor      string
	Action     string
	Resource   string
	ResourceID string
	Detail     []byte
	IPAddress  string
	CreatedAt  time.Time
}

// CreateAuditLog 记录审计日志（ip 为请求来源 IP，取自 X-Forwarded-For 或 RemoteAddr）
func (s *pgStore) CreateAuditLog(ctx context.Context, actor, action, resource, resourceID string, detail any, ip string) error {
	detailJSON, _ := json.Marshal(detail)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO audit_log (actor, action, resource, resource_id, detail, ip_address)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		actor, action, resource, resourceID, detailJSON, ip)
	return err
}

// ListAuditLogs 按资源查审计日志
func (s *pgStore) ListAuditLogs(ctx context.Context, resource, resourceID string, limit int) ([]any, error) {
	limit = util.NormalizeListLimit(limit)
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, actor, action, resource, resource_id, detail, ip_address, created_at
		FROM audit_log
		WHERE ($1 = '' OR resource = $1) AND ($2 = '' OR resource_id = $2)
		ORDER BY created_at DESC LIMIT $3`,
		resource, resourceID, limit)
	if err != nil {
		return nil, fmt.Errorf("list audit logs: %w", err)
	}
	defer rows.Close()
	var out []any
	for rows.Next() {
		var r AuditLogRow
		if err := rows.Scan(&r.ID, &r.Actor, &r.Action, &r.Resource, &r.ResourceID, &r.Detail, &r.IPAddress, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ---- 多集群（第三梯队-11，对标 K8s Federation）----

// ClusterRow 是 cluster 表的一行
type ClusterRow struct {
	ID        string
	Name      string
	Namespace string
	Endpoint  sql.NullString
	Enabled   bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// CreateCluster 幂等创建集群
func (s *pgStore) CreateCluster(ctx context.Context, id, name, namespace, endpoint string, enabled bool) error {
	var endpointArg any
	if endpoint != "" {
		endpointArg = endpoint
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO cluster (id, name, namespace, endpoint, enabled)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (id) DO NOTHING`,
		id, name, namespace, endpointArg, enabled)
	return err
}

// GetCluster 按 id 查集群
func (s *pgStore) GetCluster(ctx context.Context, id string) (any, error) {
	var r ClusterRow
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, namespace, endpoint, enabled, created_at, updated_at
		FROM cluster WHERE id = $1`, id).
		Scan(&r.ID, &r.Name, &r.Namespace, &r.Endpoint, &r.Enabled, &r.CreatedAt, &r.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return r, err
}

// ListClusters 列出所有集群
func (s *pgStore) ListClusters(ctx context.Context) ([]any, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, namespace, endpoint, enabled, created_at, updated_at
		FROM cluster ORDER BY created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list clusters: %w", err)
	}
	defer rows.Close()
	var out []any
	for rows.Next() {
		var r ClusterRow
		if err := rows.Scan(&r.ID, &r.Name, &r.Namespace, &r.Endpoint, &r.Enabled, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteCluster 删除集群
func (s *pgStore) DeleteCluster(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM cluster WHERE id = $1`, id)
	return err
}
