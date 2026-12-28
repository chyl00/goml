package store // store 层：阶段 B4 训练流水线仓储（PG 真相源）

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"base/internal/model"
	"base/internal/util"
)

// pipelineColumns SELECT 列清单（顺序与 scanPipeline 严格对应）
const pipelineColumns = `id, name, image, config, experiment_name, model_name, min_accuracy,
	workers, timeout_seconds, backoff_limit, phase, current_step, message,
	data_task_id, train_job_id, mlflow_run_id, model_version, eval_score,
	attempt, submitter, created_at, updated_at`

func scanPipeline(sc interface{ Scan(...any) error }) (*model.Pipeline, error) {
	var p model.Pipeline
	err := sc.Scan(
		&p.ID, &p.Name, &p.Image, &p.Config, &p.ExperimentName, &p.ModelName, &p.MinAccuracy,
		&p.Workers, &p.TimeoutSeconds, &p.BackoffLimit, &p.Phase, &p.CurrentStep, &p.Message,
		&p.DataTaskID, &p.TrainJobID, &p.MLflowRunID, &p.ModelVersion, &p.EvalScore,
		&p.Attempt, &p.Submitter, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// CreatePipeline 幂等创建流水线（ON CONFLICT DO NOTHING）
func (s *pgStore) CreatePipeline(ctx context.Context, p *model.Pipeline) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO training_pipeline (id, name, image, config, experiment_name, model_name,
			min_accuracy, workers, timeout_seconds, backoff_limit, phase, submitter)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 'Pending', $11)
		ON CONFLICT (id) DO NOTHING`,
		p.ID, p.Name, p.Image, p.Config, p.ExperimentName, p.ModelName,
		p.MinAccuracy, p.Workers, p.TimeoutSeconds, p.BackoffLimit, p.Submitter)
	if err != nil {
		return fmt.Errorf("insert pipeline: %w", err)
	}
	return nil
}

// GetPipeline 按 id 查流水线
func (s *pgStore) GetPipeline(ctx context.Context, id string) (*model.Pipeline, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+pipelineColumns+` FROM training_pipeline WHERE id = $1`, id)
	p, err := scanPipeline(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return p, err
}

// ListPipelines 分页列表（按创建时间倒序）
func (s *pgStore) ListPipelines(ctx context.Context, limit, offset int) ([]*model.Pipeline, error) {
	limit = util.NormalizeListLimit(limit)
	if offset < 0 {
		offset = 0
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+pipelineColumns+` FROM training_pipeline
		ORDER BY created_at DESC LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.Pipeline
	for rows.Next() {
		p, err := scanPipeline(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ListActivePipelines 列出非终态流水线（编排循环每轮驱动）
func (s *pgStore) ListActivePipelines(ctx context.Context, limit int) ([]*model.Pipeline, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+pipelineColumns+` FROM training_pipeline
		WHERE phase IN ('Pending', 'Running') ORDER BY created_at ASC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.Pipeline
	for rows.Next() {
		p, err := scanPipeline(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// UpdatePipeline 回写流水线可变状态（步骤推进/终态）
// 注意：phase 是状态机字段，调用方在推进 phase前应先检查当前 phase（乐观锁由调用方保证）
func (s *pgStore) UpdatePipeline(ctx context.Context, p *model.Pipeline) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE training_pipeline
		SET phase = $2, current_step = $3, message = $4,
		    data_task_id = $5, train_job_id = $6, mlflow_run_id = $7,
		    model_version = $8, eval_score = $9, updated_at = now(),
		    terminal_at = CASE WHEN $2 IN ('Succeeded','Failed','Cancelled','TimedOut')
		                      THEN now() ELSE terminal_at END
		WHERE id = $1`,
		p.ID, string(p.Phase), p.CurrentStep, p.Message,
		p.DataTaskID, p.TrainJobID, p.MLflowRunID, p.ModelVersion, p.EvalScore)
	if err != nil {
		return fmt.Errorf("update pipeline %s: %w", p.ID, err)
	}
	return nil
}

// RetryPipeline 流水线级重试：仅 Failed 允许 → Pending，attempt+1 并清空步骤产物（重新跑全流程）
func (s *pgStore) RetryPipeline(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	var phase string
	if err := tx.QueryRowContext(ctx, `SELECT phase FROM training_pipeline WHERE id = $1`, id).Scan(&phase); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if phase != string(model.PhaseFailed) {
		return ErrIllegalTransition
	}
	// 乐观锁：UPDATE 影响 0 行 = 并发已被其他操作改变
	res, err := tx.ExecContext(ctx, `
		UPDATE training_pipeline
		SET phase = 'Pending', current_step = '', message = '',
		    data_task_id = '', train_job_id = '', mlflow_run_id = '',
		    model_version = '', eval_score = 0, attempt = attempt + 1,
		    terminal_at = NULL, updated_at = now()
		WHERE id = $1 AND phase = 'Failed'`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrIllegalTransition
	}
	// 事件记录入事务（与状态转移同事务原子）
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO pipeline_step (pipeline_id, step, phase, message)
		VALUES ($1, 'pipeline', 'Pending', 'manual retry')`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// AddPipelineStep 追加步骤事件（Running/Succeeded/Failed 时间线）
func (s *pgStore) AddPipelineStep(ctx context.Context, pipelineID, step, phase, message string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO pipeline_step (pipeline_id, step, phase, message)
		VALUES ($1, $2, $3, $4)`, pipelineID, step, phase, message)
	if err != nil {
		return fmt.Errorf("insert pipeline step: %w", err)
	}
	return nil
}

// AdvancePipelineStep 原子推进流水线：步骤事件 + 流水线状态回写同事务
func (s *pgStore) AdvancePipelineStep(ctx context.Context, p *model.Pipeline, step, phase, message string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO pipeline_step (pipeline_id, step, phase, message)
		VALUES ($1, $2, $3, $4)`, p.ID, step, phase, message); err != nil {
		return fmt.Errorf("insert pipeline step: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE training_pipeline
		SET phase = $2, current_step = $3, message = $4,
		    data_task_id = $5, train_job_id = $6, mlflow_run_id = $7,
		    model_version = $8, eval_score = $9, updated_at = now(),
		    terminal_at = CASE WHEN $2 IN ('Succeeded','Failed','Cancelled','TimedOut')
		                      THEN now() ELSE terminal_at END
		WHERE id = $1`,
		p.ID, string(p.Phase), p.CurrentStep, p.Message,
		p.DataTaskID, p.TrainJobID, p.MLflowRunID, p.ModelVersion, p.EvalScore); err != nil {
		return fmt.Errorf("update pipeline %s: %w", p.ID, err)
	}
	return tx.Commit()
}

