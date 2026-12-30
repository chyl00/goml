// Package types 定义 HTTP 契约：请求体、路径参数、查询参数、统一响应外壳。
// go-zero rest 包用 json/form tag 做绑定，这里的结构体就是 go-zero 的接口契约源。
package types // types 层：纯结构体 + tag，不含任何业务逻辑

import (
	"encoding/json"
	"time" // createdAt/updatedAt 字段类型

	"base/internal/mlflow" // 阶段 B：实验/模型响应直接复用 MLflow 简化 DTO
	"base/internal/model"  // 推理日志/用量响应直接复用领域模型，避免 DTO 字段镜像漂移
)

// ---- 统一响应外壳 ----

// Envelope 所有 REST 响应的统一外壳。
// 错误响应固定为 {"code":400,"msg":"错误信息","data":null}；code=0 时省略 msg。
type Envelope struct {
	Code int    `json:"code"`          // 0 成功；非 0 业务错误码（400/401/403/404/409/422/500...）
	Msg  string `json:"msg,omitempty"` // 错误描述（成功时省略）
	Data any    `json:"data"`          // 成功载荷；错误时固定为 null
}

// ---- 登录（鉴权入口）----

// LoginReq POST /api/v1/auth/login —— 用户登录请求
type LoginReq struct {
	Username string `json:"username,optional"` // 必填：用户名（4-20 位字母数字下划线，非纯数字）
	Password string `json:"password,optional"` // 必填：密码（6-30 位）
}

// LoginResp 登录响应：签发 JWT
type LoginResp struct {
	Token string `json:"token"` // JWT Bearer Token
}

// ---- 请求体 ----

// SubmitReq POST /api/v1/tasks —— 幂等提交任务（请求体）
// 字段直接复用 model.SubmitRequest 的 json tag，go-zero 用 json 做 body 绑定
type SubmitReq struct {
	ID               string            `json:"id"`                        // 必填：幂等键（客户端生成）
	Name             string            `json:"name,optional"`             // 可选：用户可读任务名称
	Image            string            `json:"image"`                     // 必填：容器镜像
	Entrypoint       []string          `json:"entrypoint,optional"`       // 可选：覆盖镜像 ENTRYPOINT
	Command          []string          `json:"command,optional"`          // 可选：容器启动参数（覆盖/追加镜像 CMD）
	WorkingDir       string            `json:"workingDir,optional"`       // 可选：容器工作目录（绝对路径）
	Env              map[string]string `json:"env,optional"`              // 可选：容器环境变量
	TimeoutSeconds   int32             `json:"timeoutSeconds,optional"`   // 可选：0 时 logic 补默认 600
	BackoffLimit     int32             `json:"backoffLimit,optional"`     // 可选：0 时 logic 补默认 2
	ConcurrencyGroup string            `json:"concurrencyGroup,optional"` // 可选：并发分组
	QueueID          string            `json:"queueId,optional"`          // 可选：绑定队列（第二梯队-8）
	Priority         int               `json:"priority,optional"`         // 可选：优先级，默认 0
	DependsOn        []string          `json:"dependsOn,optional"`        // 可选：依赖的上游任务 id 数组
	Submitter        string            `json:"submitter,optional"`        // 可选：缺省时从 JWT 取
	ArraySize        int               `json:"arraySize,optional"`        // 可选：数组作业规模（对标 AWS Batch array jobs）
	Spot             bool              `json:"spot,optional"`             // 可选：Spot 抢占式实例
	CallbackURL      string            `json:"callbackUrl,optional"`      // 可选：终态 Webhook 回调 URL（第一梯队-3）
	Labels           map[string]string `json:"labels,optional"`           // 可选：任务标签（第一梯队-4）
	GangSize         int               `json:"gangSize,optional"`         // 可选：Gang Scheduling 大小（第二梯队-6）
	Resources        map[string]string `json:"resources,optional"`        // 可选：CPU/内存/GPU 资源声明（第三梯队-12）
}

// GetReq GET /api/v1/tasks/:id —— 查任务详情（路径参数）
// go-zero 路由用 :id 语法，id 自动注入到 PathParams
type GetReq struct {
	ID string `path:"id"` // path tag：从 URL 路径提取
}

// CancelReq POST /api/v1/tasks/:id/cancel —— 幂等取消（路径参数）
type CancelReq struct {
	ID string `path:"id"` // path tag：从 URL 路径提取
}

// ---- 响应体（任务 DTO）----

// TaskResp 是任务详情/列表项的响应 DTO（与 model.Task 字段同构，json tag 复用）
type TaskResp struct {
	ID               string            `json:"id"`
	Name             string            `json:"name,omitempty"`
	UID              string            `json:"uid,omitempty"`
	JobName          string            `json:"jobName,omitempty"`
	QueueID          string            `json:"queueId,omitempty"` // 绑定队列（第二梯队-8）
	Phase            string            `json:"phase"`
	Attempt          int32             `json:"attempt"`
	Message          string            `json:"message"`
	Priority         int               `json:"priority"`
	DependsOn        []string          `json:"dependsOn"`
	Image            string            `json:"image"`
	Entrypoint       []string          `json:"entrypoint,omitempty"`
	Command          []string          `json:"command"`
	WorkingDir       string            `json:"workingDir,omitempty"`
	Env              map[string]string `json:"env,omitempty"`
	TimeoutSeconds   int32             `json:"timeoutSeconds"`
	BackoffLimit     int32             `json:"backoffLimit"`
	ConcurrencyGroup string            `json:"concurrencyGroup,omitempty"`
	Spot             bool              `json:"spot,omitempty"`
	CallbackURL      string            `json:"callbackUrl,omitempty"`
	Labels           map[string]string `json:"labels,omitempty"`
	GangSize         int               `json:"gangSize,omitempty"`
	Resources        map[string]string `json:"resources,omitempty"`
	CancelRequested  bool              `json:"cancelRequested"`
	Submitter        string            `json:"submitter"`
	CreatedAt        time.Time         `json:"createdAt"`
	UpdatedAt        time.Time         `json:"updatedAt"`
}

// StatsResp 是 GET /api/v1/stats 的响应体
type StatsResp struct {
	ByPhase        map[string]int `json:"byPhase"`        // 各 phase 任务计数
	RunningByGroup map[string]int `json:"runningByGroup"` // 各并发分组当前 running 数
}

// ---- Cron 定时任务（第一梯队-1，对标 Argo Workflows CronWorkflows）----

// CronJobReq POST /api/v1/cron —— 创建定时任务
type CronJobReq struct {
	ID         string   `json:"id"`            // 必填：定时任务 ID（幂等键）
	Name       string   `json:"name,optional"` // 可选：人类可读名称
	Expression string   `json:"expression"`    // 必填：标准 5 字段 cron 表达式（分 时 日 月 周）
	TaskSpec   TaskSpec `json:"taskSpec"`      // 必填：到点创建的任务 spec
}

// TaskSpec 是到点创建的任务定义（与 SubmitReq 复用核心字段）
type TaskSpec struct {
	Image            string            `json:"image"`                     // 必填：容器镜像
	Name             string            `json:"name,optional"`             // 可选：任务名称
	Entrypoint       []string          `json:"entrypoint,optional"`       // 可选：覆盖镜像 ENTRYPOINT
	Command          []string          `json:"command,optional"`          // 可选：容器启动参数
	WorkingDir       string            `json:"workingDir,optional"`       // 可选：容器工作目录
	Env              map[string]string `json:"env,optional"`              // 可选：容器环境变量
	TimeoutSeconds   int32             `json:"timeoutSeconds,optional"`   // 可选：默认 600
	BackoffLimit     int32             `json:"backoffLimit,optional"`     // 可选：默认 2
	ConcurrencyGroup string            `json:"concurrencyGroup,optional"` // 可选：并发分组
	QueueID          string            `json:"queueId,optional"`          // 可选：绑定队列
	Priority         int               `json:"priority,optional"`         // 可选：优先级
	Spot             bool              `json:"spot,optional"`             // 可选：Spot 实例
	CallbackURL      string            `json:"callbackUrl,optional"`      // 可选：终态 Webhook 回调 URL
	Labels           map[string]string `json:"labels,optional"`           // 可选：标签
}

// CronJobResp 是定时任务详情/列表响应
type CronJobResp struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Expression string     `json:"expression"`
	TaskSpec   TaskSpec   `json:"taskSpec"`
	Enabled    bool       `json:"enabled"`
	LastRunAt  *time.Time `json:"lastRunAt,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	UpdatedAt  time.Time  `json:"updatedAt"`
}

// ---- 任务模板（第一梯队-2，对标 Argo Workflows WorkflowTemplate）----

// TemplateReq POST /api/v1/templates —— 创建任务模板
type TemplateReq struct {
	ID               string   `json:"id"`                        // 必填：模板 ID
	Name             string   `json:"name"`                      // 必填：模板名称（唯一）
	Image            string   `json:"image"`                     // 必填：容器镜像
	Command          []string `json:"command,optional"`          // 可选：启动命令
	TimeoutSeconds   int32    `json:"timeoutSeconds,optional"`   // 可选：默认 600
	BackoffLimit     int32    `json:"backoffLimit,optional"`     // 可选：默认 2
	ConcurrencyGroup string   `json:"concurrencyGroup,optional"` // 可选：并发分组
	Submitter        string   `json:"submitter,optional"`        // 可选：默认提交人
}

// TemplateResp 是任务模板详情/列表响应
type TemplateResp struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	Image            string    `json:"image"`
	Command          []string  `json:"command"`
	TimeoutSeconds   int32     `json:"timeoutSeconds"`
	BackoffLimit     int32     `json:"backoffLimit"`
	ConcurrencyGroup string    `json:"concurrencyGroup,omitempty"`
	Submitter        string    `json:"submitter"`
	CreatedAt        time.Time `json:"createdAt"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

