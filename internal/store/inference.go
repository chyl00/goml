package store // store 层：阶段 C 推理服务仓储 + 请求日志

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

const inferenceServiceColumns = `id, name, model_name, model_version, engine, backend, image,
	command, args, port, replicas, min_replicas, max_replicas, gpu_per_replica, resources, env,
	endpoint, service_type, node_port, health_path, max_concurrency, autoscaling, crd_name,
	phase, ready_replicas, current_replicas, message, submitter, model_version_ref, source_run_id,
	previous_model_version, previous_model_version_ref, previous_source_run_id, previous_image,
	training_image, checkpoint_sha256, created_at, updated_at`

func scanInferenceService(sc interface{ Scan(...any) error }) (*model.InferenceService, error) {
	var s model.InferenceService
	var cmdJSON, argsJSON, resourcesJSON, envJSON, autoscalingJSON []byte
	var crdName sql.NullString
	err := sc.Scan(
		&s.ID, &s.Name, &s.ModelName, &s.ModelVersion, &s.Engine, &s.Backend, &s.Image,
		&cmdJSON, &argsJSON, &s.Port, &s.Replicas, &s.MinReplicas, &s.MaxReplicas, &s.GPUPerReplica,
		&resourcesJSON, &envJSON, &s.Endpoint, &s.ServiceType, &s.NodePort, &s.HealthPath,
		&s.MaxConcurrency, &autoscalingJSON, &crdName, &s.Phase, &s.ReadyReplicas,
		&s.CurrentReplicas, &s.Message, &s.Submitter, &s.ModelVersionRef, &s.SourceRunID,
		&s.PreviousModelVersion, &s.PreviousModelVersionRef, &s.PreviousSourceRunID, &s.PreviousImage,
		&s.TrainingImage, &s.CheckpointSHA256,
		&s.CreatedAt, &s.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	s.CRDName = crdName.String
	if len(cmdJSON) > 0 {
		if err := json.Unmarshal(cmdJSON, &s.Command); err != nil {
			log.Printf("unmarshal command: %v", err)
		}
	}
	if len(argsJSON) > 0 {
		if err := json.Unmarshal(argsJSON, &s.Args); err != nil {
			log.Printf("unmarshal args: %v", err)
		}
	}
	if len(resourcesJSON) > 0 {
		if err := json.Unmarshal(resourcesJSON, &s.Resources); err != nil {
			log.Printf("unmarshal resources: %v", err)
		}
	}
	if len(envJSON) > 0 {
		if err := json.Unmarshal(envJSON, &s.Env); err != nil {
			log.Printf("unmarshal env: %v", err)
		}
	}
	if len(autoscalingJSON) > 0 {
		if err := json.Unmarshal(autoscalingJSON, &s.Autoscaling); err != nil {
			log.Printf("unmarshal autoscaling: %v", err)
		}
	}
	return &s, nil
}

// CreateInferenceService 幂等创建（ON CONFLICT (id) DO NOTHING）
func (s *pgStore) CreateInferenceService(ctx context.Context, svc *model.InferenceService) error {
	cmd := util.MarshalJSON(svc.Command, "[]")
	args := util.MarshalJSON(svc.Args, "[]")
	resources := util.MarshalJSON(svc.Resources, "{}")
	env := util.MarshalJSON(svc.Env, "{}")
	autoscaling := util.MarshalJSON(svc.Autoscaling, "{}")
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO inference_service (id, name, model_name, model_version, engine, backend, image,
			command, args, port, replicas, min_replicas, max_replicas, gpu_per_replica, resources, env,
			endpoint, service_type, node_port, health_path, max_concurrency, autoscaling, phase, submitter,
			model_version_ref, source_run_id, previous_model_version, previous_model_version_ref,
			previous_source_run_id, previous_image, training_image, checkpoint_sha256)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30,$31,$32)
		ON CONFLICT (id) DO NOTHING`,
		svc.ID, svc.Name, svc.ModelName, svc.ModelVersion, svc.Engine, svc.Backend, svc.Image,
		cmd, args, svc.Port, svc.Replicas, svc.MinReplicas, svc.MaxReplicas, svc.GPUPerReplica,
		resources, env, svc.Endpoint, svc.ServiceType, svc.NodePort, svc.HealthPath,
		svc.MaxConcurrency, autoscaling, model.InferencePhasePending, svc.Submitter,
		svc.ModelVersionRef, svc.SourceRunID, svc.PreviousModelVersion, svc.PreviousModelVersionRef,
		svc.PreviousSourceRunID, svc.PreviousImage, svc.TrainingImage, svc.CheckpointSHA256)
	if err != nil {
		return fmt.Errorf("insert inference service: %w", err)
	}
	return nil
}

func (s *pgStore) GetInferenceService(ctx context.Context, id string) (*model.InferenceService, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+inferenceServiceColumns+` FROM inference_service WHERE id = $1`, id)
	svc, err := scanInferenceService(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return svc, err
}

func (s *pgStore) GetInferenceServiceByModel(ctx context.Context, modelName string) (*model.InferenceService, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+inferenceServiceColumns+` FROM inference_service WHERE model_name = $1`, modelName)
	svc, err := scanInferenceService(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return svc, err
}

func (s *pgStore) ListInferenceServices(ctx context.Context, phase string, limit, offset int) ([]*model.InferenceService, error) {
	limit = util.NormalizeListLimit(limit)
	if offset < 0 {
		offset = 0
	}
	q := `SELECT ` + inferenceServiceColumns + ` FROM inference_service`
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
	var out []*model.InferenceService
	for rows.Next() {
		svc, err := scanInferenceService(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, svc)
	}
	return out, rows.Err()
}

// ListActiveInferenceServices 返回可路由的服务（Running 且 endpoint 非空）
func (s *pgStore) ListActiveInferenceServices(ctx context.Context) ([]*model.InferenceService, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+inferenceServiceColumns+`
		FROM inference_service WHERE phase = 'Running' AND endpoint <> '' ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.InferenceService
	for rows.Next() {
		svc, err := scanInferenceService(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, svc)
	}
	return out, rows.Err()
}

