// 阶段 B：训练任务领域模型（与 TrainingJob CRD 对应，PG training_job 表为平台侧真相源）
package model

import "time"

// TrainingJob 是 PG training_job 表的领域模型
type TrainingJob struct {
	ID                 string            `json:"id"`
	Name               string            `json:"name"`
	Image              string            `json:"image"`
	Command            []string          `json:"command"`
	Config             string            `json:"config"` // 训练配置（YAML 字符串，挂载为 ConfigMap）
	Workers            int               `json:"workers"`
	GPUPerWorker       int               `json:"gpuPerWorker"`
	Resources          map[string]string `json:"resources,omitempty"`
	TimeoutSeconds     int32             `json:"timeoutSeconds"`
	BackoffLimit       int32             `json:"backoffLimit"`
	Resume             bool              `json:"resume"`
	Spot               bool              `json:"spot"` // Spot 抢占式 GPU（省 90% 成本，依赖 checkpoint 续训）
	CheckpointS3URI    string            `json:"checkpointS3Uri"`
	ExperimentName     string            `json:"experimentName"`
	MLflowExperimentID string            `json:"mlflowExperimentId"`
	MLflowRunID        string            `json:"mlflowRunId"`
	ModelName          string            `json:"modelName"`
	ModelVersion       string            `json:"modelVersion"`
	DatasetID          string            `json:"datasetId,omitempty"`
	DatasetVersion     string            `json:"datasetVersion,omitempty"`
	DatasetBucket      string            `json:"datasetBucket,omitempty"`
	DatasetObjectKey   string            `json:"datasetObjectKey,omitempty"`
	DatasetSHA256      string            `json:"datasetSha256,omitempty"`
	Phase              Phase             `json:"phase"`
	Attempt            int32             `json:"attempt"`
	Message            string            `json:"message"`
	JobName            string            `json:"jobName"`
	CancelRequested    bool              `json:"cancelRequested"`
	Submitter          string            `json:"submitter"`
	CreatedAt          time.Time         `json:"createdAt"`
	UpdatedAt          time.Time         `json:"updatedAt"`
}
