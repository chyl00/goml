package store // store 层：阶段 C 治理（API Key / Usage 台账 / 评测任务）

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"base/internal/model"
	"base/internal/util"
)

// CreateInferenceAPIKey 保存 API Key 元数据（仅存哈希）
func (s *pgStore) CreateInferenceAPIKey(ctx context.Context, k *model.InferenceAPIKey) error {
	scopes := util.MarshalJSON(k.Scopes, "[]")
	allowed := util.MarshalJSON(k.AllowedModels, "[]")
	allowedProjects := util.MarshalJSON(k.AllowedProjects, "[]")
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO inference_api_key (id, name, key_prefix, key_hash, project, scopes, allowed_models, allowed_projects,
			rpm_limit, tpm_limit, token_budget, enabled, expires_at, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		k.ID, k.Name, k.KeyPrefix, k.KeyHash, k.Project, scopes, allowed, allowedProjects, k.RPMLimit,
		k.TPMLimit, k.TokenBudget, k.Enabled, k.ExpiresAt, k.CreatedBy)
	if err != nil {
		return fmt.Errorf("insert inference api key: %w", err)
	}
	return nil
}

const inferenceAPIKeyColumns = `id, name, key_prefix, key_hash, project, scopes, allowed_models, allowed_projects,
	rpm_limit, tpm_limit, token_budget, enabled, expires_at, created_by, created_at`

func scanInferenceAPIKey(sc interface{ Scan(...any) error }) (*model.InferenceAPIKey, error) {
	var k model.InferenceAPIKey
	var scopesJSON, allowedJSON, allowedProjectsJSON []byte
	var expires sql.NullTime
	if err := sc.Scan(&k.ID, &k.Name, &k.KeyPrefix, &k.KeyHash, &k.Project, &scopesJSON,
		&allowedJSON, &allowedProjectsJSON, &k.RPMLimit, &k.TPMLimit, &k.TokenBudget, &k.Enabled, &expires,
		&k.CreatedBy, &k.CreatedAt); err != nil {
		return nil, err
	}
	if expires.Valid {
		t := expires.Time
		k.ExpiresAt = &t
	}
	// 清空哈希：model 对象在 logic 层流转时不应携带 key_hash（防日志/序列化泄露）
	k.KeyHash = ""
	if err := json.Unmarshal(scopesJSON, &k.Scopes); err != nil {
		log.Printf("unmarshal scopes: %v", err)
	}
	if err := json.Unmarshal(allowedJSON, &k.AllowedModels); err != nil {
		log.Printf("unmarshal allowed models: %v", err)
	}
	if err := json.Unmarshal(allowedProjectsJSON, &k.AllowedProjects); err != nil {
		log.Printf("unmarshal allowed projects: %v", err)
	}
	return &k, nil
}

func (s *pgStore) GetInferenceAPIKey(ctx context.Context, id string) (*model.InferenceAPIKey, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+inferenceAPIKeyColumns+` FROM inference_api_key WHERE id=$1`, id)
	k, err := scanInferenceAPIKey(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return k, err
}

func (s *pgStore) GetInferenceAPIKeyByHash(ctx context.Context, hash string) (*model.InferenceAPIKey, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+inferenceAPIKeyColumns+` FROM inference_api_key WHERE key_hash=$1`, hash)
	k, err := scanInferenceAPIKey(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return k, err
}