// ListPendingInferenceServices 返回待下发 CRD 的服务（crd_name 为空）
func (s *pgStore) ListPendingInferenceServices(ctx context.Context, limit int) ([]*model.InferenceService, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+inferenceServiceColumns+`
		FROM inference_service WHERE crd_name IS NULL OR crd_name = '' ORDER BY created_at ASC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.InferenceService
	for rows.Next() {
		svc, err := scanInferenceService(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, svc)
	}
	return out, rows.Err()
}

// UpdateInferenceServiceSpec 更新服务期望配置（PUT / scale 后调用）
func (s *pgStore) UpdateInferenceServiceSpec(ctx context.Context, svc *model.InferenceService) error {
	cmd := util.MarshalJSON(svc.Command, "[]")
	args := util.MarshalJSON(svc.Args, "[]")
	resources := util.MarshalJSON(svc.Resources, "{}")
	env := util.MarshalJSON(svc.Env, "{}")
	autoscaling := util.MarshalJSON(svc.Autoscaling, "{}")
	res, err := s.db.ExecContext(ctx, `
		UPDATE inference_service SET name=$2, model_name=$3, model_version=$4, engine=$5, backend=$6,
			image=$7, command=$8, args=$9, port=$10, replicas=$11, min_replicas=$12, max_replicas=$13,
			gpu_per_replica=$14, resources=$15, env=$16, endpoint=$17, service_type=$18, node_port=$19,
			health_path=$20, max_concurrency=$21, autoscaling=$22, updated_at=now(),
			model_version_ref=$23, source_run_id=$24, previous_model_version=$25,
			previous_model_version_ref=$26, previous_source_run_id=$27, previous_image=$28,
			training_image=$29, checkpoint_sha256=$30
		WHERE id=$1`,
		svc.ID, svc.Name, svc.ModelName, svc.ModelVersion, svc.Engine, svc.Backend,
		svc.Image, cmd, args, svc.Port, svc.Replicas, svc.MinReplicas, svc.MaxReplicas,
		svc.GPUPerReplica, resources, env, svc.Endpoint, svc.ServiceType, svc.NodePort,
		svc.HealthPath, svc.MaxConcurrency, autoscaling, svc.ModelVersionRef, svc.SourceRunID,
		svc.PreviousModelVersion, svc.PreviousModelVersionRef, svc.PreviousSourceRunID, svc.PreviousImage,
		svc.TrainingImage, svc.CheckpointSHA256)
	if err != nil {
		return fmt.Errorf("update inference service spec: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetInferenceServiceCRD 回写 CRD 名称（下发成功后）
func (s *pgStore) SetInferenceServiceCRD(ctx context.Context, id, crdName string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE inference_service SET crd_name=$2, updated_at=now() WHERE id=$1`, id, crdName)
	return err
}

