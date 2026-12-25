package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"

	"base/internal/model"
	"base/internal/util"
)

// ---- M1：模型版本管理 ----

const modelVersionColumns = `id, model_name, version, training_job_id, weight_path,
	metrics, hyperparams, ablation_group, ablation_vars, experimenter, description, created_at`

func rowToModelVersion(scan func(dest ...any) error) (*model.ModelVersion, error) {
	mv := &model.ModelVersion{}
	var metricsJSON, hyperparamsJSON, ablationVarsJSON []byte
	err := scan(
		&mv.ID, &mv.ModelName, &mv.Version, &mv.TrainingJobID, &mv.WeightPath,
		&metricsJSON, &hyperparamsJSON, &mv.AblationGroup, &ablationVarsJSON,
		&mv.Experimenter, &mv.Description, &mv.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	if len(metricsJSON) > 0 {
		if err := json.Unmarshal(metricsJSON, &mv.Metrics); err != nil {
			log.Printf("unmarshal model version metrics: %v", err)
		}
	}
	if len(hyperparamsJSON) > 0 {
		if err := json.Unmarshal(hyperparamsJSON, &mv.Hyperparams); err != nil {
			log.Printf("unmarshal model version hyperparams: %v", err)
		}
	}
	if len(ablationVarsJSON) > 0 {
		if err := json.Unmarshal(ablationVarsJSON, &mv.AblationVars); err != nil {
			log.Printf("unmarshal model version ablation vars: %v", err)
		}
	}
	return mv, nil
}

// CreateModelVersion 幂等创建模型版本（id 已存在则直接返回）
func (s *pgStore) CreateModelVersion(ctx context.Context, mv *model.ModelVersion) error {
	metricsJSON, _ := json.Marshal(mv.Metrics)
	hyperparamsJSON, _ := json.Marshal(mv.Hyperparams)
	ablationVarsJSON, _ := json.Marshal(mv.AblationVars)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO model_version (id, model_name, version, training_job_id, weight_path,
			metrics, hyperparams, ablation_group, ablation_vars, experimenter, description)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (id) DO NOTHING`,
		mv.ID, mv.ModelName, mv.Version, mv.TrainingJobID, mv.WeightPath,
		metricsJSON, hyperparamsJSON, mv.AblationGroup, ablationVarsJSON,
		mv.Experimenter, mv.Description)
	if err != nil {
		return fmt.Errorf("create model version %s: %w", mv.ID, err)
	}
	return nil
}

// GetModelVersion 按 id 查模型版本：未命中返回 ErrNotFound
func (s *pgStore) GetModelVersion(ctx context.Context, id string) (*model.ModelVersion, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+modelVersionColumns+` FROM model_version WHERE id = $1`, id)
	mv, err := rowToModelVersion(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return mv, err
}

// ListModelVersions 分页查询模型版本列表（modelName 非空时按模型名过滤）
func (s *pgStore) ListModelVersions(ctx context.Context, modelName string, limit, offset int) ([]*model.ModelVersion, error) {
	limit = util.NormalizeListLimit(limit)
	if offset < 0 {
		offset = 0
	}
	q := `SELECT ` + modelVersionColumns + ` FROM model_version`
	args := []any{}
	if modelName != "" {
		q += ` WHERE model_name = $1`
		args = append(args, modelName)
	}
	q += ` ORDER BY created_at DESC LIMIT $` + fmt.Sprint(len(args)+1) + ` OFFSET $` + fmt.Sprint(len(args)+2)
	args = append(args, limit, offset)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list model versions: %w", err)
	}
	defer rows.Close()
	var out []*model.ModelVersion
	for rows.Next() {
		mv, err := rowToModelVersion(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, mv)
	}
	return out, rows.Err()
}

// ListModelVersionsByAblationGroup 按消融实验组查询模型版本
func (s *pgStore) ListModelVersionsByAblationGroup(ctx context.Context, group string, limit int) ([]*model.ModelVersion, error) {
	limit = util.NormalizeListLimit(limit)
	rows, err := s.db.QueryContext(ctx, `SELECT `+modelVersionColumns+` FROM model_version WHERE ablation_group = $1 ORDER BY created_at DESC LIMIT $2`, group, limit)
	if err != nil {
		return nil, fmt.Errorf("list model versions by ablation group: %w", err)
	}
	defer rows.Close()
	var out []*model.ModelVersion
	for rows.Next() {
		mv, err := rowToModelVersion(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, mv)
	}
	return out, rows.Err()
}

// ---- M2：实验数据全链路关联 ----

const experimentDataColumns = `id, data_version, source_dataset, model_version_id, weight_path,
	hyperparams, training_env, experimenter, metrics, description, created_at`

func rowToExperimentData(scan func(dest ...any) error) (*model.ExperimentData, error) {
	ed := &model.ExperimentData{}
	var hyperparamsJSON, trainingEnvJSON, metricsJSON []byte
	err := scan(
		&ed.ID, &ed.DataVersion, &ed.SourceDataset, &ed.ModelVersionID, &ed.WeightPath,
		&hyperparamsJSON, &trainingEnvJSON, &ed.Experimenter, &metricsJSON, &ed.Description, &ed.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	if len(hyperparamsJSON) > 0 {
		if err := json.Unmarshal(hyperparamsJSON, &ed.Hyperparams); err != nil {
			log.Printf("unmarshal experiment data hyperparams: %v", err)
		}
	}
	if len(trainingEnvJSON) > 0 {
		if err := json.Unmarshal(trainingEnvJSON, &ed.TrainingEnv); err != nil {
			log.Printf("unmarshal experiment data training env: %v", err)
		}
	}
	if len(metricsJSON) > 0 {
		if err := json.Unmarshal(metricsJSON, &ed.Metrics); err != nil {
			log.Printf("unmarshal experiment data metrics: %v", err)
		}
	}
	return ed, nil
}

// CreateExperimentData 幂等创建实验数据记录（id 已存在则直接返回）
func (s *pgStore) CreateExperimentData(ctx context.Context, ed *model.ExperimentData) error {
	hyperparamsJSON, _ := json.Marshal(ed.Hyperparams)
	trainingEnvJSON, _ := json.Marshal(ed.TrainingEnv)
	metricsJSON, _ := json.Marshal(ed.Metrics)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO experiment_data (id, data_version, source_dataset, model_version_id, weight_path,
			hyperparams, training_env, experimenter, metrics, description)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (id) DO NOTHING`,
		ed.ID, ed.DataVersion, ed.SourceDataset, ed.ModelVersionID, ed.WeightPath,
		hyperparamsJSON, trainingEnvJSON, ed.Experimenter, metricsJSON, ed.Description)
	if err != nil {
		return fmt.Errorf("create experiment data %s: %w", ed.ID, err)
	}
	return nil
}

