// 阶段 C：InferenceService CRD Go 类型（serving.compute.io/v1alpha1）
// 与 deployments/inferenceservice-crd.yaml 的 OpenAPI schema 保持一致
package k8s

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// InferenceService 是推理服务声明式资源
type InferenceService struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   InferenceServiceSpec   `json:"spec,omitempty"`
	Status InferenceServiceStatus `json:"status,omitempty"`
}

// InferenceAutoscalingSpec 自定义弹性伸缩参数（延迟 / 并发 / GPU KV Cache）
type InferenceAutoscalingSpec struct {
	Enabled                bool    `json:"enabled,omitempty"`
	TargetLatencyMs        int32   `json:"targetLatencyMs,omitempty"`
	TargetConcurrency      int32   `json:"targetConcurrency,omitempty"`
	TargetGPUCacheUsage    float64 `json:"targetGpuCacheUsage,omitempty"`
	ScaleUpCooldownSeconds int32   `json:"scaleUpCooldownSeconds,omitempty"`
	ScaleDownAfterSeconds  int32   `json:"scaleDownAfterSeconds,omitempty"`
}

// InferenceServiceSpec 期望状态：模型部署配置化 + 版本 + 副本 + 后端模式
type InferenceServiceSpec struct {
	ModelName      string                   `json:"modelName"`
	ModelVersion   string                   `json:"modelVersion,omitempty"`
	Engine         string                   `json:"engine,omitempty"`
	Backend        string                   `json:"backend,omitempty"` // k8s | external
	Image          string                   `json:"image,omitempty"`
	Command        []string                 `json:"command,omitempty"`
	Args           []string                 `json:"args,omitempty"`
	Port           int32                    `json:"port,omitempty"`
	Replicas       int32                    `json:"replicas,omitempty"`
	MinReplicas    int32                    `json:"minReplicas,omitempty"`
	MaxReplicas    int32                    `json:"maxReplicas,omitempty"`
	GPUPerReplica  int32                    `json:"gpuPerReplica,omitempty"`
	Resources      map[string]string        `json:"resources,omitempty"`
	Env            map[string]string        `json:"env,omitempty"`
	Endpoint       string                   `json:"endpoint,omitempty"`
	ServiceType    string                   `json:"serviceType,omitempty"`
	NodePort       int32                    `json:"nodePort,omitempty"`
	HealthPath     string                   `json:"healthPath,omitempty"`
	MaxConcurrency int32                    `json:"maxConcurrency,omitempty"`
	Autoscaling    InferenceAutoscalingSpec `json:"autoscaling,omitempty"`
}

// InferenceServiceStatus 实际状态：由 Inference Controller 回写
type InferenceServiceStatus struct {
	Phase              string      `json:"phase,omitempty"`
	Endpoint           string      `json:"endpoint,omitempty"`
	ReadyReplicas      int32       `json:"readyReplicas,omitempty"`
	CurrentReplicas    int32       `json:"currentReplicas,omitempty"`
	Message            string      `json:"message,omitempty"`
	ObservedGeneration int64       `json:"observedGeneration,omitempty"`
	LastScaleReason    string      `json:"lastScaleReason,omitempty"`
	Conditions         []Condition `json:"conditions,omitempty"`
}

// InferenceServiceList 列表类型
type InferenceServiceList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []InferenceService `json:"items"`
}
