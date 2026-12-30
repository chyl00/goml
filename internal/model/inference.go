// 阶段 C：推理服务领域模型（对应 InferenceService CRD 与 PG inference_service 表）
package model

import (
	"encoding/json"
	"time"
)

const (
	InferencePhasePending  = "Pending"
	InferencePhaseRunning  = "Running"
	InferencePhaseDegraded = "Degraded"
	InferencePhaseFailed   = "Failed"
)

// InferenceAutoscaling 基于延迟 / 并发 / GPU KV Cache 的自定义弹性伸缩配置
type InferenceAutoscaling struct {
	Enabled                bool    `json:"enabled"`
	TargetLatencyMs        int     `json:"targetLatencyMs,omitempty"`        // p95 延迟阈值（毫秒）
	TargetConcurrency      int     `json:"targetConcurrency,omitempty"`      // 单副本入口并发阈值
	TargetGPUCacheUsage    float64 `json:"targetGpuCacheUsage,omitempty"`    // KV Cache / 显存使用率阈值（如 0.8）
	ScaleUpCooldownSeconds int     `json:"scaleUpCooldownSeconds,omitempty"` // 扩容冷却（秒）
	ScaleDownAfterSeconds  int     `json:"scaleDownAfterSeconds,omitempty"`  // 空闲缩容等待（秒）
}

