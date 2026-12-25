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
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	KeyPrefix     string     `json:"keyPrefix"`
	KeyHash       string     `json:"-"`
	Project       string     `json:"project"`
	Scopes        []string   `json:"scopes,omitempty"`
	AllowedModels []string   `json:"allowedModels,omitempty"`
	RPMLimit      int        `json:"rpmLimit,omitempty"`
	TPMLimit      int        `json:"tpmLimit,omitempty"`
	TokenBudget   int64      `json:"tokenBudget,omitempty"`
	Enabled       bool       `json:"enabled"`
	ExpiresAt     *time.Time `json:"expiresAt,omitempty"`
	CreatedBy     string     `json:"createdBy,omitempty"`
	CreatedAt     time.Time  `json:"createdAt"`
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
	CreatedAt     time.Time       `json:"createdAt"`
	UpdatedAt     time.Time       `json:"updatedAt"`
}
