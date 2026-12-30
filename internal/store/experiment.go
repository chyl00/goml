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
	weight_archive_path, weight_sha256, weight_size, archive_status,
	metrics, hyperparams, ablation_group, ablation_vars, baseline_version_id,
	experiment_batch, iteration, experimenter, description, created_at, project_id, created_by`

// resourceAccessSQL 返回资源可见性条件（S-05 多租户）：
// created_by = 主体，或资源绑定到主体拥有的项目/主体作为成员的项目。
// ph 为同一个占位符（如 $5），PostgreSQL 允许重复引用同一参数。
func resourceAccessSQL(createdByCol, projectCol, ph string) string {
	return fmt.Sprintf("(%s = %s OR %s IN (SELECT id FROM project WHERE owner = %s) OR %s IN (SELECT project_id FROM project_members WHERE username = %s))",
		createdByCol, ph, projectCol, ph, projectCol, ph)
}

func rowToModelVersion(scan func(dest ...any) error) (*model.ModelVersion, error) {
	mv := &model.ModelVersion{}
	var metricsJSON, hyperparamsJSON, ablationVarsJSON []byte
	err := scan(
		&mv.ID, &mv.ModelName, &mv.Version, &mv.TrainingJobID, &mv.WeightPath,
		&mv.WeightArchivePath, &mv.WeightSHA256, &mv.WeightSize, &mv.ArchiveStatus,
		&metricsJSON, &hyperparamsJSON, &mv.AblationGroup, &ablationVarsJSON,
		&mv.BaselineVersionID, &mv.ExperimentBatch, &mv.Iteration,
		&mv.Experimenter, &mv.Description, &mv.CreatedAt, &mv.ProjectID, &mv.CreatedBy,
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
			weight_archive_path, weight_sha256, weight_size, archive_status,
			metrics, hyperparams, ablation_group, ablation_vars, baseline_version_id,
			experiment_batch, iteration, experimenter, description, project_id, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20)
		ON CONFLICT (id) DO NOTHING`,
		mv.ID, mv.ModelName, mv.Version, mv.TrainingJobID, mv.WeightPath,
		mv.WeightArchivePath, mv.WeightSHA256, mv.WeightSize, mv.ArchiveStatus,
		metricsJSON, hyperparamsJSON, mv.AblationGroup, ablationVarsJSON, mv.BaselineVersionID,
		mv.ExperimentBatch, mv.Iteration, mv.Experimenter, mv.Description, mv.ProjectID, mv.CreatedBy)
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

// GetModelVersionByModelAndVersion 按模型名 + 版本号查模型版本：未命中返回 ErrNotFound
func (s *pgStore) GetModelVersionByModelAndVersion(ctx context.Context, modelName, version string) (*model.ModelVersion, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+modelVersionColumns+` FROM model_version WHERE model_name = $1 AND version = $2`, modelName, version)
	mv, err := rowToModelVersion(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return mv, err
}

// ListModelVersions 分页查询模型版本列表（modelName 非空时按模型名过滤）
func (s *pgStore) ListModelVersions(ctx context.Context, modelName string, limit, offset int) ([]*model.ModelVersion, error) {
	return s.ListModelVersionsFiltered(ctx, model.ModelVersionFilter{
		ModelName: modelName, Limit: limit, Offset: offset,
	})
}

