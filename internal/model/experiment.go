package model

import "time"

// ModelVersion 是模型版本管理的实体模型（对标 MLflow Model Registry + W&B Artifacts）。
// 每次训练/迭代生成唯一版本，支持消融实验组与变量差异记录。
type ModelVersion struct {
	ID            string    `json:"id"`            // 版本 ID（幂等键，客户端生成）
	ModelName     string    `json:"modelName"`     // 模型名（MLflow Registry）
	Version       string    `json:"version"`       // 版本标识（如 v1, v2, ablation-lr-0.01）
	TrainingJobID string    `json:"trainingJobId"` // 关联的训练任务 ID
	WeightPath    string    `json:"weightPath"`    // 权重文件路径（MinIO S3 URI）
	Metrics       any       `json:"metrics"`       // 评测指标（accuracy/precision/recall...，JSON）
	Hyperparams   any       `json:"hyperparams"`   // 超参数配置（JSON）
	AblationGroup string    `json:"ablationGroup"` // 消融实验组名（空 = 非消融）
	AblationVars  any       `json:"ablationVars"`  // 消融变量差异（vs 基线，JSON）
	Experimenter  string    `json:"experimenter"`  // 实验人员
	Description   string    `json:"description"`   // 版本说明
	CreatedAt     time.Time `json:"createdAt"`
}

// ExperimentData 是实验数据全链路关联的实体模型（对标 DVC + MLflow Lineage）。
// 每份实验数据分配独立版本，关联来源数据集/模型版本/权重/超参数/环境/人员。
type ExperimentData struct {
	ID             string    `json:"id"`             // 数据 ID（幂等键）
	DataVersion    string    `json:"dataVersion"`    // 数据版本标识
	SourceDataset  string    `json:"sourceDataset"`  // 来源数据集
	ModelVersionID string    `json:"modelVersionId"` // 关联的模型版本 ID
	WeightPath     string    `json:"weightPath"`     // 权重文件路径
	Hyperparams    any       `json:"hyperparams"`    // 完整超参数配置（JSON）
	TrainingEnv    any       `json:"trainingEnv"`    // 训练环境信息（K8s/GPU/镜像，JSON）
	Experimenter   string    `json:"experimenter"`   // 实验人员
	Metrics        any       `json:"metrics"`        // 实验指标（JSON）
	Description    string    `json:"description"`    // 说明
	CreatedAt      time.Time `json:"createdAt"`
}

// ExportJob 是导出任务的实体模型（批量/单独导出模型权重 + 实验数据）。
type ExportJob struct {
	ID         string    `json:"id"`         // 导出任务 ID（幂等键）
	Type       string    `json:"type"`       // model_version | experiment_data | batch
	TargetIDs  any       `json:"targetIds"`  // 导出目标 ID 列表（JSON 数组）
	Format     string    `json:"format"`     // 导出格式（zip/tar）
	DestPath   string    `json:"destPath"`   // 存储路径（MinIO S3 URI 或本地路径）
	Status     string    `json:"status"`     // pending/running/completed/failed
	ResultPath string    `json:"resultPath"` // 导出结果路径
	Error      string    `json:"error"`      // 失败原因
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}