// UpdateInferenceServiceStatus 把 CRD 状态同步回 PG
func (s *pgStore) UpdateInferenceServiceStatus(ctx context.Context, id, phase, endpoint string, ready, current int32, message string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE inference_service SET phase=$2, endpoint=CASE WHEN $3 <> '' THEN $3 ELSE endpoint END,
			ready_replicas=$4, current_replicas=$5, message=$6, updated_at=now()
		WHERE id=$1`, id, phase, endpoint, ready, current, message)
	return err
}

// CountInferenceServicesByModelVersion 统计仍引用指定模型版本的推理服务数量（删除模型版本前保护）。
func (s *pgStore) CountInferenceServicesByModelVersion(ctx context.Context, ref, modelName, version string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `
		SELECT count(*) FROM inference_service
		WHERE ($1 <> '' AND model_version_ref = $1)
		   OR ($2 <> '' AND $3 <> '' AND model_name = $2 AND model_version = $3)`,
		ref, modelName, version).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count inference services by model version: %w", err)
	}
	return n, nil
}

func (s *pgStore) DeleteInferenceService(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM inference_service WHERE id=$1`, id)
	return err
}

func (s *pgStore) LogInferenceRequest(ctx context.Context, l *model.InferenceRequestLog) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO inference_request_log (request_id, model, service_id, provider, model_version,
			api_key_id, project, is_canary, status, stream, prompt_tokens, completion_tokens,
			cached_tokens, prompt_length, ttft_ms, tpot_ms, latency_ms, total_cost, client_ip, error)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20)`,
		l.RequestID, l.Model, l.ServiceID, l.Provider, l.ModelVersion, l.APIKeyID, l.Project,
		l.IsCanary, l.Status, l.Stream, l.PromptTokens, l.CompletionTokens, l.CachedTokens,
		l.PromptLength, l.TTFTMs, l.TPOTMs, l.LatencyMs, l.TotalCost, l.ClientIP, l.Error)
	return err
}

func (s *pgStore) ListInferenceRequestLogs(ctx context.Context, modelName string, limit int) ([]*model.InferenceRequestLog, error) {
	limit = util.NormalizeListLimit(limit)
	q := `SELECT id, request_id, model, service_id, provider, model_version, api_key_id, project,
		is_canary, status, stream, prompt_tokens, completion_tokens, cached_tokens, prompt_length, ttft_ms, tpot_ms,
		latency_ms, total_cost, client_ip, error, created_at
		FROM inference_request_log`
	args := []any{}
	if modelName != "" {
		q += ` WHERE model = $1`
		args = append(args, modelName)
	}
	q += fmt.Sprintf(` ORDER BY created_at DESC LIMIT %d`, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.InferenceRequestLog
	for rows.Next() {
		var l model.InferenceRequestLog
		if err := rows.Scan(&l.ID, &l.RequestID, &l.Model, &l.ServiceID, &l.Provider, &l.ModelVersion,
			&l.APIKeyID, &l.Project, &l.IsCanary, &l.Status, &l.Stream, &l.PromptTokens,
			&l.CompletionTokens, &l.CachedTokens, &l.PromptLength, &l.TTFTMs, &l.TPOTMs, &l.LatencyMs,
			&l.TotalCost, &l.ClientIP, &l.Error, &l.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, &l)
	}
	return out, rows.Err()
}

// PromptLengthDistribution 返回最近 N 分钟内各模型的 prompt_length 分布统计
// 用于漂移检测：对比线上分布与训练基线
type PromptLengthDistribution struct {
	Model       string
	SampleCount int
	AvgLength   float64
	P50         float64
	P95         float64
	MaxLength   int
}

func (s *pgStore) PromptLengthDistribution(ctx context.Context, minutes int) ([]PromptLengthDistribution, error) {
	if minutes <= 0 {
		minutes = 60
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT model, count(*) as cnt, avg(prompt_length) as avg_len,
			percentile_cont(0.5) within group (order by prompt_length) as p50,
			percentile_cont(0.95) within group (order by prompt_length) as p95,
			max(prompt_length) as max_len
		FROM inference_request_log
		WHERE prompt_length > 0 AND created_at > now() - $1 * interval '1 minute'
		GROUP BY model`, minutes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PromptLengthDistribution
	for rows.Next() {
		var d PromptLengthDistribution
		if err := rows.Scan(&d.Model, &d.SampleCount, &d.AvgLength, &d.P50, &d.P95, &d.MaxLength); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