// ListModelVersionsFiltered 按多维条件筛选模型版本（批次/迭代/指标范围/消融组/实验人/归档状态等）。
func (s *pgStore) ListModelVersionsFiltered(ctx context.Context, filter model.ModelVersionFilter) ([]*model.ModelVersion, error) {
	limit := util.NormalizeListLimit(filter.Limit)
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	q := `SELECT ` + modelVersionColumns + ` FROM model_version`
	args := []any{}
	conds := []string{}
	param := func(val any) string {
		args = append(args, val)
		return fmt.Sprintf("$%d", len(args))
	}
	add := func(condFmt string, val any) string {
		ph := param(val)
		conds = append(conds, fmt.Sprintf(condFmt, ph))
		return ph
	}
	if filter.AccessSubject != "" {
		ph := param(filter.AccessSubject)
		conds = append(conds, resourceAccessSQL("created_by", "project_id", ph))
	}
	if filter.ModelName != "" {
		add(`model_name = %s`, filter.ModelName)
	}
	if filter.AblationGroup != "" {
		add(`ablation_group = %s`, filter.AblationGroup)
	}
	if filter.ExperimentBatch != "" {
		add(`experiment_batch = %s`, filter.ExperimentBatch)
	}
	if filter.Experimenter != "" {
		add(`experimenter = %s`, filter.Experimenter)
	}
	if filter.TrainingJobID != "" {
		add(`training_job_id = %s`, filter.TrainingJobID)
	}
	if filter.ArchiveStatus != "" {
		add(`archive_status = %s`, filter.ArchiveStatus)
	}
	if filter.IterationMin != nil {
		add(`iteration >= %s`, *filter.IterationMin)
	}
	if filter.IterationMax != nil {
		add(`iteration <= %s`, *filter.IterationMax)
	}
	if filter.MetricName != "" {
		keyPh := add(`metrics ? %s`, filter.MetricName)
		conds = append(conds, fmt.Sprintf(`jsonb_typeof(metrics -> %s) = 'number'`, keyPh))
		valExpr := fmt.Sprintf(`CASE WHEN jsonb_typeof(metrics -> %s) = 'number' THEN (metrics ->> %s)::numeric END`, keyPh, keyPh)
		if filter.MetricMin != nil {
			minPh := param(*filter.MetricMin)
			conds = append(conds, fmt.Sprintf(`%s >= %s::numeric`, valExpr, minPh))
		}
		if filter.MetricMax != nil {
			maxPh := param(*filter.MetricMax)
			conds = append(conds, fmt.Sprintf(`%s <= %s::numeric`, valExpr, maxPh))
		}
	}
	if len(conds) > 0 {
		q += ` WHERE ` + strings.Join(conds, " AND ")
	}
	q += fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2)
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

