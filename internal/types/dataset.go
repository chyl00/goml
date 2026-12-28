package types

// ---- 数据集管理（对标百炼数据管理：注册 / 上传版本 / 预览 / 版本快照）----

// CreateDatasetReq POST /api/v1/datasets —— 注册数据集（格式由首个上传版本推断，format 可显式指定）
type CreateDatasetReq struct {
	ID          string `json:"id"`          // 可选：数据集 ID（缺省由服务端生成）
	Name        string `json:"name"`        // 数据集名称（必填）
	ProjectID   string `json:"projectId"`   // 可选：所属项目 ID（需为项目 owner/成员）
	Format      string `json:"format"`      // 可选：jsonl | csv | parquet（缺省由文件扩展名推断）
	Description string `json:"description"` // 可选：说明
}

// DatasetResp 数据集详情/列表响应
type DatasetResp struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	ProjectID     string `json:"projectId"`
	Format        string `json:"format"`
	Description   string `json:"description"`
	LatestVersion string `json:"latestVersion"`
	RowCount      int64  `json:"rowCount"`
	Status        string `json:"status"`
	CreatedBy     string `json:"createdBy"`
	CreatedAt     string `json:"createdAt"`
}

// DatasetVersionResp 数据集版本响应
type DatasetVersionResp struct {
	ID            string             `json:"id"`
	DatasetID     string             `json:"datasetId"`
	Version       string             `json:"version"`
	Format        string             `json:"format"`
	ObjectKey     string             `json:"objectKey"`
	SHA256        string             `json:"sha256"`
	SizeBytes     int64              `json:"sizeBytes"`
	RowCount      int64              `json:"rowCount"`
	Schema        []DatasetColumnDTO `json:"schema"`
	Stats         DatasetStatsDTO    `json:"stats"`
	ChangeSummary string             `json:"changeSummary"`
	Status        string             `json:"status"`
	Error         string             `json:"error,omitempty"`
	CreatedBy     string             `json:"createdBy"`
	CreatedAt     string             `json:"createdAt"`
}

// DatasetColumnDTO 数据集列（类型：string | number | boolean | null）
type DatasetColumnDTO struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// DatasetStatsDTO 数据集版本统计
type DatasetStatsDTO struct {
	RowCount          int64               `json:"rowCount"`
	ColumnCount       int                 `json:"columnCount"`
	LabelDistribution map[string]int      `json:"labelDistribution,omitempty"`
	MissingCount      int64               `json:"missingCount"`
	InvalidRows       []DatasetInvalidDTO `json:"invalidRows,omitempty"`
}

// DatasetInvalidDTO 坏行样本（行号 + 原因）
type DatasetInvalidDTO struct {
	Line   int    `json:"line"`
	Reason string `json:"reason"`
}

// DatasetPreviewReq 预览查询（路径参数 + 分页）
type DatasetPreviewReq struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Offset  int    `json:"offset"`
	Limit   int    `json:"limit"`
}

// UploadDatasetVersionReq 上传版本元数据（文件本体走 multipart file 字段，此结构仅作文档契约）
type UploadDatasetVersionReq struct {
	Filename      string `json:"filename"`
	ChangeSummary string `json:"changeSummary"`
}

// DatasetPreviewResp 分页预览：列 Schema + 样本行 + 总行数（数据源为版本统计中的行数）
type DatasetPreviewResp struct {
	Columns []DatasetColumnDTO `json:"columns"`
	Rows    []map[string]any   `json:"rows"`
	Total   int64              `json:"total"`
	Offset  int                `json:"offset"`
	Limit   int                `json:"limit"`
}