// ---- 审计日志（第三梯队-15，对标 CloudTrail）----

// AuditLogResp 是审计日志详情/列表响应
type AuditLogResp struct {
	ID         int64                  `json:"id"`
	Actor      string                 `json:"actor"`
	Action     string                 `json:"action"`
	Resource   string                 `json:"resource"`
	ResourceID string                 `json:"resourceId"`
	Detail     map[string]interface{} `json:"detail,omitempty"`
	IPAddress  string                 `json:"ipAddress,omitempty"`
	CreatedAt  time.Time              `json:"createdAt"`
}

// ---- 多集群（第三梯队-11，对标 K8s Federation）----

// ClusterResp 是集群详情/列表响应
type ClusterResp struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Namespace string    `json:"namespace"`
	Endpoint  string    `json:"endpoint,omitempty"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// ClusterReq 是创建/更新集群请求
type ClusterReq struct {
	ID        string `json:"id"`                // 必填：集群 ID
	Name      string `json:"name"`              // 必填：集群名称
	Namespace string `json:"namespace"`         // 必填：目标命名空间
	Endpoint  string `json:"endpoint,optional"` // 可选：API Server 地址（空 = 用 kubeconfig）
	Enabled   bool   `json:"enabled,optional"`  // 可选：是否启用，默认 true
}

// ---- DAG 可视化（第三梯队-14，对标 Argo Workflows DAG）----

// DAGResp 是 DAG 图的响应（节点 + 边）
type DAGResp struct {
	Nodes []DAGNode `json:"nodes"` // 节点列表
	Edges []DAGEdge `json:"edges"` // 边列表（依赖关系）
}

// DAGNode 是 DAG 中的一个节点（任务）
type DAGNode struct {
	ID    string `json:"id"`    // 任务 ID
	Phase string `json:"phase"` // 当前状态
}

// DAGEdge 是 DAG 中的一条边（依赖关系：from → to）
type DAGEdge struct {
	From string `json:"from"` // 上游任务 ID
	To   string `json:"to"`   // 下游任务 ID
}

// ---- 阶段 B：ML 工作负载平台 ----

// SubmitTrainingReq POST /api/v1/training-jobs —— 提交单卡/分布式训练任务
type SubmitTrainingReq struct {
	ID              string            `json:"id"`                       // 必填：幂等键
	Name            string            `json:"name,optional"`            // 可选：人类可读名称
	Image           string            `json:"image,optional"`           // 可选：训练镜像（空用默认训练镜像）
	Command         []string          `json:"command,optional"`         // 可选：覆盖镜像入口命令
	Config          string            `json:"config,optional"`          // 可选：训练 YAML 配置文本
	Workers         int               `json:"workers,optional"`         // 可选：worker 数（1=单卡，>1=DDP）
	GPUPerWorker    int               `json:"gpuPerWorker,optional"`    // 可选：每 worker GPU 数
	Resources       map[string]string `json:"resources,optional"`       // 可选：cpu/memory 等资源限制
	TimeoutSeconds  int32             `json:"timeoutSeconds,optional"`  // 可选：超时秒数
	BackoffLimit    int32             `json:"backoffLimit,optional"`    // 可选：失败重试次数
	Resume          bool              `json:"resume,optional"`          // 可选：Checkpoint 续训
	Spot            bool              `json:"spot,optional"`            // 可选：Spot 抢占式 GPU（省 90% 成本）
	CheckpointS3URI string            `json:"checkpointS3Uri,optional"` // 可选：指定续训 checkpoint
	ExperimentName  string            `json:"experimentName,optional"`  // 可选：MLflow 实验名
	ModelName       string            `json:"modelName,optional"`       // 可选：非空时自动注册模型
	DatasetID       string            `json:"datasetId,optional"`       // 可选：已注册数据集 ID（也兼容 config.dataset_id）
	DatasetVersion  string            `json:"datasetVersion,optional"`  // 可选：数据集版本（空 = 最新 ready 版本）
	Submitter       string            `json:"submitter,optional"`       // 可选：提交人
}

// CloneTrainingReq 一键克隆历史训练任务（POST /api/v1/training-jobs/clone）
type CloneTrainingReq struct {
	From      string         `json:"from"`               // 必填：源任务 ID
	ID        string         `json:"id,optional"`        // 可选：新任务 ID（空则自动生成）
	Name      string         `json:"name,optional"`      // 可选：新任务名称
	Overrides map[string]any `json:"overrides,optional"` // 可选：覆盖字段（image/command/config/workers/gpuPerWorker/timeoutSeconds/experimentName/modelName）
}

// TrainingJobResp 训练任务详情/列表响应
type TrainingJobResp struct {
	ID                 string            `json:"id"`
	Name               string            `json:"name,omitempty"`
	Image              string            `json:"image"`
	Command            []string          `json:"command,omitempty"`
	Config             string            `json:"config,omitempty"`
	Workers            int               `json:"workers"`
	GPUPerWorker       int               `json:"gpuPerWorker"`
	Resources          map[string]string `json:"resources,omitempty"`
	TimeoutSeconds     int32             `json:"timeoutSeconds"`
	BackoffLimit       int32             `json:"backoffLimit"`
	Resume             bool              `json:"resume"`
	Spot               bool              `json:"spot"` // Spot 抢占式 GPU
	CheckpointS3URI    string            `json:"checkpointS3Uri,omitempty"`
	ExperimentName     string            `json:"experimentName,omitempty"`
	MLflowExperimentID string            `json:"mlflowExperimentId,omitempty"`
	MLflowRunID        string            `json:"mlflowRunId,omitempty"`
	ModelName          string            `json:"modelName,omitempty"`
	ModelVersion       string            `json:"modelVersion,omitempty"`
	DatasetID          string            `json:"datasetId,omitempty"`
	DatasetVersion     string            `json:"datasetVersion,omitempty"`
	DatasetBucket      string            `json:"datasetBucket,omitempty"`
	DatasetObjectKey   string            `json:"datasetObjectKey,omitempty"`
	DatasetSHA256      string            `json:"datasetSha256,omitempty"`
	Phase              string            `json:"phase"`
	Attempt            int32             `json:"attempt"`
	Message            string            `json:"message"`
	JobName            string            `json:"jobName,omitempty"`
	CancelRequested    bool              `json:"cancelRequested"`
	Submitter          string            `json:"submitter,omitempty"`
	CreatedAt          time.Time         `json:"createdAt"`
	UpdatedAt          time.Time         `json:"updatedAt"`
	// 错误自动诊断（phase=Failed 时填充）
	Diagnosis *TrainingDiagnosis `json:"diagnosis,omitempty"`
}

// TrainingDiagnosis 错误自动诊断结果
type TrainingDiagnosis struct {
	LikelyCause     string   `json:"likelyCause"`     // 最可能原因
	Suggestion      string   `json:"suggestion"`      // 修复建议
	MatchedKeywords []string `json:"matchedKeywords"` // 命中的关键词
}

// RegisterModelReq POST /api/v1/models/register —— 从训练 Run 注册模型版本
type RegisterModelReq struct {
	Name        string `json:"name"`                 // 必填：模型名
	RunID       string `json:"runId,optional"`       // 可选：来源 MLflow Run ID
	Source      string `json:"source,optional"`      // 可选：artifact 来源（默认 runs:/<runId>/model）
	Description string `json:"description,optional"` // 可选：版本说明
}

// TransitionStageBody POST /api/v1/models/:name/versions/:version/stage 请求体
type TransitionStageBody struct {
	Stage           string `json:"stage"`                    // 必填：Staging / Production / Archived / None
	ArchiveExisting bool   `json:"archiveExisting,optional"` // 可选：归档同阶段旧版本
}

// ModelNamePath GET /api/v1/models/:name/versions 路径参数
type ModelNamePath struct {
	Name string `path:"name"`
}

// ModelVersionStagePath POST /api/v1/models/:name/versions/:version/stage 路径参数
type ModelVersionStagePath struct {
	Name    string `path:"name"`
	Version string `path:"version"`
}

// ExperimentPath GET /api/v1/experiments/:id/... 路径参数
type ExperimentPath struct {
	ID string `path:"id"`
}

// RunPath GET /api/v1/runs/:runId 路径参数
type RunPath struct {
	RunID string `path:"runId"`
}

// RunDetailResp GET /api/v1/runs/:runId 响应：Run 详情 + 指标历史曲线
type RunDetailResp struct {
	Run     mlflow.Run                      `json:"run"`
	History map[string][]mlflow.MetricPoint `json:"history"`
}

// SubmitPipelineReq POST /api/v1/pipelines —— 提交训练流水线（数据准备→训练→评估→注册）
type SubmitPipelineReq struct {
	ID             string  `json:"id"`                      // 必填：幂等键
	Name           string  `json:"name,optional"`           // 可选：名称
	Image          string  `json:"image,optional"`          // 可选：训练/数据准备镜像（空用默认）
	Config         string  `json:"config,optional"`         // 可选：训练 YAML 配置
	ExperimentName string  `json:"experimentName,optional"` // 可选：MLflow 实验名（默认 ml-platform）
	ModelName      string  `json:"modelName"`               // 必填：评估通过后注册的模型名
	MinAccuracy    float64 `json:"minAccuracy,optional"`    // 可选：评估门槛（默认 0.5）
	Workers        int     `json:"workers,optional"`        // 可选：DDP worker 数
	TimeoutSeconds int32   `json:"timeoutSeconds,optional"` // 可选：训练超时秒数
	BackoffLimit   int32   `json:"backoffLimit,optional"`   // 可选：训练失败重试次数
	Submitter      string  `json:"submitter,optional"`      // 可选：提交人
}

// PipelineStepResp 流水线步骤事件
type PipelineStepResp struct {
	ID        int64     `json:"id"`
	Step      string    `json:"step"`
	Phase     string    `json:"phase"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"createdAt"`
}

// PipelineResp 流水线详情/列表响应
type PipelineResp struct {
	ID             string             `json:"id"`
	Name           string             `json:"name,omitempty"`
	Image          string             `json:"image"`
	Config         string             `json:"config,omitempty"`
	ExperimentName string             `json:"experimentName,omitempty"`
	ModelName      string             `json:"modelName"`
	MinAccuracy    float64            `json:"minAccuracy"`
	Workers        int                `json:"workers"`
	TimeoutSeconds int32              `json:"timeoutSeconds"`
	BackoffLimit   int32              `json:"backoffLimit"`
	Phase          string             `json:"phase"`
	CurrentStep    string             `json:"currentStep,omitempty"`
	Message        string             `json:"message"`
	DataTaskID     string             `json:"dataTaskId,omitempty"`
	TrainJobID     string             `json:"trainJobId,omitempty"`
	MLflowRunID    string             `json:"mlflowRunId,omitempty"`
	ModelVersion   string             `json:"modelVersion,omitempty"`
	EvalScore      float64            `json:"evalScore"`
	Attempt        int                `json:"attempt"`
	Submitter      string             `json:"submitter,omitempty"`
	CreatedAt      time.Time          `json:"createdAt"`
	UpdatedAt      time.Time          `json:"updatedAt"`
	Steps          []PipelineStepResp `json:"steps,omitempty"`
}

// ---- 阶段 C：Mini Inference Platform ----

// InferenceAutoscalingReq 自定义弹性伸缩参数
type InferenceAutoscalingReq struct {
	// Enabled 用指针区分“未传”(nil) 与显式 false：更新时 nil 保留原值，false 可真正关闭自动伸缩。
	Enabled                *bool   `json:"enabled,optional"`
	TargetLatencyMs        int     `json:"targetLatencyMs,optional"`
	TargetConcurrency      int     `json:"targetConcurrency,optional"`
	TargetGPUCacheUsage    float64 `json:"targetGpuCacheUsage,optional"`
	ScaleUpCooldownSeconds int     `json:"scaleUpCooldownSeconds,optional"`
	ScaleDownAfterSeconds  int     `json:"scaleDownAfterSeconds,optional"`
}

// SubmitInferenceServiceReq POST /api/v1/inference-services
type SubmitInferenceServiceReq struct {
	ID             string                   `json:"id"`                    // 必填：幂等键
	Name           string                   `json:"name,optional"`         // 可选：显示名
	ModelName      string                   `json:"modelName"`             // 必填：OpenAI API model 名（网关路由键，唯一）
	ModelVersion   string                   `json:"modelVersion,optional"` // 可选：版本，默认 v1
	Engine         string                   `json:"engine,optional"`       // vllm | openai-compatible | mock
	Backend        string                   `json:"backend,optional"`      // k8s | external（默认 k8s）
	Image          string                   `json:"image,optional"`        // backend=k8s 必填（默认 mock 镜像）
	Command        []string                 `json:"command,optional"`
	Args           []string                 `json:"args,optional"`
	Port           int32                    `json:"port,optional"`
	Replicas       int32                    `json:"replicas,optional"`
	MinReplicas    int32                    `json:"minReplicas,optional"`
	MaxReplicas    int32                    `json:"maxReplicas,optional"`
	GPUPerReplica  int32                    `json:"gpuPerReplica,optional"`
	Resources      map[string]string        `json:"resources,optional"`
	Env            map[string]string        `json:"env,optional"`
	Endpoint       string                   `json:"endpoint,optional"`    // backend=external 必填（如 http://172.19.0.102:8000）
	ServiceType    string                   `json:"serviceType,optional"` // NodePort | ClusterIP
	NodePort       int32                    `json:"nodePort,optional"`
	HealthPath     string                   `json:"healthPath,optional"`     // 默认 /health
	MaxConcurrency int                      `json:"maxConcurrency,optional"` // 网关单模型并发上限
	Autoscaling    *InferenceAutoscalingReq `json:"autoscaling,optional"`
	Submitter      string                   `json:"submitter,optional"`
	// 阶段 C 优化：模型资产闭环引用（MLflow Registered Model 版本 + 训练 Run）
	ModelVersionRef string `json:"modelVersionRef,optional"`
	SourceRunID     string `json:"sourceRunId,optional"`
}

// UpdateInferenceServiceReq PUT /api/v1/inference-services/:id（非空字段覆盖，支持滚动更新 / 改版本 / 调副本）
type UpdateInferenceServiceReq struct {
	Name            string                   `json:"name,optional"`
	ModelName       string                   `json:"modelName,optional"`
	ModelVersion    string                   `json:"modelVersion,optional"`
	Engine          string                   `json:"engine,optional"`
	Backend         string                   `json:"backend,optional"`
	Image           string                   `json:"image,optional"`
	Command         []string                 `json:"command,optional"`
	Args            []string                 `json:"args,optional"`
	Port            int32                    `json:"port,optional"`
	Replicas        int32                    `json:"replicas,optional"`
	MinReplicas     int32                    `json:"minReplicas,optional"`
	MaxReplicas     int32                    `json:"maxReplicas,optional"`
	GPUPerReplica   int32                    `json:"gpuPerReplica,optional"`
	Resources       map[string]string        `json:"resources,optional"`
	Env             map[string]string        `json:"env,optional"`
	Endpoint        string                   `json:"endpoint,optional"`
	ServiceType     string                   `json:"serviceType,optional"`
	NodePort        int32                    `json:"nodePort,optional"`
	HealthPath      string                   `json:"healthPath,optional"`
	MaxConcurrency  int                      `json:"maxConcurrency,optional"`
	Autoscaling     *InferenceAutoscalingReq `json:"autoscaling,optional"`
	ModelVersionRef string                   `json:"modelVersionRef,optional"`
	SourceRunID     string                   `json:"sourceRunId,optional"`
}

// ScaleInferenceServiceReq POST /api/v1/inference-services/:id/scale
type ScaleInferenceServiceReq struct {
	Replicas int32 `json:"replicas"`
}

// InferenceServiceResp 推理服务响应
type InferenceServiceResp struct {
	ID                      string                   `json:"id"`
	Name                    string                   `json:"name,omitempty"`
	ModelName               string                   `json:"modelName"`
	ModelVersion            string                   `json:"modelVersion"`
	Engine                  string                   `json:"engine"`
	Backend                 string                   `json:"backend"`
	Image                   string                   `json:"image,omitempty"`
	Command                 []string                 `json:"command,omitempty"`
	Args                    []string                 `json:"args,omitempty"`
	Port                    int32                    `json:"port"`
	Replicas                int32                    `json:"replicas"`
	MinReplicas             int32                    `json:"minReplicas"`
	MaxReplicas             int32                    `json:"maxReplicas"`
	GPUPerReplica           int32                    `json:"gpuPerReplica,omitempty"`
	Resources               map[string]string        `json:"resources,omitempty"`
	Env                     map[string]string        `json:"env,omitempty"`
	Endpoint                string                   `json:"endpoint,omitempty"`
	ServiceType             string                   `json:"serviceType,omitempty"`
	NodePort                int32                    `json:"nodePort,omitempty"`
	HealthPath              string                   `json:"healthPath,omitempty"`
	MaxConcurrency          int                      `json:"maxConcurrency"`
	Phase                   string                   `json:"phase"`
	ReadyReplicas           int32                    `json:"readyReplicas"`
	CurrentReplicas         int32                    `json:"currentReplicas"`
	Message                 string                   `json:"message,omitempty"`
	Submitter               string                   `json:"submitter,omitempty"`
	Autoscaling             *InferenceAutoscalingReq `json:"autoscaling,omitempty"`
	CRDName                 string                   `json:"crdName,omitempty"`
	ModelVersionRef         string                   `json:"modelVersionRef,omitempty"`
	SourceRunID             string                   `json:"sourceRunId,omitempty"`
	PreviousModelVersion    string                   `json:"previousModelVersion,omitempty"`
	PreviousModelVersionRef string                   `json:"previousModelVersionRef,omitempty"`
	PreviousSourceRunID     string                   `json:"previousSourceRunId,omitempty"`
	PreviousImage           string                   `json:"previousImage,omitempty"`
	TrainingImage           string                   `json:"trainingImage,omitempty"`
	CheckpointSHA256        string                   `json:"checkpointSha256,omitempty"`
	CreatedAt               time.Time                `json:"createdAt"`
	UpdatedAt               time.Time                `json:"updatedAt"`
}

// ReleaseInferenceServiceReq POST /api/v1/inference-services/:id/release（发布/更新版本并保存上一可用版本快照）
type ReleaseInferenceServiceReq struct {
	ModelVersion    string                   `json:"modelVersion,optional"`
	ModelVersionRef string                   `json:"modelVersionRef,optional"`
	SourceRunID     string                   `json:"sourceRunId,optional"`
	Image           string                   `json:"image,optional"`
	Args            []string                 `json:"args,optional"`
	Env             map[string]string        `json:"env,optional"`
	Replicas        int32                    `json:"replicas,optional"`
	MaxConcurrency  int                      `json:"maxConcurrency,optional"`
	Autoscaling     *InferenceAutoscalingReq `json:"autoscaling,optional"`
}

// DeployModelVersionReq POST /api/v1/models/:name/versions/:version/deploy
// 从 MLflow Registered Model 版本一键创建/更新推理服务（自动写入 modelVersionRef 与 sourceRunId 血缘）
type DeployModelVersionReq struct {
	ID             string                   `json:"id,optional"`
	Name           string                   `json:"name,optional"`
	ModelName      string                   `json:"modelName,optional"`
	Engine         string                   `json:"engine,optional"`
	Backend        string                   `json:"backend,optional"`
	Image          string                   `json:"image,optional"`
	Args           []string                 `json:"args,optional"`
	Env            map[string]string        `json:"env,optional"`
	Endpoint       string                   `json:"endpoint,optional"`
	Replicas       int32                    `json:"replicas,optional"`
	MinReplicas    int32                    `json:"minReplicas,optional"`
	MaxReplicas    int32                    `json:"maxReplicas,optional"`
	GPUPerReplica  int32                    `json:"gpuPerReplica,optional"`
	MaxConcurrency int                      `json:"maxConcurrency,optional"`
	Autoscaling    *InferenceAutoscalingReq `json:"autoscaling,optional"`
	Submitter      string                   `json:"submitter,optional"`
}

// InferenceRequestLogResp 推理请求日志（与领域模型同构，直接复用避免字段镜像漂移）
type InferenceRequestLogResp = model.InferenceRequestLog

// ---- 阶段 C 优化：网关治理（API Key / 成本台账 / 评测 / 模型血缘）----

// CreateInferenceAPIKeyReq POST /api/v1/inference/api-keys
type CreateInferenceAPIKeyReq struct {
	Name            string     `json:"name"`
	Project         string     `json:"project,optional"`
	Scopes          []string   `json:"scopes,optional"`
	AllowedModels   []string   `json:"allowedModels,optional"`
	AllowedProjects []string   `json:"allowedProjects,optional"` // F10：允许使用的项目列表（空 = 不限制）
	RPMLimit        int        `json:"rpmLimit,optional"`
	TPMLimit        int        `json:"tpmLimit,optional"`
	TokenBudget     int64      `json:"tokenBudget,optional"`
	ExpiresAt       *time.Time `json:"expiresAt,optional"`
	CreatedBy       string     `json:"createdBy,optional"`
}

// RotateInferenceAPIKeyReq POST /api/v1/inference/api-keys/:id/rotate
type RotateInferenceAPIKeyReq struct {
	// GraceSeconds 旧 Key 宽限保留秒数（0 表示立即吊销；最大 7 天 = 604800）。
	GraceSeconds int `json:"graceSeconds,optional"`
	// ExpiresAt 新 Key 过期时间（可选；省略时继承旧 Key 尚未到期的 expiresAt）。
	ExpiresAt *time.Time `json:"expiresAt,optional"`
}

// InferenceAPIKeyResp API Key 元数据响应（明文 apiKey 仅在创建/轮转时返回一次）
type InferenceAPIKeyResp struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	KeyPrefix       string     `json:"keyPrefix"`
	Project         string     `json:"project"`
	Scopes          []string   `json:"scopes,omitempty"`
	AllowedModels   []string   `json:"allowedModels,omitempty"`
	AllowedProjects []string   `json:"allowedProjects,omitempty"` // F10：允许项目列表
	RPMLimit        int        `json:"rpmLimit,omitempty"`
	TPMLimit        int        `json:"tpmLimit,omitempty"`
	TokenBudget     int64      `json:"tokenBudget,omitempty"`
	Enabled         bool       `json:"enabled"`
	ExpiresAt       *time.Time `json:"expiresAt,omitempty"`
	CreatedBy       string     `json:"createdBy,omitempty"`
	CreatedAt       time.Time  `json:"createdAt"`
	APIKey          string     `json:"apiKey,omitempty"`
	RotatedFrom     string     `json:"rotatedFrom,omitempty"`
}

// InferenceUsageResp Token/成本台账行（与领域模型同构，直接复用避免字段镜像漂移）
type InferenceUsageResp = model.InferenceUsage

// CanaryStatsResp Canary 窗口统计（A/B 测试评估）
type CanaryStatsResp struct {
	Model        string  `json:"model"`
	Provider     string  `json:"provider"`
	Requests     int     `json:"requests"`
	Errors       int     `json:"errors"`
	ErrorRate    float64 `json:"errorRate"`
	AvgLatencyMs float64 `json:"avgLatencyMs"`
}

// InferenceEvalSampleReq 评测样本
type InferenceEvalSampleReq struct {
	Input    string `json:"input"`
	Expected string `json:"expected,optional"`
}

// ---- 多租户命名空间隔离 ----

// ProjectReq 创建/更新项目请求
type ProjectReq struct {
	ID          string `json:"id"`                        // 必填：项目 ID（幂等键）
	Name        string `json:"name"`                      // 必填：项目名称（K8s namespace 名）
	Namespace   string `json:"namespace,optional"`        // 可选：K8s namespace（空 = 用 name）
	Owner       string `json:"owner,optional"`            // 可选：项目负责人
	TokenBudget int64  `json:"tokenBudgetDaily,optional"` // 可选：日 token 预算（0 = 不限制）
	TPMLimit    int    `json:"tpmLimit,optional"`         // 可选：TPM 限制（0 = 不限制）
	CPURequest  int64  `json:"cpuRequest,optional"`       // 可选：CPU 请求配额（millicores）
	GPURequest  int64  `json:"gpuRequest,optional"`       // 可选：GPU 请求配额
	Enabled     bool   `json:"enabled,optional"`          // 可选：是否启用，默认 true
}

// CreateProjectReq 创建项目请求
type CreateProjectReq = ProjectReq

// UpdateProjectReq 更新项目请求（ID 必填，其余可选）
type UpdateProjectReq struct {
	ID          string `json:"id"`                        // 必填：项目 ID
	Name        string `json:"name,optional"`             // 可选：项目名称
	Namespace   string `json:"namespace,optional"`        // 可选：K8s namespace
	Owner       string `json:"owner,optional"`            // 可选：项目负责人
	TokenBudget int64  `json:"tokenBudgetDaily,optional"` // 可选：日 token 预算
	TPMLimit    int    `json:"tpmLimit,optional"`         // 可选：TPM 限制
	CPURequest  int64  `json:"cpuRequest,optional"`       // 可选：CPU 请求配额
	GPURequest  int64  `json:"gpuRequest,optional"`       // 可选：GPU 请求配额
	Enabled     bool   `json:"enabled,optional"`          // 可选：是否启用
}

// AddProjectMemberReq POST /api/v1/projects/:id/members 请求体
type AddProjectMemberReq struct {
	Username string `json:"username"`      // 必填：平台用户名
	Role     string `json:"role,optional"` // 可选：admin / developer / viewer（默认 developer）
}

// ---- F1: 推理 Playground ----

// PlaygroundReq 在线试模型请求（不部署推理服务，直接路由到 provider）
type PlaygroundReq struct {
	Model       string        `json:"model"`                // 必填：模型名
	Messages    []ChatMessage `json:"messages"`             // 必填：消息列表
	Temperature *float64      `json:"temperature,optional"` // 可选：温度
	MaxTokens   *int          `json:"maxTokens,optional"`   // 可选：最大 token
}

// ChatMessage Playground 对话消息（role + content）
type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// PlaygroundResp Playground 响应（含延迟 + token 用量）
type PlaygroundResp struct {
	Content          string  `json:"content"`          // 模型输出
	Model            string  `json:"model"`            // 实际路由的模型
	Provider         string  `json:"provider"`         // 实际路由的 provider
	LatencyMs        float64 `json:"latencyMs"`        // 总延迟（ms）
	TTFTMs           float64 `json:"ttftMs,omitempty"` // 首 Token 延迟（ms，仅流式返回）
	PromptTokens     int     `json:"promptTokens"`     // 输入 token 数
	CompletionTokens int     `json:"completionTokens"` // 输出 token 数
	TotalCost        float64 `json:"totalCost"`        // 成本（USD）
}

// CreateInferenceEvaluationReq POST /api/v1/inference/evaluations
type CreateInferenceEvaluationReq struct {
	Model           string                   `json:"model"`
	Samples         []InferenceEvalSampleReq `json:"samples"`
	MaxTokens       int                      `json:"maxTokens,optional"`
	Temperature     float64                  `json:"temperature,optional"`
	PassRateMin     float64                  `json:"passRateMin,optional"` // 质量门禁：通过率下限（如 0.8）
	AvgLatencyMaxMs float64                  `json:"avgLatencyMaxMs,optional"`
	ProjectID       string                   `json:"projectId,optional"` // 可选：所属项目 ID（需为项目 owner/成员）
}

// InferenceEvaluationResp 评测任务响应
type InferenceEvaluationResp struct {
	ID            string          `json:"id"`
	Model         string          `json:"model"`
	Status        string          `json:"status"`
	TotalSamples  int             `json:"totalSamples"`
	PassedSamples int             `json:"passedSamples"`
	PassRate      float64         `json:"passRate"`
	AvgScore      float64         `json:"avgScore"`
	AvgLatencyMs  float64         `json:"avgLatencyMs"`
	TotalCost     float64         `json:"totalCost"`
	GatePassed    *bool           `json:"gatePassed,omitempty"`
	Result        json.RawMessage `json:"result,omitempty"`
	Error         string          `json:"error,omitempty"`
	ProjectID     string          `json:"projectId,omitempty"`
	CreatedBy     string          `json:"createdBy,omitempty"`
	CreatedAt     time.Time       `json:"createdAt"`
	UpdatedAt     time.Time       `json:"updatedAt"`
}

// InferenceLineageResp 推理服务 ↔ 模型资产血缘
type InferenceLineageResp struct {
	ServiceID           string `json:"serviceId"`
	ModelName           string `json:"modelName"`
	ModelVersion        string `json:"modelVersion"`
	ModelVersionRef     string `json:"modelVersionRef,omitempty"`
	SourceRunID         string `json:"sourceRunId,omitempty"`
	MLflowRun           any    `json:"mlflowRun,omitempty"`
	MLflowModelVersions any    `json:"mlflowModelVersions,omitempty"`
	Warning             string `json:"warning,omitempty"`
}

// ---- F9：自定义仪表盘（对标 Grafana Dashboard）----

// DashboardReq POST /api/v1/dashboards —— 创建自定义仪表盘
type DashboardReq struct {
	ID     string `json:"id"`              // 必填：仪表盘 ID（幂等键，客户端生成）
	Name   string `json:"name"`            // 必填：仪表盘名称
	Config any    `json:"config,optional"` // 可选：仪表盘配置（JSON：面板布局/指标等）
}

// DashboardResp 仪表盘详情/列表响应
type DashboardResp struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Config    any       `json:"config"`
	UserID    string    `json:"userId"`
	CreatedAt time.Time `json:"createdAt"`
}

// ---- F11：Webhook 模板库 ----

// ---- F12：收藏与快捷访问 ----

// FavoriteReq POST /api/v1/favorites —— 添加收藏
type FavoriteReq struct {
	ID   string `json:"id"`            // 必填：收藏 ID（幂等键，客户端生成）
	Type string `json:"type"`          // 必填：收藏类型（project/task/inference...）
	Spec any    `json:"spec,optional"` // 可选：目标资源引用（JSON：id/name 等）
}

// FavoriteResp 收藏详情/列表响应
type FavoriteResp struct {
	ID        string    `json:"id"`
	UserID    string    `json:"userId"`
	Type      string    `json:"type"`
	Spec      any       `json:"spec"`
	CreatedAt time.Time `json:"createdAt"`
}

// ---- F2：Quick Start 向导（5 步北极星主路径）----

// QuickStartReq GET /api/v1/quickstart —— action 指定要查看的步骤（upload-dataset/training/compare-experiment/deploy-inference/api-call）
type QuickStartReq struct {
	Action string `form:"action"` // 可选：upload-dataset | training | compare-experiment | deploy-inference | api-call（空 = 返回全部步骤）
}

// QuickStartResp Quick Start 向导响应
type QuickStartResp struct {
	Steps []QuickStartStep `json:"steps"` // 向导步骤列表
}

// QuickStartStep 单个向导步骤
type QuickStartStep struct {
	Action      string `json:"action"`          // 步骤标识（upload-dataset/training/compare-experiment/deploy-inference/api-call）
	Title       string `json:"title"`           // 步骤标题
	Message     string `json:"message"`         // 步骤说明
	Route       string `json:"route,omitempty"` // 前端可跳转的页面路由
	ExampleSpec any    `json:"exampleSpec"`     // 该步骤的示例 spec（JSON）
}

// ---- F3：实时进度流（结构化 SSE）----

// ProgressEvent SSE 推送的结构化进度事件
type ProgressEvent struct {
	Type string         `json:"type"` // 事件类型（progress/loss/epoch/eta/status/complete）
	Data map[string]any `json:"data"` // 事件载荷（结构化字段）
}

// ---- F4：模板画廊 ----

// TemplateGalleryReq GET /api/v1/templates/gallery —— 按分类过滤（空 = 全部）
type TemplateGalleryReq struct {
	Category string `form:"category"`
}

// TemplateGalleryItem 画廊中的单个预置模板
type TemplateGalleryItem struct {
	Name        string `json:"name"`        // 模板名称（echo/MNIST/DDP/qwen/批量推理/数据预处理）
	Category    string `json:"category"`    // 分类（llm/vision/training/data/batch）
	Description string `json:"description"` // 用途说明
	ExampleSpec any    `json:"exampleSpec"` // 示例 spec（JSON）
}

// TemplateGalleryResp GET /api/v1/templates/gallery 响应
type TemplateGalleryResp struct {
	Items []TemplateGalleryItem `json:"items"`
}

// ---- F5：批量推理 API ----

// BatchInferenceReq POST /v1/chat/completions/batch —— 批量推理请求
type BatchInferenceReq struct {
	Items []PlaygroundReq `json:"items"` // 必填：批量推理项列表
}

// BatchInferenceResp 批量推理提交响应（异步处理，返回 batch_id）
type BatchInferenceResp struct {
	BatchID string `json:"batchId"` // 批量任务 ID
	Count   int    `json:"count"`   // 批量项数量
}

// BatchInferenceStatus GET /v1/batch/:id 批量推理任务状态
type BatchInferenceStatus struct {
	BatchID   string        `json:"batchId"`
	Status    string        `json:"status"` // pending | running | completed | failed
	Total     int           `json:"total"`
	Completed int           `json:"completed"`         // 已处理条数 = succeeded + failed
	Succeeded int           `json:"succeeded"`         // 成功条数（HTTP 2xx）
	Failed    int           `json:"failed"`            // 失败条数（HTTP 非 2xx）
	Results   []BatchResult `json:"results,omitempty"` // 各项结果
	CreatedAt time.Time     `json:"createdAt"`
}

// BatchResult 单个批量推理结果
type BatchResult struct {
	Index            int     `json:"index"`
	Model            string  `json:"model"`
	Provider         string  `json:"provider,omitempty"`
	Content          string  `json:"content"`
	Status           int     `json:"status"`
	LatencyMs        float64 `json:"latencyMs,omitempty"`
	PromptTokens     int     `json:"promptTokens,omitempty"`
	CompletionTokens int     `json:"completionTokens,omitempty"`
	Error            string  `json:"error,omitempty"`
}

// ---- F6：训练成本预估器 ----

// CostEstimateReq GET /api/v1/training/cost-estimate 查询参数
type CostEstimateReq struct {
	Workers        int   `form:"workers"`        // 必填：worker 数
	GPUPerWorker   int   `form:"gpuPerWorker"`   // 必填：每 worker GPU 数
	TimeoutSeconds int64 `form:"timeoutSeconds"` // 必填：超时秒数
}

// CostEstimateResp 成本预估响应
type CostEstimateResp struct {
	GPUHours      float64 `json:"gpuHours"`      // GPU 小时数
	EstimatedCost float64 `json:"estimatedCost"` // 预估成本（USD）
}

// ---- F7：模型版本对比 ----

// ModelVersionCompareReq GET /api/v1/models/:name/versions/compare 查询参数
type ModelVersionCompareReq struct {
	V1 string `form:"v1"` // 必填：版本 1
	V2 string `form:"v2"` // 必填：版本 2
}

// ModelVersionCompareItem 单个版本的对比指标
type ModelVersionCompareItem struct {
	Version        string  `json:"version"`          // 模型版本
	RunID          string  `json:"runId,omitempty"`  // 来源 MLflow Run ID
	AvgScore       float64 `json:"avgScore"`         // 评测平均分
	AvgLatencyMs   float64 `json:"avgLatencyMs"`     // 平均延迟（ms）
	PromptTokens   int64   `json:"promptTokens"`     // 输入 token 总量
	CompletionToks int64   `json:"completionTokens"` // 输出 token 总量
	RequestCount   int64   `json:"requestCount"`     // 请求数
	TotalCost      float64 `json:"totalCost"`        // 总成本（USD）
}

// ModelVersionCompareResp 版本对比响应
type ModelVersionCompareResp struct {
	Model string                   `json:"model"`
	V1    *ModelVersionCompareItem `json:"v1"`
	V2    *ModelVersionCompareItem `json:"v2"`
}

// ---- F11：Webhook 模板库 ----

// WebhookTemplateReq POST /api/v1/webhook-templates 创建自定义 Webhook 模板
type WebhookTemplateReq struct {
	Name            string         `json:"name"`            // 必填：模板名称
	EventType       string         `json:"eventType"`       // 必填：事件类型（task.failed/inference.error/training.completed...）
	URLTemplate     string         `json:"urlTemplate"`     // 必填：URL 模板（含 {{事件字段}} 占位符）
	PayloadTemplate map[string]any `json:"payloadTemplate"` // 必填：payload 模板（JSON）
}

// WebhookTemplateResp Webhook 模板详情/列表响应
type WebhookTemplateResp struct {
	ID              string         `json:"id"`
	Name            string         `json:"name"`
	EventType       string         `json:"eventType"`
	URLTemplate     string         `json:"urlTemplate"`
	PayloadTemplate map[string]any `json:"payloadTemplate"`
	CreatedAt       time.Time      `json:"createdAt"`
}

// ---- M1：模型版本管理（消融实验/变量控制）----

// CreateModelVersionReq POST /api/v1/model-versions —— 创建模型版本
type CreateModelVersionReq struct {
	ID                string `json:"id"`                // 可选：版本 ID（缺省由服务端生成唯一 ID）
	ModelName         string `json:"modelName"`         // 必填：模型名
	Version           string `json:"version"`           // 可选：版本标识（缺省自动生成 vN）
	TrainingJobID     string `json:"trainingJobId"`     // 可选：关联训练任务 ID
	WeightPath        string `json:"weightPath"`        // 可选：权重文件路径（本地文件自动归档，s3:// 记录外部引用）
	Metrics           any    `json:"metrics"`           // 可选：评测指标（JSON）
	Hyperparams       any    `json:"hyperparams"`       // 可选：超参数配置（JSON）
	AblationGroup     string `json:"ablationGroup"`     // 可选：消融实验组名
	AblationVars      any    `json:"ablationVars"`      // 可选：消融变量差异（JSON；缺省相对基线自动计算）
	BaselineVersionID string `json:"baselineVersionId"` // 可选：显式指定消融基线版本 ID（缺省取组内最早版本）
	ExperimentBatch   string `json:"experimentBatch"`   // 可选：实验批次
	Iteration         int    `json:"iteration"`         // 可选：迭代次数
	Experimenter      string `json:"experimenter"`      // 可选：实验人员
	Description       string `json:"description"`       // 可选：版本说明
	ProjectID         string `json:"projectId"`         // 可选：所属项目 ID（需为项目 owner/成员）
}

// ModelVersionResp 模型版本详情/列表响应
type ModelVersionResp struct {
	ID                string    `json:"id"`
	ModelName         string    `json:"modelName"`
	Version           string    `json:"version"`
	TrainingJobID     string    `json:"trainingJobId"`
	WeightPath        string    `json:"weightPath"`
	WeightArchivePath string    `json:"weightArchivePath"`
	WeightSHA256      string    `json:"weightSha256"`
	WeightSize        int64     `json:"weightSize"`
	ArchiveStatus     string    `json:"archiveStatus"`
	Metrics           any       `json:"metrics"`
	Hyperparams       any       `json:"hyperparams"`
	AblationGroup     string    `json:"ablationGroup"`
	AblationVars      any       `json:"ablationVars"`
	BaselineVersionID string    `json:"baselineVersionId"`
	ExperimentBatch   string    `json:"experimentBatch"`
	Iteration         int       `json:"iteration"`
	Experimenter      string    `json:"experimenter"`
	Description       string    `json:"description"`
	ProjectID         string    `json:"projectId,omitempty"`
	CreatedBy         string    `json:"createdBy,omitempty"`
	CreatedAt         time.Time `json:"createdAt"`
}

// AblationGroupResp 消融实验组摘要
type AblationGroupResp struct {
	Group             string    `json:"group"`
	ModelName         string    `json:"modelName"`
	VersionCount      int       `json:"versionCount"`
	BaselineVersionID string    `json:"baselineVersionId"`
	LatestCreatedAt   time.Time `json:"latestCreatedAt"`
}

// AblationCompareResp 消融实验组版本对比响应
type AblationCompareResp struct {
	Group           string                      `json:"group"`           // 消融实验组名
	BaselineID      string                      `json:"baselineId"`      // 基线版本 ID
	BaselineVersion string                      `json:"baselineVersion"` // 基线版本标识
	Versions        []*ModelVersionResp         `json:"versions"`        // 组下全部版本
	Diffs           []ModelVersionDiff          `json:"diffs"`           // 相邻版本变量差异（兼容旧契约）
	Comparisons     []AblationVersionComparison `json:"comparisons"`     // 每个版本相对基线的变量差异与指标
}

// AblationVersionComparison 单个消融版本相对基线的差异与指标变化
type AblationVersionComparison struct {
	VersionID      string             `json:"versionId"`
	Version        string             `json:"version"`
	IsBaseline     bool               `json:"isBaseline"`
	Diffs          []ModelVersionDiff `json:"diffs"`
	MetricDeltas   map[string]float64 `json:"metricDeltas"`   // 相对基线的数值指标增量（当前 - 基线）
	ChangedMetrics []string           `json:"changedMetrics"` // 发生变化的指标名
}

// ModelVersionDiff 两个版本的变量差异
type ModelVersionDiff struct {
	Field  string `json:"field"`  // 变量名
	Value1 any    `json:"value1"` // 版本 1 的值
	Value2 any    `json:"value2"` // 版本 2 的值
	Diff   any    `json:"diff"`   // 差异说明
}

// ---- M2：实验数据全链路关联 ----

// CreateExperimentDataReq POST /api/v1/experiment-data —— 创建实验数据记录
type CreateExperimentDataReq struct {
	ID                   string `json:"id"`                   // 可选：数据 ID（缺省由服务端生成）
	DataVersion          string `json:"dataVersion"`          // 可选：数据版本标识（缺省自动生成 dv-N）
	SourceDataset        string `json:"sourceDataset"`        // 可选：来源数据集
	SourceDatasetVersion string `json:"sourceDatasetVersion"` // 可选：来源数据集版本
	ModelVersionID       string `json:"modelVersionId"`       // 可选：关联的模型版本 ID
	WeightPath           string `json:"weightPath"`           // 可选：权重文件路径（缺省继承模型版本）
	Hyperparams          any    `json:"hyperparams"`          // 可选：超参数配置（JSON；缺省继承模型版本）
	TrainingEnv          any    `json:"trainingEnv"`          // 可选：训练环境信息（JSON）
	Experimenter         string `json:"experimenter"`         // 可选：实验人员
	Metrics              any    `json:"metrics"`              // 可选：实验指标（JSON）
	ExperimentBatch      string `json:"experimentBatch"`      // 可选：实验批次
	TrainingJobID        string `json:"trainingJobId"`        // 可选：关联训练任务 ID
	CodeVersion          string `json:"codeVersion"`          // 可选：代码版本（commit/tag）
	Description          string `json:"description"`          // 可选：说明
	ProjectID            string `json:"projectId"`            // 可选：所属项目 ID（需为项目 owner/成员）
}

// ExperimentDataResp 实验数据详情/列表响应
type ExperimentDataResp struct {
	ID                   string            `json:"id"`
	DataVersion          string            `json:"dataVersion"`
	SourceDataset        string            `json:"sourceDataset"`
	SourceDatasetVersion string            `json:"sourceDatasetVersion"`
	ModelVersionID       string            `json:"modelVersionId"`
	WeightPath           string            `json:"weightPath"`
	Hyperparams          any               `json:"hyperparams"`
	TrainingEnv          any               `json:"trainingEnv"`
	Experimenter         string            `json:"experimenter"`
	Metrics              any               `json:"metrics"`
	ExperimentBatch      string            `json:"experimentBatch"`
	TrainingJobID        string            `json:"trainingJobId"`
	CodeVersion          string            `json:"codeVersion"`
	Description          string            `json:"description"`
	ProjectID            string            `json:"projectId,omitempty"`
	CreatedBy            string            `json:"createdBy,omitempty"`
	CreatedAt            time.Time         `json:"createdAt"`
	ModelVersion         *ModelVersionResp `json:"modelVersion,omitempty"`
}

// ExperimentLineageEdgeResp 实验关系映射边响应
type ExperimentLineageEdgeResp struct {
	ID         int64          `json:"id,omitempty"`
	SourceType string         `json:"sourceType"`
	SourceID   string         `json:"sourceId"`
	TargetType string         `json:"targetType"`
	TargetID   string         `json:"targetId"`
	Relation   string         `json:"relation"`
	Metadata   map[string]any `json:"metadata"`
	CreatedAt  time.Time      `json:"createdAt,omitempty"`
}

// ExperimentLineageResp GET /api/v1/experiment-data/:id/lineage —— 完整链路响应
type ExperimentLineageResp struct {
	ExperimentData *ExperimentDataResp         `json:"experimentData"`
	ModelVersion   *ModelVersionResp           `json:"modelVersion,omitempty"`
	Relations      []ExperimentLineageEdgeResp `json:"relations"`
	RelatedData    []*ExperimentDataResp       `json:"relatedData"` // 同模型版本或同批次的关联实验数据
}

// ---- M3：导出工具集 ----

// CreateExportJobReq POST /api/v1/exports —— 创建导出任务
type CreateExportJobReq struct {
	ID        string   `json:"id"`        // 可选：导出任务 ID（缺省由服务端生成）
	Type      string   `json:"type"`      // 必填：model_version | experiment_data | batch
	TargetIDs []string `json:"targetIds"` // 必填：导出目标 ID 列表
	Format    string   `json:"format"`    // 可选：导出格式（zip/tar/tar.gz，默认 zip）
	DestPath  string   `json:"destPath"`  // 可选：导出根目录下的相对子路径
	ProjectID string   `json:"projectId"` // 可选：所属项目 ID（需为项目 owner/成员）
}

// ExportJobResp 导出任务详情/列表响应
type ExportJobResp struct {
	ID         string    `json:"id"`
	Type       string    `json:"type"`
	TargetIDs  []string  `json:"targetIds"`
	Format     string    `json:"format"`
	DestPath   string    `json:"destPath"`
	Status     string    `json:"status"`
	ResultPath string    `json:"resultPath"`
	Error      string    `json:"error"`
	ProjectID  string    `json:"projectId,omitempty"`
	CreatedBy  string    `json:"createdBy,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// ---- IDE：工作空间 ----

