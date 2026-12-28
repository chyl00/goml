package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"base/internal/model"
)

// ---- 数据集管理（dataset + dataset_version：内容存 MinIO，DB 存元数据与版本快照）----

const datasetColumns = `id, name, project_id, format, description, latest_version,
	row_count, status, created_by, created_at`

const datasetVersionColumns = `id, dataset_id, version, format, object_key, sha256,
	size_bytes, row_count, schema, stats, change_summary, status, error, created_by, created_at`

func rowToDataset(scan func(dest ...any) error) (*model.Dataset, error) {
	d := &model.Dataset{}
	err := scan(
		&d.ID, &d.Name, &d.ProjectID, &d.Format, &d.Description, &d.LatestVersion,
		&d.RowCount, &d.Status, &d.CreatedBy, &d.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return d, err
}

func rowToDatasetVersion(scan func(dest ...any) error) (*model.DatasetVersion, error) {
	v := &model.DatasetVersion{}
	var schemaJSON, statsJSON []byte
	err := scan(
		&v.ID, &v.DatasetID, &v.Version, &v.Format, &v.ObjectKey, &v.SHA256,
		&v.SizeBytes, &v.RowCount, &schemaJSON, &statsJSON, &v.ChangeSummary,
		&v.Status, &v.Error, &v.CreatedBy, &v.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if len(schemaJSON) > 0 {
		if err := json.Unmarshal(schemaJSON, &v.Schema); err != nil {
			return nil, fmt.Errorf("unmarshal dataset schema: %w", err)
		}
	}
	if len(statsJSON) > 0 {
		if err := json.Unmarshal(statsJSON, &v.Stats); err != nil {
			return nil, fmt.Errorf("unmarshal dataset stats: %w", err)
		}
	}
	return v, nil
}

// CreateDataset 注册数据集（幂等：id 已存在直接返回）。
func (s *pgStore) CreateDataset(ctx context.Context, d *model.Dataset) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO dataset (id, name, project_id, format, description, latest_version, row_count, status, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (id) DO NOTHING`,
		d.ID, d.Name, d.ProjectID, d.Format, d.Description, d.LatestVersion, d.RowCount, d.Status, d.CreatedBy)
	if err != nil {
		return fmt.Errorf("create dataset %s: %w", d.ID, err)
	}
	return nil
}

// GetDataset 按 id 查数据集：未命中返回 ErrNotFound。
func (s *pgStore) GetDataset(ctx context.Context, id string) (*model.Dataset, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+datasetColumns+` FROM dataset WHERE id = $1`, id)
	return rowToDataset(row.Scan)
}

// ListDatasetsScoped 分页查询数据集（subject 非空时仅返回该主体可见的资源：创建者/所属项目 owner/项目成员）。
func (s *pgStore) ListDatasetsScoped(ctx context.Context, subject, projectID string, limit, offset int) ([]*model.Dataset, error) {
	access := resourceAccessSQL("created_by", "project_id", "$1")
	q := `SELECT ` + datasetColumns + ` FROM dataset WHERE
		($1 = '' OR project_id = $1) AND ($2 = '' OR ` + access + `)
		ORDER BY created_at DESC LIMIT $3 OFFSET $4`
	rows, err := s.db.QueryContext(ctx, q, projectID, subject, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list datasets: %w", err)
	}
	defer rows.Close()
	var out []*model.Dataset
	for rows.Next() {
		d, err := rowToDataset(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DeleteDataset 删除数据集（级联清理版本行；对象由 logic 层按前缀删除）。
func (s *pgStore) DeleteDataset(ctx context.Context, id string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM dataset WHERE id = $1`, id); err != nil {
		return fmt.Errorf("delete dataset %s: %w", id, err)
	}
	return nil
}

// CreateDatasetVersion 写入版本记录（版本号 (dataset_id, version) 唯一，重复上传同一版本号幂等忽略）。
func (s *pgStore) CreateDatasetVersion(ctx context.Context, v *model.DatasetVersion) error {
	schemaJSON, err := json.Marshal(v.Schema)
	if err != nil {
		return fmt.Errorf("marshal dataset schema: %w", err)
	}
	statsJSON, err := json.Marshal(v.Stats)
	if err != nil {
		return fmt.Errorf("marshal dataset stats: %w", err)
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO dataset_version (id, dataset_id, version, format, object_key, sha256,
			size_bytes, row_count, schema, stats, change_summary, status, error, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
		ON CONFLICT (dataset_id, version) DO NOTHING`,
		v.ID, v.DatasetID, v.Version, v.Format, v.ObjectKey, v.SHA256,
		v.SizeBytes, v.RowCount, schemaJSON, statsJSON, v.ChangeSummary, v.Status, v.Error, v.CreatedBy)
	if err != nil {
		return fmt.Errorf("create dataset version %s: %w", v.ID, err)
	}
	return nil
}

// GetDatasetVersion 按数据集 + 版本号查版本：未命中返回 ErrNotFound。
func (s *pgStore) GetDatasetVersion(ctx context.Context, datasetID, version string) (*model.DatasetVersion, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+datasetVersionColumns+` FROM dataset_version WHERE dataset_id = $1 AND version = $2`, datasetID, version)
	return rowToDatasetVersion(row.Scan)
}

// ListDatasetVersions 分页查询数据集全部版本（按创建时间倒序）。
func (s *pgStore) ListDatasetVersions(ctx context.Context, datasetID string, limit int) ([]*model.DatasetVersion, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+datasetVersionColumns+` FROM dataset_version WHERE dataset_id = $1 ORDER BY created_at DESC LIMIT $2`, datasetID, limit)
	if err != nil {
		return nil, fmt.Errorf("list dataset versions: %w", err)
	}
	defer rows.Close()
	var out []*model.DatasetVersion
	for rows.Next() {
		v, err := rowToDatasetVersion(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// NextDatasetVersionNumber 返回下一个版本号（vN 单调递增；无版本时返回 1）。
func (s *pgStore) NextDatasetVersionNumber(ctx context.Context, datasetID string) (int, error) {
	var next int
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(CAST(substring(version FROM 2) AS INTEGER)), 0) + 1 FROM dataset_version WHERE dataset_id = $1`, datasetID).Scan(&next)
	if err != nil {
		return 0, fmt.Errorf("next dataset version number: %w", err)
	}
	return next, nil
}

// UpdateDatasetLatest 推进数据集最新版本指针（格式/行数同步为最新版本值）。
func (s *pgStore) UpdateDatasetLatest(ctx context.Context, datasetID, version string, rowCount int64, format string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE dataset SET latest_version = $2, row_count = $3, format = COALESCE(NULLIF(format, ''), $4) WHERE id = $1`,
		datasetID, version, rowCount, format)
	if err != nil {
		return fmt.Errorf("update dataset latest version: %w", err)
	}
	return nil
}
