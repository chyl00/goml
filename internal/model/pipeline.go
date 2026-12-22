// 阶段 B4：ML 训练流水线领域模型（数据准备 → 训练 → 评估 → 注册）
package model

import "time"

// PipelineStep 流水线步骤名称常量
const (
	PipelineStepDataPrepare = "data_prepare"
	PipelineStepTrain       = "train"
	PipelineStepEvaluate    = "evaluate"
	PipelineStepRegister    = "register"
)

// Pipeline 是 training_pipeline 表的领域模型
type Pipeline struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Image          string    `json:"image"`
	Config         string    `json:"config"`
	ExperimentName string    `json:"experimentName"`
	ModelName      string    `json:"modelName"`
	MinAccuracy    float64   `json:"minAccuracy"`
	Workers        int       `json:"workers"`
	TimeoutSeconds int32     `json:"timeoutSeconds"`
	BackoffLimit   int32     `json:"backoffLimit"`
	Phase          Phase     `json:"phase"`
	CurrentStep    string    `json:"currentStep"`
	Message        string    `json:"message"`
	DataTaskID     string    `json:"dataTaskId"`
	TrainJobID     string    `json:"trainJobId"`
	MLflowRunID    string    `json:"mlflowRunId"`
	ModelVersion   string    `json:"modelVersion"`
	EvalScore      float64   `json:"evalScore"`
	Attempt        int       `json:"attempt"`
	Submitter      string    `json:"submitter"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

// PipelineStep 是 pipeline_step 表的一条步骤事件
type PipelineStep struct {
	ID         int64     `json:"id"`
	PipelineID string    `json:"pipelineId"`
	Step       string    `json:"step"`
	Phase      string    `json:"phase"`
	Message    string    `json:"message"`
	CreatedAt  time.Time `json:"createdAt"`
}