func (s *pgStore) ListInferenceAPIKeys(ctx context.Context, project string, limit int) ([]*model.InferenceAPIKey, error) {
	limit = util.NormalizeListLimit(limit)
	// project 为空时返回空列表，不跨项目泄露数据
	if project == "" {
		return nil, nil
	}
	q := `SELECT ` + inferenceAPIKeyColumns + ` FROM inference_api_key WHERE project=$1`
	args := []any{project}
	q += ` ORDER BY created_at DESC LIMIT $2`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.InferenceAPIKey
	for rows.Next() {
		k, err := scanInferenceAPIKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// ListAllInferenceAPIKeys 跨项目查询全量 API Key（按创建时间倒序）。
// 仅用于已通过 admin 鉴权的调用链路；请勿在按项目隔离的查询中直接调用。
func (s *pgStore) ListAllInferenceAPIKeys(ctx context.Context, limit int) ([]*model.InferenceAPIKey, error) {
	limit = util.NormalizeListLimit(limit)
	q := `SELECT ` + inferenceAPIKeyColumns + ` FROM inference_api_key ORDER BY created_at DESC LIMIT $1`
	rows, err := s.db.QueryContext(ctx, q, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.InferenceAPIKey
	for rows.Next() {
		k, err := scanInferenceAPIKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// RevokeInferenceAPIKey 吊销（软删除 enabled=false）
func (s *pgStore) RevokeInferenceAPIKey(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE inference_api_key SET enabled=false WHERE id=$1`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetInferenceAPIKeyExpiresAt 更新 API Key 过期时间（轮转时给旧 Key 设置宽限期）。
func (s *pgStore) SetInferenceAPIKeyExpiresAt(ctx context.Context, id string, expiresAt *time.Time) error {
	res, err := s.db.ExecContext(ctx, `UPDATE inference_api_key SET expires_at=$2 WHERE id=$1`, id, expiresAt)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SaveInferenceUsage 写入 Token/成本台账
func (s *pgStore) SaveInferenceUsage(ctx context.Context, u *model.InferenceUsage) error {
	source := u.Source
	if source == "" {
		source = "gateway"
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO inference_usage (request_id, provider, model, model_version, service_id, api_key_id, project, owner,
			prompt_tokens, completion_tokens, cached_tokens, input_cost, output_cost, total_cost,
			latency_ms, ttft_ms, tpot_ms, status, stream, is_canary, fallback_from, error, source)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23)`,
		u.RequestID, u.Provider, u.Model, u.ModelVersion, u.ServiceID, u.APIKeyID, u.Project, u.Owner,
		u.PromptTokens, u.CompletionTokens, u.CachedTokens, u.InputCost, u.OutputCost, u.TotalCost,
		u.LatencyMs, u.TTFTMs, u.TPOTMs, u.Status, u.Stream, u.IsCanary, u.FallbackFrom, u.Error, source)
	return err
}

const inferenceUsageSelectCols = `id, request_id, provider, model, model_version, service_id, api_key_id, project, owner,
	prompt_tokens, completion_tokens, cached_tokens, input_cost, output_cost, total_cost,
	latency_ms, ttft_ms, tpot_ms, status, stream, is_canary, fallback_from, error, source, created_at`

func scanInferenceUsageRows(rows *sql.Rows) ([]*model.InferenceUsage, error) {
	defer rows.Close()
	var out []*model.InferenceUsage
	for rows.Next() {
		var u model.InferenceUsage
		if err := rows.Scan(&u.ID, &u.RequestID, &u.Provider, &u.Model, &u.ModelVersion, &u.ServiceID,
			&u.APIKeyID, &u.Project, &u.Owner, &u.PromptTokens, &u.CompletionTokens, &u.CachedTokens,
			&u.InputCost, &u.OutputCost, &u.TotalCost, &u.LatencyMs, &u.TTFTMs, &u.TPOTMs,
			&u.Status, &u.Stream, &u.IsCanary, &u.FallbackFrom, &u.Error, &u.Source, &u.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, &u)
	}
	return out, rows.Err()
}

func (s *pgStore) ListInferenceUsage(ctx context.Context, modelName, project string, limit int) ([]*model.InferenceUsage, error) {
	limit = util.NormalizeListLimit(limit)
	// project 为空时返回空列表，不跨项目泄露数据
	if project == "" {
		return nil, nil
	}
	q := `SELECT ` + inferenceUsageSelectCols + ` FROM inference_usage WHERE project=$1`
	args := []any{project}
	idx := 2
	if modelName != "" {
		q += fmt.Sprintf(" AND model=$%d", idx)
		args = append(args, modelName)
		idx++
	}
	q += fmt.Sprintf(` ORDER BY created_at DESC LIMIT $%d`, idx)
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	return scanInferenceUsageRows(rows)
}

// ListInferenceUsageByOwner 列出归属指定用户的用量台账（AI 助手 / Playground 等无项目归属调用）。
func (s *pgStore) ListInferenceUsageByOwner(ctx context.Context, owner, modelName string, limit int) ([]*model.InferenceUsage, error) {
	limit = util.NormalizeListLimit(limit)
	if owner == "" {
		return nil, nil
	}
	q := `SELECT ` + inferenceUsageSelectCols + ` FROM inference_usage WHERE owner=$1`
	args := []any{owner}
	idx := 2
	if modelName != "" {
		q += fmt.Sprintf(" AND model=$%d", idx)
		args = append(args, modelName)
		idx++
	}
	q += fmt.Sprintf(` ORDER BY created_at DESC LIMIT $%d`, idx)
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	return scanInferenceUsageRows(rows)
}

// ListAllInferenceUsage 跨项目列出用量台账（仅 admin 业务分支在未指定 project 时调用）。
func (s *pgStore) ListAllInferenceUsage(ctx context.Context, modelName string, limit int) ([]*model.InferenceUsage, error) {
	limit = util.NormalizeListLimit(limit)
	q := `SELECT ` + inferenceUsageSelectCols + ` FROM inference_usage WHERE 1=1`
	args := make([]any, 0, 2)
	idx := 1
	if modelName != "" {
		q += fmt.Sprintf(" AND model=$%d", idx)
		args = append(args, modelName)
		idx++
	}
	q += fmt.Sprintf(` ORDER BY created_at DESC LIMIT $%d`, idx)
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	return scanInferenceUsageRows(rows)
}

// InferenceUsageSummary 按 model 聚合成本台账：总 token / 总 cost / 请求数 / 平均延迟
type InferenceUsageSummary struct {
	Model         string  `json:"model"`
	Provider      string  `json:"provider"`
	RequestCount  int64   `json:"requestCount"`
	PromptTokens  int64   `json:"promptTokens"`
	CompletionTok int64   `json:"completionTokens"`
	TotalCost     float64 `json:"totalCost"`
	AvgLatencyMs  float64 `json:"avgLatencyMs"`
}

func scanInferenceUsageSummary(rows *sql.Rows) ([]*InferenceUsageSummary, error) {
	defer rows.Close()
	var out []*InferenceUsageSummary
	for rows.Next() {
		var r InferenceUsageSummary
		if err := rows.Scan(&r.Model, &r.Provider, &r.RequestCount, &r.PromptTokens,
			&r.CompletionTok, &r.TotalCost, &r.AvgLatencyMs); err != nil {
			return nil, err
		}
		out = append(out, &r)
	}
	return out, rows.Err()
}

func (s *pgStore) SummarizeInferenceUsage(ctx context.Context, project string) ([]*InferenceUsageSummary, error) {
	if project == "" {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT model, provider,
			COUNT(*) AS request_count,
			COALESCE(SUM(prompt_tokens), 0) AS prompt_tokens,
			COALESCE(SUM(completion_tokens), 0) AS completion_tokens,
			COALESCE(SUM(total_cost), 0) AS total_cost,
			COALESCE(AVG(latency_ms), 0) AS avg_latency_ms
		FROM inference_usage WHERE project=$1
		GROUP BY model, provider ORDER BY total_cost DESC`, project)
	if err != nil {
		return nil, err
	}
	return scanInferenceUsageSummary(rows)
}

// SummarizeAllInferenceUsage 跨项目汇总用量台账（仅 admin 业务分支在未指定 project 时调用）。
func (s *pgStore) SummarizeAllInferenceUsage(ctx context.Context) ([]*InferenceUsageSummary, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT model, provider,
			COUNT(*) AS request_count,
			COALESCE(SUM(prompt_tokens), 0) AS prompt_tokens,
			COALESCE(SUM(completion_tokens), 0) AS completion_tokens,
			COALESCE(SUM(total_cost), 0) AS total_cost,
			COALESCE(AVG(latency_ms), 0) AS avg_latency_ms
		FROM inference_usage
		GROUP BY model, provider ORDER BY total_cost DESC`)
	if err != nil {
		return nil, err
	}
	return scanInferenceUsageSummary(rows)
}

// SummarizeInferenceUsageByOwner 按归属用户汇总用量台账。
func (s *pgStore) SummarizeInferenceUsageByOwner(ctx context.Context, owner string) ([]*InferenceUsageSummary, error) {
	if owner == "" {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT model, provider,
			COUNT(*) AS request_count,
			COALESCE(SUM(prompt_tokens), 0) AS prompt_tokens,
			COALESCE(SUM(completion_tokens), 0) AS completion_tokens,
			COALESCE(SUM(total_cost), 0) AS total_cost,
			COALESCE(AVG(latency_ms), 0) AS avg_latency_ms
		FROM inference_usage WHERE owner=$1
		GROUP BY model, provider ORDER BY total_cost DESC`, owner)
	if err != nil {
		return nil, err
	}
	return scanInferenceUsageSummary(rows)
}
func (s *pgStore) CreateInferenceEvaluation(ctx context.Context, e *model.InferenceEvaluation) error {
	res := []byte("{}")
	if len(e.Result) > 0 {
		res = e.Result
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO inference_evaluation (id, model, status, total_samples, result, project_id, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		e.ID, e.Model, e.Status, e.TotalSamples, res, e.ProjectID, e.CreatedBy)
	return err
}

func (s *pgStore) UpdateInferenceEvaluation(ctx context.Context, e *model.InferenceEvaluation) error {
	res := []byte("{}")
	if len(e.Result) > 0 {
		res = e.Result
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE inference_evaluation SET status=$2, passed_samples=$3, pass_rate=$4, avg_score=$5,
			avg_latency_ms=$6, total_cost=$7, result=$8, error=$9, updated_at=now()
		WHERE id=$1`,
		e.ID, e.Status, e.PassedSamples, e.PassRate, e.AvgScore, e.AvgLatencyMs, e.TotalCost, res, e.Error)
	return err
}

func (s *pgStore) GetInferenceEvaluation(ctx context.Context, id string) (*model.InferenceEvaluation, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, model, status, total_samples, passed_samples, pass_rate, avg_score,
			avg_latency_ms, total_cost, result, error, project_id, created_by, created_at, updated_at
		FROM inference_evaluation WHERE id=$1`, id)
	var e model.InferenceEvaluation
	var res []byte
	err := row.Scan(&e.ID, &e.Model, &e.Status, &e.TotalSamples, &e.PassedSamples, &e.PassRate,
		&e.AvgScore, &e.AvgLatencyMs, &e.TotalCost, &res, &e.Error, &e.ProjectID, &e.CreatedBy, &e.CreatedAt, &e.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	e.Result = json.RawMessage(res)
	return &e, nil
}

// ListInferenceEvaluations 评测列表（管理员/系统内部不限制；面向用户的查询应使用 ListInferenceEvaluationsScoped）。
func (s *pgStore) ListInferenceEvaluations(ctx context.Context, modelName string, limit int) ([]*model.InferenceEvaluation, error) {
	return s.ListInferenceEvaluationsScoped(ctx, modelName, "", limit)
}

// ListInferenceEvaluationsScoped 按主体可见范围列出评测任务（S-05 多租户读隔离；subject 为空 = 不限制）。
func (s *pgStore) ListInferenceEvaluationsScoped(ctx context.Context, modelName, subject string, limit int) ([]*model.InferenceEvaluation, error) {
	limit = util.NormalizeListLimit(limit)
	q := `SELECT id, model, status, total_samples, passed_samples, pass_rate, avg_score,
		avg_latency_ms, total_cost, result, error, project_id, created_by, created_at, updated_at FROM inference_evaluation`
	args := []any{}
	conds := []string{}
	if modelName != "" {
		args = append(args, modelName)
		conds = append(conds, fmt.Sprintf("model=$%d", len(args)))
	}
	if subject != "" {
		args = append(args, subject)
		conds = append(conds, resourceAccessSQL("created_by", "project_id", fmt.Sprintf("$%d", len(args))))
	}
	if len(conds) > 0 {
		q += ` WHERE ` + strings.Join(conds, " AND ")
	}
	q += fmt.Sprintf(` ORDER BY created_at DESC LIMIT $%d`, len(args)+1)
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.InferenceEvaluation
	for rows.Next() {
		var e model.InferenceEvaluation
		var res []byte
		if err := rows.Scan(&e.ID, &e.Model, &e.Status, &e.TotalSamples, &e.PassedSamples,
			&e.PassRate, &e.AvgScore, &e.AvgLatencyMs, &e.TotalCost, &res, &e.Error,
			&e.ProjectID, &e.CreatedBy, &e.CreatedAt, &e.UpdatedAt); err != nil {
			return nil, err
		}
		e.Result = json.RawMessage(res)
		out = append(out, &e)
	}
	return out, rows.Err()
}