// ListPipelineSteps 查询流水线步骤事件（按时间正序）
func (s *pgStore) ListPipelineSteps(ctx context.Context, pipelineID string) ([]*model.PipelineStep, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, pipeline_id, step, phase, message, created_at
		FROM pipeline_step WHERE pipeline_id = $1 ORDER BY id ASC`, pipelineID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.PipelineStep
	for rows.Next() {
		var st model.PipelineStep
		if err := rows.Scan(&st.ID, &st.PipelineID, &st.Step, &st.Phase, &st.Message, &st.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, &st)
	}
	return out, rows.Err()
}

// ListPipelineStepsBatch 一次查询多条流水线的步骤事件并按 pipeline_id 分组，
// 消除列表接口对每条流水线各查一次 steps 的 N+1。
func (s *pgStore) ListPipelineStepsBatch(ctx context.Context, pipelineIDs []string) (map[string][]*model.PipelineStep, error) {
	out := make(map[string][]*model.PipelineStep, len(pipelineIDs))
	if len(pipelineIDs) == 0 {
		return out, nil
	}
	placeholders := make([]string, len(pipelineIDs))
	args := make([]any, len(pipelineIDs))
	for i, id := range pipelineIDs {
		placeholders[i] = fmt.Sprintf("$%d", i+1)
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, pipeline_id, step, phase, message, created_at
		FROM pipeline_step WHERE pipeline_id IN (`+strings.Join(placeholders, ",")+`) ORDER BY pipeline_id, id ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var st model.PipelineStep
		if err := rows.Scan(&st.ID, &st.PipelineID, &st.Step, &st.Phase, &st.Message, &st.CreatedAt); err != nil {
			return nil, err
		}
		out[st.PipelineID] = append(out[st.PipelineID], &st)
	}
	return out, rows.Err()
}