// CreateWorkspaceReq POST /api/v1/workspaces
type CreateWorkspaceReq struct {
	ID          string `json:"id"`          // 必填：工作空间 ID（幂等键）
	Name        string `json:"name"`        // 必填：名称
	Description string `json:"description"` // 可选：描述
	Config      any    `json:"config"`      // 可选：环境配置（JSON）
}

// UpdateWorkspaceReq PUT /api/v1/workspaces/:id
type UpdateWorkspaceReq struct {
	Name        string `json:"name"`        // 必填：名称
	Description string `json:"description"` // 可选：描述
	Config      any    `json:"config"`      // 可选：环境配置（JSON）
}

// WorkspaceResp 工作空间详情/列表响应
type WorkspaceResp struct {
	ID          string    `json:"id"`
	UserID      string    `json:"userId"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Config      any       `json:"config"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// ---- IDE：仓库 ----

// CreateRepositoryReq POST /api/v1/workspaces/:id/repos
type CreateRepositoryReq struct {
	ID          string `json:"id"`          // 必填：仓库 ID（幂等键）
	Name        string `json:"name"`        // 必填：仓库名
	Description string `json:"description"` // 可选：描述
	Language    string `json:"language"`    // 可选：主语言
	Config      any    `json:"config"`      // 可选：依赖环境/配置参数（JSON）
}

// UpdateRepositoryReq PUT /api/v1/repos/:id
type UpdateRepositoryReq struct {
	Name        string `json:"name"`        // 必填：仓库名
	Description string `json:"description"` // 可选：描述
	Language    string `json:"language"`    // 可选：主语言
	Config      any    `json:"config"`      // 可选：隔离的依赖环境/配置参数（JSON）
}

// RepositoryResp 仓库详情/列表响应
type RepositoryResp struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspaceId"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Language    string    `json:"language"`
	Config      any       `json:"config"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// ---- IDE：文件 ----

// SaveRepoFileReq PUT /api/v1/repos/:id/file?path= 或 /files/:path
type SaveRepoFileReq struct {
	Content string `json:"content"`         // 文件内容（目录为空）
	IsDir   bool   `json:"isDir,omitempty"` // 可选：创建目录
}

// CreateDirReq POST /api/v1/repos/:id/files/mkdir
type CreateDirReq struct {
	Path string `json:"path"` // 必填：目录相对路径（如 src/models）
}

// MoveRepoPathReq POST /api/v1/repos/:id/files/move
type MoveRepoPathReq struct {
	From string `json:"from"` // 必填：源路径
	To   string `json:"to"`   // 必填：目标路径
}

// ---- IDE：版本控制 ----

// CreateCommitReq POST /api/v1/repos/:id/commits
type CreateCommitReq struct {
	Message string       `json:"message"`         // 必填：提交说明
	Files   []CommitFile `json:"files,omitempty"` // 可选：兼容旧客户端；留空时由快照自动计算
}

// CommitFile commit 中的单个文件变更
type CommitFile struct {
	Path   string `json:"path"`   // 文件路径
	Action string `json:"action"` // added | modified | deleted
}

// CommitResp commit 详情响应
type CommitResp struct {
	ID         int64     `json:"id"`
	RepoID     string    `json:"repoId"`
	Hash       string    `json:"hash"`
	ParentHash string    `json:"parentHash"`
	Message    string    `json:"message"`
	Author     string    `json:"author"`
	Files      any       `json:"files"`
	CreatedAt  time.Time `json:"createdAt"`
}

// DiffResp commit diff 响应（真实内容级差异）
type DiffResp struct {
	Hash       string     `json:"hash"`
	ParentHash string     `json:"parentHash"`
	Message    string     `json:"message"`
	Author     string     `json:"author"`
	CreatedAt  time.Time  `json:"createdAt"`
	Stats      DiffStats  `json:"stats"`
	Files      []DiffFile `json:"files"`
}

// DiffStats 汇总统计
type DiffStats struct {
	FilesChanged int `json:"filesChanged"`
	Additions    int `json:"additions"`
	Deletions    int `json:"deletions"`
}

// DiffFile diff 中的单个文件差异
type DiffFile struct {
	Path       string     `json:"path"`
	Action     string     `json:"action"` // added | modified | deleted
	OldContent string     `json:"oldContent"`
	NewContent string     `json:"newContent"`
	OldLine    int        `json:"oldLine"` // 旧文件行数（兼容字段）
	NewLine    int        `json:"newLine"` // 新文件行数（兼容字段）
	Additions  int        `json:"additions"`
	Deletions  int        `json:"deletions"`
	Lines      []DiffLine `json:"lines"` // 逐行差异（含行号），供前端着色渲染
}

// DiffLine 行级差异
type DiffLine struct {
	Type    string `json:"type"` // equal | add | del
	OldLine int    `json:"oldLine,omitempty"`
	NewLine int    `json:"newLine,omitempty"`
	Content string `json:"content"`
}

// ---- IDE：实验运行 ----

// CreateExperimentRunReq POST /api/v1/repos/:id/experiment-runs
type CreateExperimentRunReq struct {
	ID          string `json:"id"`                    // 必填：运行 ID（幂等键）
	Name        string `json:"name,omitempty"`        // 可选：实验名称
	Type        string `json:"type"`                  // 必填：training | inference
	CommitHash  string `json:"commitHash,omitempty"`  // 可选：基于哪个 commit（空则取最新 commit 或工作区）
	ModelWeight string `json:"modelWeight,omitempty"` // 可选：指定模型权重路径
	Params      any    `json:"params,omitempty"`      // 可选：运行参数（lr/epochs/batch_size/command 等）
	EnvConfig   any    `json:"envConfig,omitempty"`   // 可选：环境配置（image/workers/gpuPerWorker/env 等）
}

// ExperimentRunResp 实验运行详情/列表响应
type ExperimentRunResp struct {
	ID            string    `json:"id"`
	RepoID        string    `json:"repoId"`
	CommitHash    string    `json:"commitHash"`
	Type          string    `json:"type"`
	ModelWeight   string    `json:"modelWeight"`
	Params        any       `json:"params"`
	EnvConfig     any       `json:"envConfig"`
	TrainingJobID string    `json:"trainingJobId"`
	Status        string    `json:"status"`
	Result        any       `json:"result"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

// ---- IDE：AI 辅助 ----

// AIAssistReq POST /api/v1/ai/assist
type AIAssistReq struct {
	Action         string        `json:"action"`                   // 必填：complete | fix | generate | explain | chat | review（search 为兼容旧客户端保留）
	Code           string        `json:"code,omitempty"`           // 当前代码或用户选取的代码片段
	Language       string        `json:"language,omitempty"`       // 可选：代码语言
	Context        string        `json:"context,omitempty"`        // 可选：上下文（如错误信息/文件路径）
	Prompt         string        `json:"prompt,omitempty"`         // 可选：生成/问答提示
	FileName       string        `json:"fileName,omitempty"`       // 可选：当前文件名
	Model          string        `json:"model,omitempty"`          // 可选：指定模型别名（默认 ai.assistModel）
	Temperature    *float64      `json:"temperature,omitempty"`    // 可选：采样温度
	MaxTokens      int           `json:"maxTokens,omitempty"`      // 可选：最大输出 token
	WebSearch      bool          `json:"webSearch,omitempty"`      // 可选：联网检索开关，开启时将检索结果注入模型输入
	History        []ChatMessage `json:"history,omitempty"`        // 可选：多轮对话上下文
	References     []AIReference `json:"references,omitempty"`     // 可选：AI 输入框引用的代码文件
	ConversationID string        `json:"conversationId,omitempty"` // 可选：继续已有会话；为空且启用持久化时自动新建
	RepoID         string        `json:"repoId,omitempty"`         // 可选：所属代码仓库（用于会话列表归属）
	UserMessage    string        `json:"userMessage,omitempty"`    // 可选：用户消息的展示文本（用于会话记录）
}

// AIReference AI 输入框引用的代码文件
type AIReference struct {
	Path     string `json:"path"`
	Content  string `json:"content"`
	Language string `json:"language,omitempty"`
}

// AISkillOption AI 助手内置技能目录项
type AISkillOption struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Action      string `json:"action"` // 对应的 AIAssistReq.Action
	NeedsPrompt bool   `json:"needsPrompt,omitempty"`
	Builtin     bool   `json:"builtin"`
}