// GetExperimentData 按 id 查实验数据：未命中返回 ErrNotFound
func (s *pgStore) GetExperimentData(ctx context.Context, id string) (*model.ExperimentData, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+experimentDataColumns+` FROM experiment_data WHERE id = $1`, id)
	ed, err := rowToExperimentData(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return ed, err
}

// ListExperimentData 分页查询实验数据列表（experimenter 非空时按人员过滤，modelVersionID 非空时按模型版本过滤）
func (s *pgStore) ListExperimentData(ctx context.Context, experimenter, modelVersionID string, limit, offset int) ([]*model.ExperimentData, error) {
	limit = util.NormalizeListLimit(limit)
	if offset < 0 {
		offset = 0
	}
	q := `SELECT ` + experimentDataColumns + ` FROM experiment_data`
	args := []any{}
	conds := []string{}
	if experimenter != "" {
		conds = append(conds, fmt.Sprintf(`experimenter = $%d`, len(args)+1))
		args = append(args, experimenter)
	}
	if modelVersionID != "" {
		conds = append(conds, fmt.Sprintf(`model_version_id = $%d`, len(args)+1))
		args = append(args, modelVersionID)
	}
	if len(conds) > 0 {
		q += ` WHERE ` + joinStrings(conds, " AND ")
	}
	q += ` ORDER BY created_at DESC LIMIT $` + fmt.Sprint(len(args)+1) + ` OFFSET $` + fmt.Sprint(len(args)+2)
	args = append(args, limit, offset)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list experiment data: %w", err)
	}
	defer rows.Close()
	var out []*model.ExperimentData
	for rows.Next() {
		ed, err := rowToExperimentData(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, ed)
	}
	return out, rows.Err()
}

