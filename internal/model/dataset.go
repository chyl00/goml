package model

import "time"

// Dataset 数据集实体（对标百炼数据管理）：注册数据集 → 上传版本文件 → 版本快照不可变。
// 内容存 MinIO datasets bucket（projects/{projectId}/datasets/{datasetId}/vN/），DB 只存元数据。
type Dataset struct {
	ID            string    `json:"id"`            // 数据集 ID（缺省由服务端生成）
	Name          string    `json:"name"`          // 数据集名称（项目内唯一由逻辑层校验）
	ProjectID     string    `json:"projectId"`     // 所属项目 ID（空 = 未绑定项目，仅创建者/管理员可见）
	Format        string    `json:"format"`        // jsonl | csv | parquet（首个版本上传后确定）
	Description   string    `json:"description"`   // 说明
	LatestVersion string    `json:"latestVersion"` // 最新版本号 vN
	RowCount      int64     `json:"rowCount"`      // 最新版本行数（列表展示冗余）
	Status        string    `json:"status"`        // active
	CreatedBy     string    `json:"createdBy"`     // 创建者主体（JWT subject；system = 内部任务）
	CreatedAt     time.Time `json:"createdAt"`
}

// DatasetColumn 数据集列（上传时流式推断类型：string | number | boolean | null）
type DatasetColumn struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// DatasetVersion 数据集不可变版本：内容寻址（sha256 + 行数 + Schema + 统计），
// 每次上传生成新版本号 vN，坏行/统计写入 stats 便于定位导入问题。
type DatasetVersion struct {
	ID            string          `json:"id"` // 版本 ID（缺省由服务端生成）
	DatasetID     string          `json:"datasetId"`
	Version       string          `json:"version"`   // vN 单调递增不可变
	Format        string          `json:"format"`    // jsonl | csv | parquet
	ObjectKey     string          `json:"objectKey"` // MinIO 对象键
	SHA256        string          `json:"sha256"`    // 内容 SHA-256（去重与完整性校验）
	SizeBytes     int64           `json:"sizeBytes"`
	RowCount      int64           `json:"rowCount"`
	Schema        []DatasetColumn `json:"schema"`          // 列名/推断类型
	Stats         DatasetStats    `json:"stats"`           // 行数/标签分布/缺失/坏行样本
	ChangeSummary string          `json:"changeSummary"`   // 变更说明
	Status        string          `json:"status"`          // ready | failed
	Error         string          `json:"error,omitempty"` // 失败原因（status=failed 时）
	CreatedBy     string          `json:"createdBy"`
	CreatedAt     time.Time       `json:"createdAt"`
}

// DatasetStats 数据集版本统计（上传时流式解析一次写入，预览不再重复解析全文）
type DatasetStats struct {
	RowCount          int64               `json:"rowCount"`          // 数据行数（不含表头）
	ColumnCount       int                 `json:"columnCount"`       // 列数
	LabelDistribution map[string]int      `json:"labelDistribution"` // 标签列取值分布（有标签列时）
	MissingCount      int64               `json:"missingCount"`      // 缺失单元格数（null/空串）
	InvalidRows       []DatasetInvalidRow `json:"invalidRows"`       // 坏行样本（最多 10 条）
}

// DatasetInvalidRow 坏行样本：行号 + 原因，供导入问题定位
type DatasetInvalidRow struct {
	Line   int    `json:"line"`
	Reason string `json:"reason"`
}
