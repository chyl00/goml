package model

import "time"

// ModelVersion 是模型版本管理的实体模型（对标 MLflow Model Registry + W&B Artifacts）。
// 每次训练/迭代生成唯一版本，支持实验批次、迭代次数、权重归档、消融基线与变量差异。
type ModelVersion struct {
	ID                string    `json:"id"`                  // 版本 ID（缺省由服务端生成）
	ModelName         string    `json:"modelName"`           // 模型名（MLflow Registry）
	Version           string    `json:"version"`             // 版本标识（缺省自动生成 vN）
	TrainingJobID     string    `json:"trainingJobId"`       // 关联的训练任务 ID
	WeightPath        string    `json:"weightPath"`          // 原始权重文件路径（本地路径 / s3:// URI）
	WeightArchivePath string    `json:"weightArchivePath"`   // 归档副本路径（归档根目录下）
	WeightSHA256      string    `json:"weightSha256"`        // 归档权重 SHA256
	WeightSize        int64     `json:"weightSize"`          // 归档权重文件大小（字节）
	ArchiveStatus     string    `json:"archiveStatus"`       // archived | external | missing
	Metrics           any       `json:"metrics"`             // 评测指标（accuracy/precision/recall...，JSON）
	Hyperparams       any       `json:"hyperparams"`         // 超参数配置（JSON）
	AblationGroup     string    `json:"ablationGroup"`       // 消融实验组名（空 = 非消融）
	AblationVars      any       `json:"ablationVars"`        // 消融变量差异（vs 基线，JSON；缺省自动计算）
	BaselineVersionID string    `json:"baselineVersionId"`   // 消融基线版本 ID（组内首个版本为空）
	ExperimentBatch   string    `json:"experimentBatch"`     // 实验批次
	Iteration         int       `json:"iteration"`           // 迭代次数
	Experimenter      string    `json:"experimenter"`        // 实验人员
	Description       string    `json:"description"`         // 版本说明
	ProjectID         string    `json:"projectId,omitempty"` // 所属项目 ID（空 = 未绑定项目，仅创建者/管理员可见）
	CreatedBy         string    `json:"createdBy,omitempty"` // 创建者主体（JWT subject；system = 内部任务）
	CreatedAt         time.Time `json:"createdAt"`
}

// ModelVersionFilter 模型版本多维筛选条件。
type ModelVersionFilter struct {
	ModelName       string
	AblationGroup   string
	ExperimentBatch string
	Experimenter    string
	TrainingJobID   string
	ArchiveStatus   string
	IterationMin    *int
	IterationMax    *int
	MetricName      string
	MetricMin       *float64
	MetricMax       *float64
	// AccessSubject 非空时仅返回该主体可见的资源（created_by=主体，或其所属/成员项目下的资源）。
	// 仅由 logic 层按认证身份注入，不接受来自请求的参数。
	AccessSubject string
	Limit         int
	Offset        int
}

// AblationGroupSummary 消融实验组聚合信息（用于分组筛选与快速对比）。
type AblationGroupSummary struct {
	Group             string    `json:"group"`
	ModelName         string    `json:"modelName"`
	VersionCount      int       `json:"versionCount"`
	BaselineVersionID string    `json:"baselineVersionId"`
	LatestCreatedAt   time.Time `json:"latestCreatedAt"`
}

// ExperimentData 是实验数据全链路关联的实体模型（对标 DVC + MLflow Lineage）。
// 每份实验数据分配独立版本，关联来源数据集/模型版本/权重/超参数/环境/人员。
type ExperimentData struct {
	ID                   string        `json:"id"`                   // 数据 ID（缺省由服务端生成）
	DataVersion          string        `json:"dataVersion"`          // 数据版本标识（缺省自动生成 dv-N）
	SourceDataset        string        `json:"sourceDataset"`        // 来源数据集路径/名称
	SourceDatasetVersion string        `json:"sourceDatasetVersion"` // 来源数据集版本
	ModelVersionID       string        `json:"modelVersionId"`       // 关联的模型版本 ID
	WeightPath           string        `json:"weightPath"`           // 权重文件路径
	Hyperparams          any           `json:"hyperparams"`          // 完整超参数配置（JSON）
	TrainingEnv          any           `json:"trainingEnv"`          // 训练环境信息（K8s/GPU/镜像，JSON）
	Experimenter         string        `json:"experimenter"`         // 实验人员
	Metrics              any           `json:"metrics"`              // 实验指标（JSON）
	ExperimentBatch      string        `json:"experimentBatch"`      // 实验批次
	TrainingJobID        string        `json:"trainingJobId"`        // 关联训练任务 ID
	CodeVersion          string        `json:"codeVersion"`          // 代码版本（commit/tag）
	Description          string        `json:"description"`          // 说明
	ProjectID            string        `json:"projectId,omitempty"`  // 所属项目 ID
	CreatedBy            string        `json:"createdBy,omitempty"`  // 创建者主体
	CreatedAt            time.Time     `json:"createdAt"`
	ModelVersion         *ModelVersion `json:"modelVersion,omitempty"` // 关联模型版本（查询时回填，不落库）
}

// ExperimentDataFilter 实验数据多维反向查询条件。
type ExperimentDataFilter struct {
	DataVersion          string
	SourceDataset        string
	SourceDatasetVersion string
	ModelVersionID       string
	ModelName            string
	Experimenter         string
	ExperimentBatch      string
	TrainingJobID        string
	Keyword              string
	HyperparamName       string
	HyperparamMin        *float64
	HyperparamMax        *float64
	MetricName           string
	MetricMin            *float64
	MetricMax            *float64
	// AccessSubject 非空时仅返回该主体可见的资源（含项目成员）。仅由 logic 层注入。
	AccessSubject string
	Limit         int
	Offset        int
}

// ExperimentLineageEdge 实验关系映射边（数据集/模型版本/训练任务/代码版本 → 实验数据版本）。
type ExperimentLineageEdge struct {
	ID         int64          `json:"id,omitempty"`
	SourceType string         `json:"sourceType"`
	SourceID   string         `json:"sourceId"`
	TargetType string         `json:"targetType"`
	TargetID   string         `json:"targetId"`
	Relation   string         `json:"relation"`
	Metadata   map[string]any `json:"metadata"`
	CreatedAt  time.Time      `json:"createdAt,omitempty"`
}

// ExportJob 是导出任务的实体模型（批量/单独导出模型权重 + 实验数据）。
type ExportJob struct {
	ID         string    `json:"id"`                  // 导出任务 ID（幂等键）
	Type       string    `json:"type"`                // model_version | experiment_data | batch
	TargetIDs  any       `json:"targetIds"`           // 导出目标 ID 列表（JSON 数组）
	Format     string    `json:"format"`              // 导出格式（zip/tar/tar.gz）
	DestPath   string    `json:"destPath"`            // 存储路径（导出根目录下的相对子路径）
	Status     string    `json:"status"`              // pending/running/completed/failed
	ResultPath string    `json:"resultPath"`          // 导出归档文件路径
	Error      string    `json:"error"`               // 失败原因
	ProjectID  string    `json:"projectId,omitempty"` // 所属项目 ID
	CreatedBy  string    `json:"createdBy,omitempty"` // 创建者主体
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}