// FindExperimentDataByModelVersion 按模型版本 ID 反向查询关联的所有实验记录
func (s *pgStore) FindExperimentDataByModelVersion(ctx context.Context, modelVersionID string, limit int) ([]*model.ExperimentData, error) {
	limit = util.NormalizeListLimit(limit)
	rows, err := s.db.QueryContext(ctx, `SELECT `+experimentDataColumns+` FROM experiment_data WHERE model_version_id = $1 ORDER BY created_at DESC LIMIT $2`, modelVersionID, limit)
	if err != nil {
		return nil, fmt.Errorf("find experiment data by model version: %w", err)
	}
	defer rows.Close()
	var out []*model.ExperimentData
	for rows.Next() {
		ed, err := rowToExperimentData(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, ed)
	}
	return out, rows.Err()
}

// ---- M3：导出任务 ----

const exportJobColumns = `id, type, target_ids, format, dest_path, status, result_path, error, created_at, updated_at`

func rowToExportJob(scan func(dest ...any) error) (*model.ExportJob, error) {
	ej := &model.ExportJob{}
	var targetIDsJSON []byte
	err := scan(
		&ej.ID, &ej.Type, &targetIDsJSON, &ej.Format, &ej.DestPath,
		&ej.Status, &ej.ResultPath, &ej.Error, &ej.CreatedAt, &ej.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	if len(targetIDsJSON) > 0 {
		if err := json.Unmarshal(targetIDsJSON, &ej.TargetIDs); err != nil {
			log.Printf("unmarshal export job target ids: %v", err)
		}
	}
	return ej, nil
}

// SaveExportJob 幂等保存导出任务（id 已存在则更新）
func (s *pgStore) SaveExportJob(ctx context.Context, ej *model.ExportJob) error {
	targetIDsJSON, err := json.Marshal(ej.TargetIDs)
	if err != nil {
		return fmt.Errorf("marshal export job target ids: %w", err)
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO export_job (id, type, target_ids, format, dest_path, status, result_path, error)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (id) DO UPDATE SET type = EXCLUDED.type, target_ids = EXCLUDED.target_ids,
			format = EXCLUDED.format, dest_path = EXCLUDED.dest_path, status = EXCLUDED.status,
			result_path = EXCLUDED.result_path, error = EXCLUDED.error, updated_at = now()`,
		ej.ID, ej.Type, targetIDsJSON, ej.Format, ej.DestPath, ej.Status, ej.ResultPath, ej.Error)
	if err != nil {
		return fmt.Errorf("save export job %s: %w", ej.ID, err)
	}
	return nil
}

// GetExportJob 按 id 查导出任务
func (s *pgStore) GetExportJob(ctx context.Context, id string) (*model.ExportJob, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+exportJobColumns+` FROM export_job WHERE id = $1`, id)
	ej, err := rowToExportJob(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return ej, err
}

// ListExportJobs 分页查询导出任务列表
func (s *pgStore) ListExportJobs(ctx context.Context, limit, offset int) ([]*model.ExportJob, error) {
	limit = util.NormalizeListLimit(limit)
	if offset < 0 {
		offset = 0
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+exportJobColumns+` FROM export_job ORDER BY created_at DESC LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list export jobs: %w", err)
	}
	defer rows.Close()
	var out []*model.ExportJob
	for rows.Next() {
		ej, err := rowToExportJob(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, ej)
	}
	return out, rows.Err()
}

// joinStrings 拼接字符串切片（逗号分隔）
func joinStrings(parts []string, sep string) string {
	return strings.Join(parts, sep)
}