// GetModelVersionsByIDs 批量按 id 查询模型版本（导出等批量场景消除 N+1）。
func (s *pgStore) GetModelVersionsByIDs(ctx context.Context, ids []string) (map[string]*model.ModelVersion, error) {
	out := make(map[string]*model.ModelVersion, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = fmt.Sprintf("$%d", i+1)
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+modelVersionColumns+` FROM model_version WHERE id IN (`+strings.Join(placeholders, ",")+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("batch get model versions: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		mv, err := rowToModelVersion(rows.Scan)
		if err != nil {
			return nil, err
		}
		out[mv.ID] = mv
	}
	return out, rows.Err()
}

// ListModelVersionsByAblationGroup 按消融实验组查询模型版本（按创建时间升序，便于以首个版本为基线）
func (s *pgStore) ListModelVersionsByAblationGroup(ctx context.Context, group string, limit int) ([]*model.ModelVersion, error) {
	limit = util.NormalizeListLimit(limit)
	rows, err := s.db.QueryContext(ctx, `SELECT `+modelVersionColumns+` FROM model_version WHERE ablation_group = $1 ORDER BY created_at ASC, id ASC LIMIT $2`, group, limit)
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

// ListAblationGroups 汇总消融实验组（按最近更新时间倒序）；空 subject 表示不限制（管理员/系统内部）。
func (s *pgStore) ListAblationGroups(ctx context.Context, modelName string, limit int) ([]*model.AblationGroupSummary, error) {
	return s.ListAblationGroupsScoped(ctx, modelName, "", limit)
}

// ListAblationGroupsScoped 按主体可见范围汇总消融实验组（S-05 多租户读隔离）。
func (s *pgStore) ListAblationGroupsScoped(ctx context.Context, modelName, subject string, limit int) ([]*model.AblationGroupSummary, error) {
	limit = util.NormalizeListLimit(limit)
	args := []any{modelName, limit}
	accessCond := ""
	if subject != "" {
		args = append(args, subject)
		accessCond = ` AND ` + resourceAccessSQL("created_by", "project_id", "$3")
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT ablation_group, COALESCE(MAX(model_name), ''), COUNT(*),
			COALESCE(MAX(CASE WHEN baseline_version_id = '' THEN id END), ''),
			MAX(created_at)
		FROM model_version
		WHERE ablation_group <> '' AND ($1 = '' OR model_name = $1)`+accessCond+`
		GROUP BY ablation_group
		ORDER BY MAX(created_at) DESC
		LIMIT $2`, args...)
	if err != nil {
		return nil, fmt.Errorf("list ablation groups: %w", err)
	}
	defer rows.Close()
	var out []*model.AblationGroupSummary
	for rows.Next() {
		g := &model.AblationGroupSummary{}
		if err := rows.Scan(&g.Group, &g.ModelName, &g.VersionCount, &g.BaselineVersionID, &g.LatestCreatedAt); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// GetAblationBaseline 返回消融组基线版本（按创建时间最早的版本）。
func (s *pgStore) GetAblationBaseline(ctx context.Context, group string) (*model.ModelVersion, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+modelVersionColumns+` FROM model_version WHERE ablation_group = $1 ORDER BY created_at ASC, id ASC LIMIT 1`, group)
	mv, err := rowToModelVersion(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return mv, err
}

// NextModelVersionNumber 原子分配模型下一个 vN 版本序号（忽略非 vN 格式版本）。
// 通过 model_version_counter 行级 upsert 串行化同一模型名的并发创建，并兼容存量 vN 版本。
func (s *pgStore) NextModelVersionNumber(ctx context.Context, modelName string) (int, error) {
	var next int
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO model_version_counter (model_name, last_number)
		VALUES (
			$1,
			GREATEST(
				COALESCE((
					SELECT MAX(CAST(substring(version from '^[vV]([0-9]+)$') AS INTEGER))
					FROM model_version WHERE model_name = $1 AND version ~ '^[vV][0-9]+$'
				), 0),
				COALESCE((SELECT last_number FROM model_version_counter WHERE model_name = $1), 0)
			) + 1
		)
		ON CONFLICT (model_name) DO UPDATE
		SET last_number = GREATEST(
			model_version_counter.last_number,
			COALESCE((
				SELECT MAX(CAST(substring(version from '^[vV]([0-9]+)$') AS INTEGER))
				FROM model_version WHERE model_name = $1 AND version ~ '^[vV][0-9]+$'
			), 0)
		) + 1
		RETURNING last_number`, modelName).Scan(&next)
	if err != nil {
		return 0, fmt.Errorf("next model version number: %w", err)
	}
	return next, nil
}

// DeleteModelVersion 删除平台模型版本索引（事务内再次校验实验数据引用，防止并发产生悬空血缘）。
// 被实验数据引用时返回 ErrResourceInUse，不清空实验数据关联/血缘；物理权重由调用方在 DB 删除成功后清理。
func (s *pgStore) DeleteModelVersion(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var expRefs int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM experiment_data WHERE model_version_id = $1`, id).Scan(&expRefs); err != nil {
		return fmt.Errorf("count experiment data references of model version %s: %w", id, err)
	}
	if expRefs > 0 {
		return ErrResourceInUse
	}
	if _, err := tx.ExecContext(ctx, `UPDATE model_version SET baseline_version_id = '' WHERE baseline_version_id = $1`, id); err != nil {
		return fmt.Errorf("clear model version baseline refs: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM experiment_lineage WHERE source_type = 'model_version' AND source_id = $1`, id); err != nil {
		return fmt.Errorf("delete model version lineage: %w", err)
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM model_version WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete model version %s: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// UpdateModelVersionArchive 更新模型版本权重归档信息。
func (s *pgStore) UpdateModelVersionArchive(ctx context.Context, id, archivePath, sha256, status string, size int64) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE model_version SET weight_archive_path = $2, weight_sha256 = $3,
			archive_status = $4, weight_size = $5 WHERE id = $1`, id, archivePath, sha256, status, size)
	if err != nil {
		return fmt.Errorf("update model version archive %s: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- M2：实验数据全链路关联 ----

const experimentDataColumns = `id, data_version, source_dataset, source_dataset_version,
	model_version_id, weight_path, hyperparams, training_env, experimenter, metrics,
	experiment_batch, training_job_id, code_version, description, created_at, project_id, created_by`

func rowToExperimentData(scan func(dest ...any) error) (*model.ExperimentData, error) {
	ed := &model.ExperimentData{}
	var hyperparamsJSON, trainingEnvJSON, metricsJSON []byte
	err := scan(
		&ed.ID, &ed.DataVersion, &ed.SourceDataset, &ed.SourceDatasetVersion,
		&ed.ModelVersionID, &ed.WeightPath, &hyperparamsJSON, &trainingEnvJSON,
		&ed.Experimenter, &metricsJSON, &ed.ExperimentBatch, &ed.TrainingJobID,
		&ed.CodeVersion, &ed.Description, &ed.CreatedAt, &ed.ProjectID, &ed.CreatedBy,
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
		INSERT INTO experiment_data (id, data_version, source_dataset, source_dataset_version,
			model_version_id, weight_path, hyperparams, training_env, experimenter, metrics,
			experiment_batch, training_job_id, code_version, description, project_id, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
		ON CONFLICT (id) DO NOTHING`,
		ed.ID, ed.DataVersion, ed.SourceDataset, ed.SourceDatasetVersion,
		ed.ModelVersionID, ed.WeightPath, hyperparamsJSON, trainingEnvJSON,
		ed.Experimenter, metricsJSON, ed.ExperimentBatch, ed.TrainingJobID,
		ed.CodeVersion, ed.Description, ed.ProjectID, ed.CreatedBy)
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

// GetExperimentDataByIDs 批量按 id 查询实验数据（导出等批量场景消除 N+1）。
func (s *pgStore) GetExperimentDataByIDs(ctx context.Context, ids []string) (map[string]*model.ExperimentData, error) {
	out := make(map[string]*model.ExperimentData, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = fmt.Sprintf("$%d", i+1)
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+experimentDataColumns+` FROM experiment_data WHERE id IN (`+strings.Join(placeholders, ",")+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("batch get experiment data: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		ed, err := rowToExperimentData(rows.Scan)
		if err != nil {
			return nil, err
		}
		out[ed.ID] = ed
	}
	return out, rows.Err()
}

// ListExperimentData 分页查询实验数据列表（experimenter/modelVersionID 非空时按条件过滤）
func (s *pgStore) ListExperimentData(ctx context.Context, experimenter, modelVersionID string, limit, offset int) ([]*model.ExperimentData, error) {
	return s.ListExperimentDataFiltered(ctx, model.ExperimentDataFilter{
		Experimenter: experimenter, ModelVersionID: modelVersionID, Limit: limit, Offset: offset,
	})
}

// ListExperimentDataFiltered 按多维条件反向查询实验数据（版本/来源数据集/模型/超参范围/指标范围/批次/关键字）。
func (s *pgStore) ListExperimentDataFiltered(ctx context.Context, filter model.ExperimentDataFilter) ([]*model.ExperimentData, error) {
	limit := util.NormalizeListLimit(filter.Limit)
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	q := `SELECT ` + experimentDataColumns + ` FROM experiment_data`
	args := []any{}
	conds := []string{}
	param := func(val any) string {
		args = append(args, val)
		return fmt.Sprintf("$%d", len(args))
	}
	add := func(condFmt string, val any) string {
		ph := param(val)
		conds = append(conds, fmt.Sprintf(condFmt, ph))
		return ph
	}
	if filter.AccessSubject != "" {
		ph := param(filter.AccessSubject)
		conds = append(conds, resourceAccessSQL("created_by", "project_id", ph))
	}
	if filter.DataVersion != "" {
		add(`data_version = %s`, filter.DataVersion)
	}
	if filter.SourceDataset != "" {
		add(`source_dataset ILIKE %s`, "%"+filter.SourceDataset+"%")
	}
	if filter.SourceDatasetVersion != "" {
		add(`source_dataset_version = %s`, filter.SourceDatasetVersion)
	}
	if filter.ModelVersionID != "" {
		add(`model_version_id = %s`, filter.ModelVersionID)
	}
	if filter.ModelName != "" {
		namePh := param(filter.ModelName)
		conds = append(conds, fmt.Sprintf(`EXISTS (SELECT 1 FROM model_version mv WHERE mv.id = experiment_data.model_version_id AND mv.model_name = %s)`, namePh))
	}
	if filter.Experimenter != "" {
		add(`experimenter = %s`, filter.Experimenter)
	}
	if filter.ExperimentBatch != "" {
		add(`experiment_batch = %s`, filter.ExperimentBatch)
	}
	if filter.TrainingJobID != "" {
		add(`training_job_id = %s`, filter.TrainingJobID)
	}
	if filter.Keyword != "" {
		kw := "%" + filter.Keyword + "%"
		ph := param(kw)
		conds = append(conds, fmt.Sprintf(`(id ILIKE %s OR data_version ILIKE %s OR source_dataset ILIKE %s OR description ILIKE %s OR model_version_id ILIKE %s)`, ph, ph, ph, ph, ph))
	}
	if filter.HyperparamName != "" {
		keyPh := add(`hyperparams ? %s`, filter.HyperparamName)
		conds = append(conds, fmt.Sprintf(`jsonb_typeof(hyperparams -> %s) = 'number'`, keyPh))
		valExpr := fmt.Sprintf(`CASE WHEN jsonb_typeof(hyperparams -> %s) = 'number' THEN (hyperparams ->> %s)::numeric END`, keyPh, keyPh)
		if filter.HyperparamMin != nil {
			minPh := param(*filter.HyperparamMin)
			conds = append(conds, fmt.Sprintf(`%s >= %s::numeric`, valExpr, minPh))
		}
		if filter.HyperparamMax != nil {
			maxPh := param(*filter.HyperparamMax)
			conds = append(conds, fmt.Sprintf(`%s <= %s::numeric`, valExpr, maxPh))
		}
	}
	if filter.MetricName != "" {
		keyPh := add(`metrics ? %s`, filter.MetricName)
		conds = append(conds, fmt.Sprintf(`jsonb_typeof(metrics -> %s) = 'number'`, keyPh))
		valExpr := fmt.Sprintf(`CASE WHEN jsonb_typeof(metrics -> %s) = 'number' THEN (metrics ->> %s)::numeric END`, keyPh, keyPh)
		if filter.MetricMin != nil {
			minPh := param(*filter.MetricMin)
			conds = append(conds, fmt.Sprintf(`%s >= %s::numeric`, valExpr, minPh))
		}
		if filter.MetricMax != nil {
			maxPh := param(*filter.MetricMax)
			conds = append(conds, fmt.Sprintf(`%s <= %s::numeric`, valExpr, maxPh))
		}
	}
	if len(conds) > 0 {
		q += ` WHERE ` + strings.Join(conds, " AND ")
	}
	q += fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2)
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
	return s.ListExperimentDataFiltered(ctx, model.ExperimentDataFilter{ModelVersionID: modelVersionID, Limit: limit})
}

// NextExperimentDataNumber 原子分配下一个自动数据版本序号（dv-N）。
// experiment_data_counter 单行计数器串行化并发创建，并兼容显式填写的高位 dv-N 与存量数据。
func (s *pgStore) NextExperimentDataNumber(ctx context.Context) (int, error) {
	var next int
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO experiment_data_counter (id, last_number)
		VALUES (
			1,
			GREATEST(
				COALESCE((
					SELECT MAX(CAST(substring(data_version from '^dv-([0-9]+)$') AS INTEGER))
					FROM experiment_data WHERE data_version ~ '^dv-[0-9]+$'
				), 0),
				COALESCE((SELECT last_number FROM experiment_data_counter WHERE id = 1), 0)
			) + 1
		)
		ON CONFLICT (id) DO UPDATE
		SET last_number = GREATEST(
			experiment_data_counter.last_number,
			COALESCE((
				SELECT MAX(CAST(substring(data_version from '^dv-([0-9]+)$') AS INTEGER))
				FROM experiment_data WHERE data_version ~ '^dv-[0-9]+$'
			), 0)
		) + 1
		RETURNING last_number`).Scan(&next)
	if err != nil {
		return 0, fmt.Errorf("next experiment data number: %w", err)
	}
	return next, nil
}

// CreateExperimentLineage 原子写入实验关系映射边（同一 source/target/relation 仅保留一条；整批同事务）。
func (s *pgStore) CreateExperimentLineage(ctx context.Context, edges []*model.ExperimentLineageEdge) error {
	valid := make([]*model.ExperimentLineageEdge, 0, len(edges))
	for _, edge := range edges {
		if edge == nil || edge.SourceType == "" || edge.SourceID == "" || edge.TargetType == "" || edge.TargetID == "" || edge.Relation == "" {
			continue
		}
		valid = append(valid, edge)
	}
	if len(valid) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, edge := range valid {
		meta := edge.Metadata
		if meta == nil {
			meta = map[string]any{}
		}
		raw, _ := json.Marshal(meta)
		_, err := tx.ExecContext(ctx, `
			INSERT INTO experiment_lineage (source_type, source_id, target_type, target_id, relation, metadata)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (source_type, source_id, target_type, target_id, relation) DO NOTHING`,
			edge.SourceType, edge.SourceID, edge.TargetType, edge.TargetID, edge.Relation, raw)
		if err != nil {
			return fmt.Errorf("create experiment lineage %s->%s: %w", edge.SourceID, edge.TargetID, err)
		}
	}
	return tx.Commit()
}

// ListExperimentLineage 查询指向某实验数据记录的全部关系边。
func (s *pgStore) ListExperimentLineage(ctx context.Context, targetID string) ([]*model.ExperimentLineageEdge, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, source_type, source_id, target_type, target_id, relation, metadata, created_at
		FROM experiment_lineage
		WHERE target_type = 'experiment_data' AND target_id = $1
		ORDER BY id ASC`, targetID)
	if err != nil {
		return nil, fmt.Errorf("list experiment lineage: %w", err)
	}
	defer rows.Close()
	var out []*model.ExperimentLineageEdge
	for rows.Next() {
		edge := &model.ExperimentLineageEdge{}
		var metaJSON []byte
		if err := rows.Scan(&edge.ID, &edge.SourceType, &edge.SourceID, &edge.TargetType, &edge.TargetID, &edge.Relation, &metaJSON, &edge.CreatedAt); err != nil {
			return nil, err
		}
		if len(metaJSON) > 0 {
			_ = json.Unmarshal(metaJSON, &edge.Metadata)
		}
		out = append(out, edge)
	}
	return out, rows.Err()
}

// ---- M3：导出任务 ----

const exportJobColumns = `id, type, target_ids, format, dest_path, status, result_path, error, project_id, created_by, created_at, updated_at`

func rowToExportJob(scan func(dest ...any) error) (*model.ExportJob, error) {
	ej := &model.ExportJob{}
	var targetIDsJSON []byte
	err := scan(
		&ej.ID, &ej.Type, &targetIDsJSON, &ej.Format, &ej.DestPath,
		&ej.Status, &ej.ResultPath, &ej.Error, &ej.ProjectID, &ej.CreatedBy, &ej.CreatedAt, &ej.UpdatedAt,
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
		INSERT INTO export_job (id, type, target_ids, format, dest_path, status, result_path, error, project_id, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (id) DO UPDATE SET type = EXCLUDED.type, target_ids = EXCLUDED.target_ids,
			format = EXCLUDED.format, dest_path = EXCLUDED.dest_path, status = EXCLUDED.status,
			result_path = EXCLUDED.result_path, error = EXCLUDED.error,
			project_id = EXCLUDED.project_id, created_by = EXCLUDED.created_by, updated_at = now()`,
		ej.ID, ej.Type, targetIDsJSON, ej.Format, ej.DestPath, ej.Status, ej.ResultPath, ej.Error, ej.ProjectID, ej.CreatedBy)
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

// ListExportJobs 分页查询导出任务列表（管理员/系统内部不限制；面向用户的查询应使用 ListExportJobsScoped）。
func (s *pgStore) ListExportJobs(ctx context.Context, limit, offset int) ([]*model.ExportJob, error) {
	return s.ListExportJobsScoped(ctx, "", limit, offset)
}

// ListExportJobsScoped 按主体可见范围分页查询导出任务（subject 为空 = 不限制）。
func (s *pgStore) ListExportJobsScoped(ctx context.Context, subject string, limit, offset int) ([]*model.ExportJob, error) {
	limit = util.NormalizeListLimit(limit)
	if offset < 0 {
		offset = 0
	}
	q := `SELECT ` + exportJobColumns + ` FROM export_job`
	args := []any{}
	if subject != "" {
		args = append(args, subject)
		q += ` WHERE ` + resourceAccessSQL("created_by", "project_id", "$1")
	}
	limitIdx := len(args) + 1
	offsetIdx := len(args) + 2
	q += fmt.Sprintf(` ORDER BY created_at DESC LIMIT $%d OFFSET $%d`, limitIdx, offsetIdx)
	args = append(args, limit, offset)
	rows, err := s.db.QueryContext(ctx, q, args...)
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
