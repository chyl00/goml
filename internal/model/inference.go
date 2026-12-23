// 阶段 C：推理服务领域模型（对应 InferenceService CRD 与 PG inference_service 表）
package model

import "time"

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
	CreatedAt       time.Time            `json:"createdAt"`
	UpdatedAt       time.Time            `json:"updatedAt"`
}

// InferenceRequestLog 推理网关请求日志
type InferenceRequestLog struct {
	ID               int64     `json:"id"`
	RequestID        string    `json:"requestId"`
	Model            string    `json:"model"`
	ServiceID        string    `json:"serviceId"`
	Status           int       `json:"status"`
	Stream           bool      `json:"stream"`
	PromptTokens     int       `json:"promptTokens"`
	CompletionTokens int       `json:"completionTokens"`
	TTFTMs           float64   `json:"ttftMs"`
	TPOTMs           float64   `json:"tpotMs"`
	LatencyMs        float64   `json:"latencyMs"`
	ClientIP         string    `json:"clientIp"`
	Error            string    `json:"error,omitempty"`
	CreatedAt        time.Time `json:"createdAt"`
}
