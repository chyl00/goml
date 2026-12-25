// 阶段 B：TrainingJob CRD 的 Go 类型定义（compute.io/v1alpha1）
// 与 deployments/trainingjob-crd.yaml 的 OpenAPI schema 保持一致
package k8s

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// TrainingJob 是训练工作负载的 CRD 根对象
type TrainingJob struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   TrainingJobSpec   `json:"spec,omitempty"`
	Status TrainingJobStatus `json:"status,omitempty"`
}

// TrainingJobSpec 期望状态：训练镜像/配置/worker 数/MLflow 与续训参数
type TrainingJobSpec struct {
	Image              string            `json:"image"`
	Command            []string          `json:"command,omitempty"`
	Config             string            `json:"config,omitempty"` // 训练 YAML 配置（挂载为 ConfigMap）
	Workers            int               `json:"workers,omitempty"`
	GPUPerWorker       int               `json:"gpuPerWorker,omitempty"`
	Resources          map[string]string `json:"resources,omitempty"`
	TimeoutSeconds     int32             `json:"timeoutSeconds,omitempty"`
	BackoffLimit       int32             `json:"backoffLimit,omitempty"`
	Resume             bool              `json:"resume,omitempty"`
	Spot               bool              `json:"spot,omitempty"` // Spot 抢占式 GPU（省 90% 成本）
	CheckpointS3URI    string            `json:"checkpointS3Uri,omitempty"`
	ExperimentName     string            `json:"experimentName,omitempty"`
	MLflowRunID        string            `json:"mlflowRunId,omitempty"`
	MLflowExperimentID string            `json:"mlflowExperimentId,omitempty"`
	ModelName          string            `json:"modelName,omitempty"`
	Env                map[string]string `json:"env,omitempty"` // 平台注入的训练容器环境变量
}

// TrainingJobStatus 实际状态：由 Training Controller 回写
type TrainingJobStatus struct {
	Phase            string      `json:"phase,omitempty"`
	JobName          string      `json:"jobName,omitempty"`
	SucceededWorkers int         `json:"succeededWorkers,omitempty"`
	FailedWorkers    int         `json:"failedWorkers,omitempty"`
	Message          string      `json:"message,omitempty"`
	Conditions       []Condition `json:"conditions,omitempty"`
}

// TrainingJobList 列表类型
type TrainingJobList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []TrainingJob `json:"items"`
}