// AISource 联网检索来源
type AISource struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

// AIAssistResp AI 辅助响应
type AIAssistResp struct {
	Action           string     `json:"action,omitempty"`
	Suggestion       string     `json:"suggestion"`             // AI 建议代码/回答
	Explanation      string     `json:"explanation"`            // 解释说明
	Model            string     `json:"model,omitempty"`        // 实际路由模型
	Provider         string     `json:"provider,omitempty"`     // 实际 provider
	LatencyMs        float64    `json:"latencyMs,omitempty"`    // 总延迟
	PromptTokens     int        `json:"promptTokens,omitempty"` // 输入 token
	CompletionTokens int        `json:"completionTokens,omitempty"`
	TotalCost        float64    `json:"totalCost,omitempty"`
	Sources          []AISource `json:"sources,omitempty"`        // 联网检索来源
	Warnings         []string   `json:"warnings,omitempty"`       // 降级提示（如搜索失败）
	ConversationID   string     `json:"conversationId,omitempty"` // 会话 ID（启用持久化时返回）
}

// ---- IDE：AI 对话会话持久化 ----

// AIConversationResp AI 对话会话摘要
type AIConversationResp struct {
	ID        string    `json:"id"`
	RepoID    string    `json:"repoId"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// AIConversationMessageResp AI 对话消息
type AIConversationMessageResp struct {
	ID        int64           `json:"id"`
	Role      string          `json:"role"`
	Content   string          `json:"content"`
	Meta      json.RawMessage `json:"meta"`
	CreatedAt time.Time       `json:"createdAt"`
}

// AIConversationListResp GET /api/v1/ai/conversations
type AIConversationListResp struct {
	Items []AIConversationResp `json:"items"`
}

// AIConversationMessagesResp GET /api/v1/ai/conversations/:id/messages
type AIConversationMessagesResp struct {
	Conversation AIConversationResp          `json:"conversation"`
	Items        []AIConversationMessageResp `json:"items"`
}

// AIConversationRenameReq PUT /api/v1/ai/conversations/:id
type AIConversationRenameReq struct {
	Title string `json:"title"`
}

// AIModelOption AI 助手可选模型
type AIModelOption struct {
	ID            string   `json:"id"`
	Label         string   `json:"label,omitempty"`  // 展示名称（平台内置模型 / 用户 API 模型名称）
	Source        string   `json:"source,omitempty"` // platform | custom
	Capabilities  []string `json:"capabilities,omitempty"`
	ContextWindow int      `json:"contextWindow,omitempty"`
	Providers     []string `json:"providers,omitempty"`
	HasLocal      bool     `json:"hasLocal,omitempty"`
}

// AIProviderOption AI 助手可选大模型提供方（密钥脱敏）
type AIProviderOption struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	BaseURL  string `json:"baseUrl,omitempty"`
	HasKey   bool   `json:"hasKey"`
	Disabled bool   `json:"disabled"`
	Healthy  bool   `json:"configured"`
}

// AIAssistConfigResp GET /api/v1/ai/assist/config
type AIAssistConfigResp struct {
	DefaultModel       string             `json:"defaultModel"`
	Models             []AIModelOption    `json:"models"`
	Providers          []AIProviderOption `json:"providers"`
	Skills             []AISkillOption    `json:"skills"`
	WebSearchEnabled   bool               `json:"webSearchEnabled"`
	WebSearchEndpoint  string             `json:"webSearchEndpoint,omitempty"`
	MaxCodeBytes       int                `json:"maxCodeBytes"`
	MaxContextBytes    int                `json:"maxContextBytes"`
	MaxReferenceFiles  int                `json:"maxReferenceFiles"`
	MaxReferenceBytes  int                `json:"maxReferenceBytes"`
	PerUserRPM         int                `json:"perUserRpm,omitempty"`
	PerUserConcurrency int                `json:"perUserConcurrency,omitempty"`
	PerUserDailyTokens int                `json:"perUserDailyTokens,omitempty"`
	RequestTimeoutSec  int                `json:"requestTimeoutSeconds,omitempty"`
}

// AIProviderReq 创建/更新用户接入的 OpenAI 兼容 API 模型（API Key 可选：更新时留空表示保持不变）
type AIProviderReq struct {
	Name    string `json:"name"`              // 展示名称
	BaseURL string `json:"baseUrl"`           // OpenAI 兼容 API 根地址，例如 https://api.openai.com/v1
	Model   string `json:"model"`             // 模型名，例如 gpt-4o-mini
	APIKey  string `json:"apiKey,omitempty"`  // API Key（不落日志；更新时留空保持不变）
	Enabled *bool  `json:"enabled,omitempty"` // 是否启用
}

// AIProviderResp 用户 API 模型配置（脱敏，绝不返回密钥）
type AIProviderResp struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	BaseURL   string `json:"baseUrl"`
	Model     string `json:"model"`
	HasKey    bool   `json:"hasKey"`
	Enabled   bool   `json:"enabled"`
	CreatedAt string `json:"createdAt,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

// AIProviderListResp GET /api/v1/ai/providers
type AIProviderListResp struct {
	Items []AIProviderResp `json:"items"`
}

// ---- 表单全局选项目录（前后端单一事实源，避免前端硬编码枚举/默认值与后端漂移）----

// FormOptionsResp GET /api/v1/form-options
// 静态枚举、镜像默认值来自后端配置/校验常量；动态候选仅汇总当前用户有权访问的资源。
// ClusterGPUCapacityResp GET /api/v1/cluster/gpu-capacity —— 实时 GPU 算力概览
type ClusterGPUCapacityResp struct {
	Supported              bool   `json:"supported"`
	Reason                 string `json:"reason,omitempty"`
	Source                 string `json:"source,omitempty"` // kubernetes | node-agent
	Namespace              string `json:"namespace"`
	GPUModel               string `json:"gpuModel,omitempty"`
	NodeCount              int    `json:"nodeCount,omitempty"`
	UpdatedAt              string `json:"updatedAt,omitempty"`
	TotalGPUs              int    `json:"totalGpus"`
	UsedGPUs               int    `json:"usedGpus"`
	AvailableGPUs          int    `json:"availableGpus"`
	NamespaceQuotaGPUs     int    `json:"namespaceQuotaGpus"`
	NamespaceUsedGPUs      int    `json:"namespaceUsedGpus"`
	NamespaceAvailableGPUs int    `json:"namespaceAvailableGpus"`
	MyRemainingGPUs        int    `json:"myRemainingGpus"`
	MaxGPUPerWorker        int    `json:"maxGpuPerWorker"`
}

// GPUProcessResp 是 GPU 上占用显存的计算进程信息（管理员算力节点页展示）。
type GPUProcessResp struct {
	PID      int    `json:"pid"`
	Name     string `json:"name"`
	MemoryMB int    `json:"memoryMb"`
}

// GPUDeviceResp 是单张算力卡的实时状态。
type GPUDeviceResp struct {
	Index             int              `json:"index"`
	UUID              string           `json:"uuid"`
	Model             string           `json:"model"`
	MemoryTotalMB     int              `json:"memoryTotalMb"`
	MemoryUsedMB      int              `json:"memoryUsedMb"`
	MemoryFreeMB      int              `json:"memoryFreeMb"`
	GPUUtilPercent    int              `json:"gpuUtilPercent"`
	MemoryUtilPercent int              `json:"memoryUtilPercent"`
	TemperatureC      int              `json:"temperatureC"`
	PowerDrawW        float64          `json:"powerDrawW"`
	PowerLimitW       float64          `json:"powerLimitW"`
	Occupied          bool             `json:"occupied"`
	Processes         []GPUProcessResp `json:"processes,omitempty"`
}

// GPUNodeResp 是一个算力节点及其全部 GPU 卡状态。
type GPUNodeResp struct {
	NodeID          string          `json:"nodeId"`
	NodeName        string          `json:"nodeName,omitempty"`
	Address         string          `json:"address,omitempty"`
	DriverVersion   string          `json:"driverVersion,omitempty"`
	CudaVersion     string          `json:"cudaVersion,omitempty"`
	Online          bool            `json:"online"`
	LastReportAt    string          `json:"lastReportAt"`
	LastSeenSeconds int64           `json:"lastSeenSeconds"`
	GPUs            []GPUDeviceResp `json:"gpus"`
}

// ClusterNodesResp GET /api/v1/cluster/nodes —— 管理员节点与算力卡状态页
type ClusterNodesResp struct {
	Supported     bool          `json:"supported"`
	Reason        string        `json:"reason,omitempty"`
	Source        string        `json:"source,omitempty"`
	UpdatedAt     string        `json:"updatedAt,omitempty"`
	TotalNodes    int           `json:"totalNodes"`
	OnlineNodes   int           `json:"onlineNodes"`
	TotalGPUs     int           `json:"totalGpus"`
	UsedGPUs      int           `json:"usedGpus"`
	AvailableGPUs int           `json:"availableGpus"`
	Nodes         []GPUNodeResp `json:"nodes"`
}

type FormOptionsResp struct {
	FinetuneTypes         []string `json:"finetuneTypes"`
	APIKeyScopes          []string `json:"apiKeyScopes"`
	ExportTypes           []string `json:"exportTypes"`
	ExportFormats         []string `json:"exportFormats"`
	DefaultTrainingImage  string   `json:"defaultTrainingImage"`
	DefaultInferenceImage string   `json:"defaultInferenceImage"`
	TrainingImages        []string `json:"trainingImages"`
	InferenceImages       []string `json:"inferenceImages"`
	TaskImages            []string `json:"taskImages"`
	ExperimentNames       []string `json:"experimentNames"`
	TrainingJobIDs        []string `json:"trainingJobIds"`
	ModelNames            []string `json:"modelNames"`
	AblationGroups        []string `json:"ablationGroups"`
	ExperimentBatches     []string `json:"experimentBatches"`
	Experimenters         []string `json:"experimenters"`
	MetricNames           []string `json:"metricNames"`
	HyperparameterNames   []string `json:"hyperparameterNames"`
	DataVersions          []string `json:"dataVersions"`
	SourceDatasets        []string `json:"sourceDatasets"`
	SourceDatasetVersions []string `json:"sourceDatasetVersions"`
	CodeVersions          []string `json:"codeVersions"`
	Submitters            []string `json:"submitters"`
	ConcurrencyGroups     []string `json:"concurrencyGroups"`
}
