package store // store 层：阶段 B 训练任务仓储（PG 真相源，乐观锁状态转移）

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"

	"base/internal/model"
	"base/internal/util"
)

// trainingColumns SELECT 列清单（顺序与 scanTrainingJob 严格对应）
const trainingColumns = `id, name, image, command, config, workers, gpu_per_worker, resources,
	timeout_seconds, backoff_limit, resume, spot, checkpoint_s3_uri, experiment_name,
	mlflow_experiment_id, mlflow_run_id, model_name, model_version,
	dataset_id, dataset_version, dataset_bucket, dataset_object_key, dataset_sha256,
	phase, attempt, message, job_name, cancel_requested, submitter, created_at, updated_at`

// scanTrainingJob 把一行 PG 记录扫描为 model.TrainingJob
func scanTrainingJob(sc interface{ Scan(...any) error }) (*model.TrainingJob, error) {
	var t model.TrainingJob
	var cmdJSON, resourcesJSON []byte
	var jobName sql.NullString
	err := sc.Scan(
		&t.ID, &t.Name, &t.Image, &cmdJSON, &t.Config, &t.Workers, &t.GPUPerWorker, &resourcesJSON,
		&t.TimeoutSeconds, &t.BackoffLimit, &t.Resume, &t.Spot, &t.CheckpointS3URI, &t.ExperimentName,
		&t.MLflowExperimentID, &t.MLflowRunID, &t.ModelName, &t.ModelVersion,
		&t.DatasetID, &t.DatasetVersion, &t.DatasetBucket, &t.DatasetObjectKey, &t.DatasetSHA256,
		&t.Phase, &t.Attempt,
		&t.Message, &jobName, &t.CancelRequested, &t.Submitter, &t.CreatedAt, &t.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	t.JobName = jobName.String
	if len(cmdJSON) > 0 {
		if err := json.Unmarshal(cmdJSON, &t.Command); err != nil {
			log.Printf("unmarshal command: %v", err)
		}
	}
	if len(resourcesJSON) > 0 {
		if err := json.Unmarshal(resourcesJSON, &t.Resources); err != nil {
			log.Printf("unmarshal resources: %v", err)
		}
	}
	return &t, nil
}

// CreateTrainingJob 幂等创建训练任务（ON CONFLICT DO NOTHING）
func (s *pgStore) CreateTrainingJob(ctx context.Context, t *model.TrainingJob) error {
	cmd, _ := json.Marshal(t.Command)
	resources, _ := json.Marshal(t.Resources)
	if t.Command == nil {
		cmd = []byte("[]")
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO training_job (id, name, image, command, config, workers, gpu_per_worker,
			resources, timeout_seconds, backoff_limit, resume, spot, checkpoint_s3_uri, experiment_name,
			mlflow_experiment_id, mlflow_run_id, model_name,
			dataset_id, dataset_version, dataset_bucket, dataset_object_key, dataset_sha256,
			phase, attempt, submitter)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, 0, $24)
		ON CONFLICT (id) DO NOTHING`,
		t.ID, t.Name, t.Image, cmd, t.Config, t.Workers, t.GPUPerWorker,
		resources, t.TimeoutSeconds, t.BackoffLimit, t.Resume, t.Spot, t.CheckpointS3URI, t.ExperimentName,
		t.MLflowExperimentID, t.MLflowRunID, t.ModelName,
		t.DatasetID, t.DatasetVersion, t.DatasetBucket, t.DatasetObjectKey, t.DatasetSHA256,
		string(model.PhasePending), t.Submitter)
	if err != nil {
		return fmt.Errorf("insert training job: %w", err)
	}
	return nil
}

// GetTrainingJob 按 id 查训练任务
func (s *pgStore) GetTrainingJob(ctx context.Context, id string) (*model.TrainingJob, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+trainingColumns+` FROM training_job WHERE id = $1`, id)
	t, err := scanTrainingJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return t, err
}

// ListTrainingJobs 分页查询训练任务（phase 为空不过滤，按创建时间倒序）
func (s *pgStore) ListTrainingJobs(ctx context.Context, phase string, limit, offset int) ([]*model.TrainingJob, error) {
	limit = util.NormalizeListLimit(limit)
	if offset < 0 {
		offset = 0
	}
	q := `SELECT ` + trainingColumns + ` FROM training_job`
	args := []any{}
	if phase != "" {
		q += ` WHERE phase = $1`
		args = append(args, phase)
	}
	q += fmt.Sprintf(` ORDER BY created_at DESC LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2)
	args = append(args, limit, offset)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.TrainingJob
	for rows.Next() {
		t, err := scanTrainingJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ListPendingTrainingJobs 列出待下发 CRD 的训练任务（Pending 且 job_name 为空）
func (s *pgStore) ListPendingTrainingJobs(ctx context.Context, limit int) ([]*model.TrainingJob, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+trainingColumns+` FROM training_job
		WHERE phase = 'Pending' AND job_name IS NULL AND cancel_requested = FALSE
		ORDER BY created_at ASC LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list pending training jobs: %w", err)
	}
	defer rows.Close()
	var out []*model.TrainingJob
	for rows.Next() {
		t, err := scanTrainingJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ListCancellingTrainingJobs 列出已请求取消但尚未终态/未完成清理的训练任务（P1-07）。
func (s *pgStore) ListCancellingTrainingJobs(ctx context.Context, limit int) ([]*model.TrainingJob, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+trainingColumns+` FROM training_job
		WHERE cancel_requested = TRUE AND phase NOT IN ('Succeeded','Failed','Cancelled','TimedOut')
		ORDER BY updated_at ASC LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list cancelling training jobs: %w", err)
	}
	defer rows.Close()
	var out []*model.TrainingJob
	for rows.Next() {
		t, err := scanTrainingJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SetTrainingJobCRD 回写下发的 TrainingJob CRD 名（幂等：job_name 为空才写）
func (s *pgStore) SetTrainingJobCRD(ctx context.Context, id, crdName string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE training_job SET job_name = $2, updated_at = now()
		WHERE id = $1 AND job_name IS NULL`, id, crdName)
	return err
}

// UpdateTrainingJobStatus 由对账循环回写状态：非终态 → 目标态，写事件，进入 Failed 时 attempt+1
func (s *pgStore) UpdateTrainingJobStatus(ctx context.Context, id string, to model.Phase, msg string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback() //nolint:errcheck

	var from model.Phase
	row := tx.QueryRowContext(ctx, `SELECT phase FROM training_job WHERE id = $1`, id)
	if err := row.Scan(&from); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, ErrNotFound
		}
		return false, err
	}
	if from.IsTerminal() || from == to {
		return false, nil // 终态不可逆；状态未变化不写事件
	}
	// 乐观锁：WHERE phase = $from 确保只有从 from 阶段才能转移，
	// 并发写入时后到者 RowsAffected=0（已被其他写者改变），杜绝 last-writer-wins。
	res, err := tx.ExecContext(ctx, `
		UPDATE training_job
		SET phase = $2, message = $3,
		    attempt = CASE WHEN $2 = 'Failed' THEN attempt + 1 ELSE attempt END,
		    updated_at = now(),
		    terminal_at = CASE WHEN $2 IN ('Succeeded','Failed','Cancelled','TimedOut')
		                      THEN now() ELSE terminal_at END
		WHERE id = $1 AND phase = $4`,
		id, string(to), msg, string(from))
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO training_job_event (job_id, from_phase, to_phase, reason)
		VALUES ($1, $2, $3, $4)`, id, string(from), string(to), msg); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	if s.publisher != nil {
		s.publisher.Publish(ctx, id, string(from), string(to), msg)
	}
	return true, nil
}

// RequestCancelTrainingJob 置取消标记（非终态任务）
func (s *pgStore) RequestCancelTrainingJob(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE training_job SET cancel_requested = TRUE, updated_at = now()
		WHERE id = $1 AND phase NOT IN ('Succeeded','Failed','Cancelled','TimedOut')`, id)
	return err
}

// RetryTrainingJob 手动重试：Failed/Cancelled/TimedOut → Pending，清空 job_name、
// 重置 attempt（重新获得重试预算），保留 MLflow Run 与 checkpoint 信息以支持续训
func (s *pgStore) RetryTrainingJob(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	var from string
	if err := tx.QueryRowContext(ctx, `SELECT phase FROM training_job WHERE id = $1`, id).Scan(&from); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if from != string(model.PhaseFailed) && from != string(model.PhaseCancelled) && from != string(model.PhaseTimedOut) {
		return ErrIllegalTransition
	}
	// 乐观锁：UPDATE 影响 0 行 = 并发已被其他操作改变
	res, err := tx.ExecContext(ctx, `
		UPDATE training_job
		SET phase = 'Pending', job_name = NULL, attempt = 0, message = '',
		    cancel_requested = FALSE, terminal_at = NULL, updated_at = now()
		WHERE id = $1 AND phase IN ('Failed','Cancelled','TimedOut')`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrIllegalTransition
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO training_job_event (job_id, from_phase, to_phase, reason)
		VALUES ($1, $2, 'Pending', 'manual retry')`, id, from); err != nil {
		return err
	}
	return tx.Commit()
}

// ResetTrainingJobForAutoRetry Failed → Pending（保留 attempt 累计，供自动重试退避判断）
func (s *pgStore) ResetTrainingJobForAutoRetry(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	res, err := tx.ExecContext(ctx, `
		UPDATE training_job
		SET phase = 'Pending', job_name = NULL, message = '', terminal_at = NULL, updated_at = now()
		WHERE id = $1 AND phase = 'Failed'`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO training_job_event (job_id, from_phase, to_phase, reason)
			VALUES ($1, 'Failed', 'Pending', 'auto retry after backoff')`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UpdateTrainingJobArtifacts 成功时回填 checkpoint URI / 模型注册信息
func (s *pgStore) UpdateTrainingJobArtifacts(ctx context.Context, id, checkpointURI, modelName, modelVersion string) error {
	// 乐观锁：Running 或 Succeeded 态可回填 artifacts。
	// 对账循环先把 phase 提交为 Succeeded 再回填产物，若仅允许 Running 则
	// 影响行数恒为 0（ErrIllegalTransition），成功的训练任务永远拿不到 checkpoint URI。
	res, err := s.db.ExecContext(ctx, `
		UPDATE training_job
		SET checkpoint_s3_uri = CASE WHEN $2 <> '' THEN $2 ELSE checkpoint_s3_uri END,
		    model_name = CASE WHEN $3 <> '' THEN $3 ELSE model_name END,
		    model_version = CASE WHEN $4 <> '' THEN $4 ELSE model_version END,
		    updated_at = now()
		WHERE id = $1 AND phase IN ('Running','Succeeded')`, id, checkpointURI, modelName, modelVersion)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrIllegalTransition
	}
	return nil
}

// HasActiveTrainingJobsByDataset 判断数据集是否仍被非终态训练作业引用（删除数据集前防孤儿保护）。
func (s *pgStore) HasActiveTrainingJobsByDataset(ctx context.Context, datasetID string) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM training_job
			WHERE dataset_id = $1
			  AND phase NOT IN ('Succeeded','Failed','Cancelled','TimedOut')
		)`, datasetID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check active training jobs by dataset: %w", err)
	}
	return exists, nil
}

// CountTrainingJobsByPhase 按阶段聚合训练任务数（监控指标采样）
func (s *pgStore) CountTrainingJobsByPhase(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT phase, count(*) FROM training_job GROUP BY phase`)
	if err != nil {
		return nil, fmt.Errorf("count training jobs by phase: %w", err)
	}
	defer rows.Close()
	out := make(map[string]int)
	for rows.Next() {
		var phase string
		var n int
		if err := rows.Scan(&phase, &n); err != nil {
			return nil, err
		}
		out[phase] = n
	}
	return out, rows.Err()
}