// InferenceService 推理服务（模型部署配置化 + 版本 + 扩缩容 + 网关路由元数据）
type InferenceService struct {
	ID              string               `json:"id"`
	Name            string               `json:"name,omitempty"`
	ModelName       string               `json:"modelName"`    // OpenAI API 中使用的 model 名（网关路由键）
	ModelVersion    string               `json:"modelVersion"` // v1 / v2 ...（更新触发滚动更新）
	Engine          string               `json:"engine"`       // vllm | openai-compatible | mock
	Backend         string               `json:"backend"`      // k8s | external
	Image           string               `json:"image,omitempty"`
	Command         []string             `json:"command,omitempty"`
	Args            []string             `json:"args,omitempty"`
	Port            int32                `json:"port"`
	Replicas        int32                `json:"replicas"`
	MinReplicas     int32                `json:"minReplicas"`
	MaxReplicas     int32                `json:"maxReplicas"`
	GPUPerReplica   int32                `json:"gpuPerReplica,omitempty"`
	Resources       map[string]string    `json:"resources,omitempty"`
	Env             map[string]string    `json:"env,omitempty"`
	Endpoint        string               `json:"endpoint,omitempty"`
	ServiceType     string               `json:"serviceType,omitempty"` // NodePort | ClusterIP
	NodePort        int32                `json:"nodePort,omitempty"`
	HealthPath      string               `json:"healthPath"`
	MaxConcurrency  int                  `json:"maxConcurrency"`
	Autoscaling     InferenceAutoscaling `json:"autoscaling"`
	CRDName         string               `json:"crdName,omitempty"`
	Phase           string               `json:"phase"`
	ReadyReplicas   int32                `json:"readyReplicas"`
	CurrentReplicas int32                `json:"currentReplicas"`
	Message         string               `json:"message,omitempty"`
	Submitter       string               `json:"submitter,omitempty"`
	// 阶段 C 优化：模型资产闭环（MLflow Registered Model 名称/版本 + 训练 Run ID）
	ModelVersionRef string `json:"modelVersionRef,omitempty"`
	SourceRunID     string `json:"sourceRunId,omitempty"`
	// 上一可用版本快照（版本/镜像/资产引用变化时保存，支持一键回滚）
	PreviousModelVersion    string `json:"previousModelVersion,omitempty"`
	PreviousModelVersionRef string `json:"previousModelVersionRef,omitempty"`
	PreviousSourceRunID     string `json:"previousSourceRunId,omitempty"`
	PreviousImage           string `json:"previousImage,omitempty"`
	// 模型版本固化：训练镜像 + checkpoint SHA256（部署时校验一致性）
	TrainingImage    string    `json:"trainingImage,omitempty"`
	CheckpointSHA256 string    `json:"checkpointSha256,omitempty"`
	CreatedAt        time.Time `json:"createdAt"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

// InferenceRequestLog 推理网关请求日志
type InferenceRequestLog struct {
	ID               int64     `json:"id"`
	RequestID        string    `json:"requestId"`
	Model            string    `json:"model"`
	ServiceID        string    `json:"serviceId"`
	Provider         string    `json:"provider,omitempty"`
	ModelVersion     string    `json:"modelVersion,omitempty"`
	APIKeyID         string    `json:"apiKeyId,omitempty"`
	Project          string    `json:"project,omitempty"`
	IsCanary         bool      `json:"isCanary,omitempty"`
	Status           int       `json:"status"`
	Stream           bool      `json:"stream"`
	PromptTokens     int       `json:"promptTokens"`
	CompletionTokens int       `json:"completionTokens"`
	CachedTokens     int       `json:"cachedTokens,omitempty"`
	PromptLength     int       `json:"promptLength,omitempty"` // 输入文本字符数（漂移监控采样）
	TTFTMs           float64   `json:"ttftMs"`
	TPOTMs           float64   `json:"tpotMs"`
	LatencyMs        float64   `json:"latencyMs"`
	TotalCost        float64   `json:"totalCost,omitempty"`
	ClientIP         string    `json:"clientIp"`
	Error            string    `json:"error,omitempty"`
	CreatedAt        time.Time `json:"createdAt"`
}

// InferenceAPIKey 推理网关 API Key（仅存哈希，支持项目/模型白名单/配额/预算）
type InferenceAPIKey struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	KeyPrefix       string     `json:"keyPrefix"`
	KeyHash         string     `json:"-"`
	Project         string     `json:"project"`
	Scopes          []string   `json:"scopes,omitempty"`
	AllowedModels   []string   `json:"allowedModels,omitempty"`
	AllowedProjects []string   `json:"allowedProjects,omitempty"` // F10：允许使用的项目列表（空 = 不限制）
	RPMLimit        int        `json:"rpmLimit,omitempty"`
	TPMLimit        int        `json:"tpmLimit,omitempty"`
	TokenBudget     int64      `json:"tokenBudget,omitempty"`
	Enabled         bool       `json:"enabled"`
	ExpiresAt       *time.Time `json:"expiresAt,omitempty"`
	CreatedBy       string     `json:"createdBy,omitempty"`
	CreatedAt       time.Time  `json:"createdAt"`
}

// InferenceUsage Token/成本台账（按请求记录 provider/模型版本/项目/API Key）
type InferenceUsage struct {
	ID               int64     `json:"id"`
	RequestID        string    `json:"requestId"`
	Provider         string    `json:"provider"`
	Model            string    `json:"model"`
	ModelVersion     string    `json:"modelVersion,omitempty"`
	ServiceID        string    `json:"serviceId,omitempty"`
	APIKeyID         string    `json:"apiKeyId,omitempty"`
	Project          string    `json:"project,omitempty"`
	Owner            string    `json:"owner,omitempty"` // 调用者 subject（用于普通用户查看自己的 AI 助手 / Playground 流水）
	PromptTokens     int       `json:"promptTokens"`
	CompletionTokens int       `json:"completionTokens"`
	CachedTokens     int       `json:"cachedTokens,omitempty"`
	InputCost        float64   `json:"inputCost"`
	OutputCost       float64   `json:"outputCost"`
	TotalCost        float64   `json:"totalCost"`
	LatencyMs        float64   `json:"latencyMs"`
	TTFTMs           float64   `json:"ttftMs"`
	TPOTMs           float64   `json:"tpotMs"`
	Status           int       `json:"status"`
	Stream           bool      `json:"stream"`
	IsCanary         bool      `json:"isCanary,omitempty"`
	FallbackFrom     string    `json:"fallbackFrom,omitempty"`
	Error            string    `json:"error,omitempty"`
	Source           string    `json:"source,omitempty"` // gateway | ai-assist | playground | batch | evaluation
	CreatedAt        time.Time `json:"createdAt"`
}

// InferenceEvaluation 推理评测任务（质量 + 延迟 + 成本；结果 JSON 存明细）
type InferenceEvaluation struct {
	ID            string          `json:"id"`
	Model         string          `json:"model"`
	Status        string          `json:"status"` // Pending | Running | Succeeded | Failed
	TotalSamples  int             `json:"totalSamples"`
	PassedSamples int             `json:"passedSamples"`
	PassRate      float64         `json:"passRate"`
	AvgScore      float64         `json:"avgScore"`
	AvgLatencyMs  float64         `json:"avgLatencyMs"`
	TotalCost     float64         `json:"totalCost"`
	Result        json.RawMessage `json:"result,omitempty"`
	Error         string          `json:"error,omitempty"`
	ProjectID     string          `json:"projectId,omitempty"` // 所属项目 ID
	CreatedBy     string          `json:"createdBy,omitempty"` // 创建者主体
	CreatedAt     time.Time       `json:"createdAt"`
	UpdatedAt     time.Time       `json:"updatedAt"`
}

// BatchInference 批量推理任务（F5）：异步处理，请求体存 JSONB，结果逐条回填
type BatchInference struct {
	ID        string          `json:"id"`                // 批量任务 ID（幂等键，客户端生成或服务端生成）
	Items     json.RawMessage `json:"items"`             // 批量请求项（[]PlaygroundReq）
	Status    string          `json:"status"`            // pending | running | completed | failed
	Owner     string          `json:"owner,omitempty"`   // 创建者 API Key ID（空 = 历史数据，不限制读取）
	Results   json.RawMessage `json:"results,omitempty"` // 批量结果（[]BatchResult）
	CreatedAt time.Time       `json:"createdAt"`
	UpdatedAt time.Time       `json:"updatedAt"`
}

// WebhookTemplate Webhook 模板库（F11）：预置/自定义的事件 → URL/payload 模板
type WebhookTemplate struct {
	ID              string         `json:"id"`              // 模板 ID
	Name            string         `json:"name"`            // 模板名称
	EventType       string         `json:"eventType"`       // 事件类型
	URLTemplate     string         `json:"urlTemplate"`     // URL 模板
	PayloadTemplate map[string]any `json:"payloadTemplate"` // payload 模板
	CreatedAt       time.Time      `json:"createdAt"`
}
