// 阶段 C 优化：网关治理业务逻辑（多厂商目录 / API Key / 成本台账 / 评测门禁 / 模型资产血缘）
package logic

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"base/internal/gateway"
	"base/internal/model"
	"base/internal/store"
	"base/internal/types"
)

func newGovernanceID(prefix string) string {
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
	}
	return fmt.Sprintf("%s-%d-%s", prefix, time.Now().UnixNano(), hex.EncodeToString(buf))
}

func actorOr(actor string) string {
	if strings.TrimSpace(actor) == "" {
		return "system"
	}
	return actor
}

// Providers 返回已配置的厂商能力目录（密钥脱敏：仅 HasKey/Healthy）
func (l *InferenceLogic) Providers() any {
	if l.svcCtx.Gateway == nil {
		return []any{}
	}
	return l.svcCtx.Gateway.ProviderCatalog()
}

// Models 返回模型目录（别名/能力/上下文窗口/本地与云绑定）
func (l *InferenceLogic) Models() any {
	if l.svcCtx.Gateway == nil {
		return []any{}
	}
	return l.svcCtx.Gateway.ModelCatalog()
}

func inferenceAPIKeyToResp(k *model.InferenceAPIKey) *types.InferenceAPIKeyResp {
	return &types.InferenceAPIKeyResp{
		ID: k.ID, Name: k.Name, KeyPrefix: k.KeyPrefix, Project: k.Project,
		Scopes: k.Scopes, AllowedModels: k.AllowedModels, AllowedProjects: k.AllowedProjects, RPMLimit: k.RPMLimit,
		TPMLimit: k.TPMLimit, TokenBudget: k.TokenBudget, Enabled: k.Enabled,
		ExpiresAt: k.ExpiresAt, CreatedBy: k.CreatedBy, CreatedAt: k.CreatedAt,
	}
}

// CreateAPIKey 创建推理 API Key（仅返回一次明文，库中只存 sha256 哈希）
func (l *InferenceLogic) CreateAPIKey(req *types.CreateInferenceAPIKeyReq, actor string) (*types.InferenceAPIKeyResp, error) {
	if strings.TrimSpace(req.Name) == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalidArgument)
	}
	plaintext, prefix, hash, err := gateway.GenerateAPIKey()
	if err != nil {
		return nil, fmt.Errorf("generate api key: %w", err)
	}
	project := strings.TrimSpace(req.Project)
	if project == "" {
		project = "default"
	}
	createdBy := req.CreatedBy
	if createdBy == "" {
		createdBy = actorOr(actor)
	}
	k := &model.InferenceAPIKey{
		ID: newGovernanceID("key"), Name: req.Name, KeyPrefix: prefix, KeyHash: hash,
		Project: project, Scopes: req.Scopes, AllowedModels: req.AllowedModels, AllowedProjects: req.AllowedProjects,
		RPMLimit: req.RPMLimit, TPMLimit: req.TPMLimit, TokenBudget: req.TokenBudget,
		Enabled: true, ExpiresAt: req.ExpiresAt, CreatedBy: createdBy,
	}
	if err := l.svcCtx.Store.CreateInferenceAPIKey(l.ctx, k); err != nil {
		return nil, err
	}
	if l.svcCtx.Gateway != nil {
		l.svcCtx.Gateway.InvalidateAPIKeyCache()
	}
	_ = l.svcCtx.Store.CreateAuditLog(l.ctx, actorOr(actor), "create_inference_api_key", "inference_api_key", k.ID,
		map[string]any{"name": k.Name, "project": k.Project, "keyPrefix": k.KeyPrefix, "allowedModels": k.AllowedModels}, "")
	resp := inferenceAPIKeyToResp(k)
	resp.APIKey = plaintext
	return resp, nil
}

// ListAPIKeys 列出 API Key 元数据（永不返回哈希/明文）
func (l *InferenceLogic) ListAPIKeys(project, limitStr string) ([]*types.InferenceAPIKeyResp, error) {
	limit, _ := strconv.Atoi(limitStr)
	items, err := l.svcCtx.Store.ListInferenceAPIKeys(l.ctx, project, limit)
	if err != nil {
		return nil, err
	}
	out := make([]*types.InferenceAPIKeyResp, 0, len(items))
	for _, k := range items {
		out = append(out, inferenceAPIKeyToResp(k))
	}
	return out, nil
}

// RevokeAPIKey 吊销 API Key（软删除 + 清缓存立即生效）
func (l *InferenceLogic) RevokeAPIKey(id, actor string) error {
	if err := l.svcCtx.Store.RevokeInferenceAPIKey(l.ctx, id); err != nil {
		return err
	}
	if l.svcCtx.Gateway != nil {
		l.svcCtx.Gateway.InvalidateAPIKeyCache()
	}
	_ = l.svcCtx.Store.CreateAuditLog(l.ctx, actorOr(actor), "revoke_inference_api_key", "inference_api_key", id, nil, "")
	return nil
}

// Usage 查询 Token/成本台账
func (l *InferenceLogic) Usage(modelName, project, limitStr string) ([]*types.InferenceUsageResp, error) {
	limit, _ := strconv.Atoi(limitStr)
	items, err := l.svcCtx.Store.ListInferenceUsage(l.ctx, modelName, project, limit)
	if err != nil {
		return nil, err
	}
	out := make([]*types.InferenceUsageResp, 0, len(items))
	for _, u := range items {
		out = append(out, &types.InferenceUsageResp{
			ID: u.ID, RequestID: u.RequestID, Provider: u.Provider, Model: u.Model,
			ModelVersion: u.ModelVersion, ServiceID: u.ServiceID, APIKeyID: u.APIKeyID,
			Project: u.Project, PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens,
			CachedTokens: u.CachedTokens, InputCost: u.InputCost, OutputCost: u.OutputCost,
			TotalCost: u.TotalCost, LatencyMs: u.LatencyMs, TTFTMs: u.TTFTMs, TPOTMs: u.TPOTMs,
			Status: u.Status, Stream: u.Stream, IsCanary: u.IsCanary, FallbackFrom: u.FallbackFrom,
			Error: u.Error, CreatedAt: u.CreatedAt,
		})
	}
	return out, nil
}

// SummarizeUsage 按 model+provider 聚合成本台账（总 token / 总 cost / 请求数 / 平均延迟）
func (l *InferenceLogic) SummarizeUsage(project string) ([]*store.InferenceUsageSummary, error) {
	return l.svcCtx.Store.SummarizeInferenceUsage(l.ctx, project)
}

// CanaryStats 查询某 Canary 路由的窗口统计（A/B 测试评估）
func (l *InferenceLogic) CanaryStats(model, provider string) (*types.CanaryStatsResp, error) {
	if l.svcCtx.Gateway == nil {
		return nil, fmt.Errorf("gateway not initialized")
	}
	req, errs, errRate, avgLat := l.svcCtx.Gateway.CanaryWindowStats(model, provider)
	return &types.CanaryStatsResp{
		Model: model, Provider: provider,
		Requests: req, Errors: errs, ErrorRate: errRate, AvgLatencyMs: avgLat,
	}, nil
}

type evalGateResult struct {
	Passed          bool    `json:"passed"`
	Reason          string  `json:"reason,omitempty"`
	PassRateMin     float64 `json:"passRateMin,omitempty"`
	AvgLatencyMaxMs float64 `json:"avgLatencyMaxMs,omitempty"`
}

type evalResultPayload struct {
	Summary *gateway.EvalSummary `json:"summary"`
	Gate    evalGateResult       `json:"gate"`
}

func evaluationToResp(e *model.InferenceEvaluation) *types.InferenceEvaluationResp {
	resp := &types.InferenceEvaluationResp{
		ID: e.ID, Model: e.Model, Status: e.Status, TotalSamples: e.TotalSamples,
		PassedSamples: e.PassedSamples, PassRate: e.PassRate, AvgScore: e.AvgScore,
		AvgLatencyMs: e.AvgLatencyMs, TotalCost: e.TotalCost, Result: e.Result,
		Error: e.Error, CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
	}
	if len(e.Result) > 0 && e.Status == "Succeeded" {
		var payload evalResultPayload
		if json.Unmarshal(e.Result, &payload) == nil {
			passed := payload.Gate.Passed
			resp.GatePassed = &passed
		}
	}
	return resp
}

// CreateEvaluation 创建异步评测任务（执行器中复用网关路由，可做跨厂商对比与发布门禁）
func (l *InferenceLogic) CreateEvaluation(req *types.CreateInferenceEvaluationReq, actor string) (*types.InferenceEvaluationResp, error) {
	if strings.TrimSpace(req.Model) == "" {
		return nil, fmt.Errorf("%w: model is required", ErrInvalidArgument)
	}
	if len(req.Samples) == 0 {
		return nil, fmt.Errorf("%w: samples is required", ErrInvalidArgument)
	}
	if req.MaxTokens <= 0 {
		req.MaxTokens = 128
	}
	if req.MaxTokens > 32768 {
		return nil, fmt.Errorf("%w: maxTokens must be <= 32768", ErrInvalidArgument)
	}
	e := &model.InferenceEvaluation{
		ID: newGovernanceID("eval"), Model: req.Model, Status: "Running",
		TotalSamples: len(req.Samples), Result: json.RawMessage(`{}`),
	}
	if err := l.svcCtx.Store.CreateInferenceEvaluation(l.ctx, e); err != nil {
		return nil, err
	}
	created, err := l.svcCtx.Store.GetInferenceEvaluation(l.ctx, e.ID)
	if err == nil {
		e = created
	}
	_ = l.svcCtx.Store.CreateAuditLog(l.ctx, actorOr(actor), "create_inference_evaluation", "inference_evaluation", e.ID,
		map[string]any{"model": req.Model, "samples": len(req.Samples)}, "")

	samples := make([]gateway.EvalSample, 0, len(req.Samples))
	for _, s := range req.Samples {
		samples = append(samples, gateway.EvalSample{Input: s.Input, Expected: s.Expected})
	}
	maxTokens := req.MaxTokens
	temperature := req.Temperature
	passRateMin := req.PassRateMin
	avgLatencyMaxMs := req.AvgLatencyMaxMs
	evalID := e.ID
	modelName := req.Model

	go func() {
		// 异步评测：继承请求 ctx 的值但不继承取消信号（WithoutCancel），
		// 请求完成后 goroutine 仍可运行 10 分钟；服务关闭时 write 失败会被日志捕获
		ctx, cancel := context.WithTimeout(context.WithoutCancel(l.ctx), 10*time.Minute)
		defer cancel()
		upd := &model.InferenceEvaluation{ID: evalID, Model: modelName, TotalSamples: len(samples), Status: "Failed"}
		if l.svcCtx.Gateway == nil {
			upd.Error = "gateway not enabled"
			upd.UpdatedAt = time.Now()
			if err := l.svcCtx.Store.UpdateInferenceEvaluation(ctx, upd); err != nil {
				log.Printf("evaluation %s: update failed: %v", evalID, err)
			}
			return
		}
		summary, err := l.svcCtx.Gateway.Evaluate(ctx, modelName, samples, maxTokens, temperature)
		if err != nil {
			upd.Error = err.Error()
			upd.UpdatedAt = time.Now()
			if err := l.svcCtx.Store.UpdateInferenceEvaluation(ctx, upd); err != nil {
				log.Printf("evaluation %s: update failed: %v", evalID, err)
			}
			return
		}
		// 结果归档到 MLflow（失败不影响评测主流程；无 MLflow 时自动降级）
		if l.svcCtx.MLflow != nil {
			if exp, expErr := l.svcCtx.MLflow.GetOrCreateExperiment(ctx, "inference-evaluations"); expErr == nil {
				if runID, runErr := l.svcCtx.MLflow.CreateRun(ctx, exp.ExperimentID, "eval-"+modelName, map[string]string{
					"eval_id": evalID, "model": modelName,
				}); runErr == nil {
					_ = l.svcCtx.MLflow.LogMetric(ctx, runID, "pass_rate", summary.PassRate, 0, 0)
					_ = l.svcCtx.MLflow.LogMetric(ctx, runID, "avg_score", summary.AvgScore, 0, 0)
					_ = l.svcCtx.MLflow.LogMetric(ctx, runID, "avg_latency_ms", summary.AvgLatencyMs, 0, 0)
					_ = l.svcCtx.MLflow.LogMetric(ctx, runID, "total_cost", summary.TotalCost, 0, 0)
					_ = l.svcCtx.MLflow.LogMetric(ctx, runID, "passed_samples", float64(summary.PassedSamples), 0, 0)
				}
			}
		}
		gate := evalGateResult{Passed: true, PassRateMin: passRateMin, AvgLatencyMaxMs: avgLatencyMaxMs}
		if passRateMin > 0 && summary.PassRate < passRateMin {
			gate.Passed = false
			gate.Reason = fmt.Sprintf("passRate %.3f < gate %.3f", summary.PassRate, passRateMin)
		}
		if avgLatencyMaxMs > 0 && summary.AvgLatencyMs > avgLatencyMaxMs {
			gate.Passed = false
			if gate.Reason != "" {
				gate.Reason += "; "
			}
			gate.Reason += fmt.Sprintf("avgLatencyMs %.1f > gate %.1f", summary.AvgLatencyMs, avgLatencyMaxMs)
		}
		resultJSON, _ := json.Marshal(evalResultPayload{Summary: summary, Gate: gate})
		upd.Status = "Succeeded"
		upd.TotalSamples = summary.TotalSamples
		upd.PassedSamples = summary.PassedSamples
		upd.PassRate = summary.PassRate
		upd.AvgScore = summary.AvgScore
		upd.AvgLatencyMs = summary.AvgLatencyMs
		upd.TotalCost = summary.TotalCost
		upd.Result = resultJSON
		upd.UpdatedAt = time.Now()
		if err := l.svcCtx.Store.UpdateInferenceEvaluation(ctx, upd); err != nil {
			log.Printf("evaluation %s: update failed: %v", evalID, err)
		}
	}()
	return evaluationToResp(e), nil
}

// GetEvaluation 查询评测任务状态与结果
func (l *InferenceLogic) GetEvaluation(id string) (*types.InferenceEvaluationResp, error) {
	e, err := l.svcCtx.Store.GetInferenceEvaluation(l.ctx, id)
	if err != nil {
		return nil, err
	}
	return evaluationToResp(e), nil
}

// ListEvaluations 评测列表
func (l *InferenceLogic) ListEvaluations(modelName, limitStr string) ([]*types.InferenceEvaluationResp, error) {
	limit, _ := strconv.Atoi(limitStr)
	items, err := l.svcCtx.Store.ListInferenceEvaluations(l.ctx, modelName, limit)
	if err != nil {
		return nil, err
	}
	out := make([]*types.InferenceEvaluationResp, 0, len(items))
	for _, e := range items {
		out = append(out, evaluationToResp(e))
	}
	return out, nil
}

// Release 发布新版本/新镜像（保存上一可用版本快照，供一键回滚）
func (l *InferenceLogic) Release(id string, req *types.ReleaseInferenceServiceReq, actor string) (*types.InferenceServiceResp, error) {
	if req == nil {
		return nil, fmt.Errorf("%w: empty release request", ErrInvalidArgument)
	}
	resp, err := l.Update(id, &types.UpdateInferenceServiceReq{
		ModelVersion: req.ModelVersion, ModelVersionRef: req.ModelVersionRef, SourceRunID: req.SourceRunID,
		Image: req.Image, Args: req.Args, Env: req.Env, Replicas: req.Replicas,
		MaxConcurrency: req.MaxConcurrency, Autoscaling: req.Autoscaling,
	})
	if err != nil {
		return nil, err
	}
	_ = l.svcCtx.Store.CreateAuditLog(l.ctx, actorOr(actor), "release_inference_service", "inference_service", id,
		map[string]any{"modelVersion": req.ModelVersion, "image": req.Image, "modelVersionRef": req.ModelVersionRef}, "")
	return resp, nil
}

// Rollback 一键回滚到上一可用版本（交换当前版本与上一版本快照，并同步 CRD/网关缓存）
func (l *InferenceLogic) Rollback(id, actor string) (*types.InferenceServiceResp, error) {
	svc, err := l.svcCtx.Store.GetInferenceService(l.ctx, id)
	if err != nil {
		return nil, err
	}
	if svc.PreviousModelVersion == "" && svc.PreviousModelVersionRef == "" &&
		svc.PreviousSourceRunID == "" && svc.PreviousImage == "" {
		return nil, fmt.Errorf("%w: no previous revision to rollback", ErrInvalidArgument)
	}
	curVersion, curRef, curRun, curImage := svc.ModelVersion, svc.ModelVersionRef, svc.SourceRunID, svc.Image
	svc.ModelVersion, svc.ModelVersionRef, svc.SourceRunID, svc.Image =
		svc.PreviousModelVersion, svc.PreviousModelVersionRef, svc.PreviousSourceRunID, svc.PreviousImage
	svc.PreviousModelVersion, svc.PreviousModelVersionRef, svc.PreviousSourceRunID, svc.PreviousImage =
		curVersion, curRef, curRun, curImage
	if svc.ModelVersion == "" {
		svc.ModelVersion = curVersion
	}
	// PG 先行（事务内交换版本字段），CRD 后行（幂等 Update）——
	// 若 CRD 失败，PG 已更新但 CRD 旧，不一致窗口由对账循环收敛；
	// 若 PG 先行且失败，CRD 未被触碰，状态一致。
	if err := l.svcCtx.Store.UpdateInferenceServiceSpec(l.ctx, svc); err != nil {
		return nil, err
	}
	if l.svcCtx.K8s != nil && svc.CRDName != "" {
		if err := l.svcCtx.K8s.UpdateInferenceServiceCRDSpec(l.ctx, l.svcCtx.Config.K8s.Namespace, svc.CRDName, l.crdSpec(svc)); err != nil {
			return nil, fmt.Errorf("rollback inference crd: %w", err)
		}
	}
	if l.svcCtx.Gateway != nil {
		l.svcCtx.Gateway.InvalidateServiceCache(svc.ModelName)
	}
	_ = l.svcCtx.Store.CreateAuditLog(l.ctx, actorOr(actor), "rollback_inference_service", "inference_service", id,
		map[string]any{"fromVersion": curVersion, "toVersion": svc.ModelVersion}, "")
	updated, err := l.svcCtx.Store.GetInferenceService(l.ctx, id)
	if err != nil {
		return nil, err
	}
	return inferenceToResp(updated), nil
}

func sanitizeAssetName(s string) string {
	out := strings.ToLower(strings.TrimSpace(s))
	for _, r := range out {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			continue
		}
		out = strings.ReplaceAll(out, string(r), "-")
	}
	return out
}

// DeployModelVersion 从 MLflow Registered Model 版本一键发布推理服务（写入 modelVersionRef/sourceRunId 血缘）
func (l *InferenceLogic) DeployModelVersion(name, version string, req *types.DeployModelVersionReq, actor string) (*types.InferenceServiceResp, int, error) {
	if l.svcCtx.MLflow == nil {
		return nil, 0, ErrMLflowUnavailable
	}
	if strings.TrimSpace(name) == "" || strings.TrimSpace(version) == "" {
		return nil, 0, fmt.Errorf("%w: model name and version are required", ErrInvalidArgument)
	}
	versions, err := l.svcCtx.MLflow.SearchModelVersions(l.ctx, fmt.Sprintf("name='%s'", strings.ReplaceAll(name, "'", "")), 100)
	if err != nil {
		return nil, 0, err
	}
	found := false
	runID := ""
	for _, v := range versions {
		if v.Version == version {
			found = true
			runID = v.RunID
			break
		}
	}
	if !found {
		return nil, 0, fmt.Errorf("%w: model %s version %s not found in MLflow", ErrInvalidArgument, name, version)
	}
	// 模型版本固化：校验推理镜像与训练镜像一致（MLflow Run 标签 training_image）
	if runID != "" {
		if run, runErr := l.svcCtx.MLflow.GetRun(l.ctx, runID); runErr == nil {
			if trainingImg := run.Tags["training_image"]; trainingImg != "" {
				userImg := strings.TrimSpace(req.Image)
				if userImg != "" && userImg != trainingImg {
					return nil, http.StatusUnprocessableEntity,
						fmt.Errorf("%w: inference image %q does not match training image %q recorded in model version metadata",
							ErrInvalidArgument, userImg, trainingImg)
				}
			}
		}
	}
	if req == nil {
		req = &types.DeployModelVersionReq{}
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		id = fmt.Sprintf("infer-%s-%s", sanitizeAssetName(name), sanitizeAssetName(version))
	}
	modelName := strings.TrimSpace(req.ModelName)
	if modelName == "" {
		modelName = name
	}
	backend := strings.TrimSpace(req.Backend)
	if backend == "" {
		if strings.TrimSpace(req.Endpoint) != "" {
			backend = "external"
		} else {
			backend = "k8s"
		}
	}
	sub := &types.SubmitInferenceServiceReq{
		ID: id, Name: req.Name, ModelName: modelName, ModelVersion: version, Engine: req.Engine,
		Backend: backend, Image: req.Image, Args: req.Args, Env: req.Env, Endpoint: req.Endpoint,
		Replicas: req.Replicas, MinReplicas: req.MinReplicas, MaxReplicas: req.MaxReplicas,
		GPUPerReplica: req.GPUPerReplica, MaxConcurrency: req.MaxConcurrency,
		Autoscaling: req.Autoscaling, Submitter: req.Submitter,
		ModelVersionRef: name + ":" + version, SourceRunID: runID,
	}
	resp, status, err := l.Submit(sub)
	if err != nil {
		return nil, status, err
	}
	_ = l.svcCtx.Store.CreateAuditLog(l.ctx, actorOr(actor), "deploy_model_version", "inference_service", resp.ID,
		map[string]any{"model": name, "version": version, "runId": runID}, "")
	return resp, status, nil
}

// Lineage 返回推理服务 ↔ 模型资产血缘（MLflow Run / Registered Model 版本）
func (l *InferenceLogic) Lineage(id string) (*types.InferenceLineageResp, error) {
	svc, err := l.svcCtx.Store.GetInferenceService(l.ctx, id)
	if err != nil {
		return nil, err
	}
	resp := &types.InferenceLineageResp{
		ServiceID: svc.ID, ModelName: svc.ModelName, ModelVersion: svc.ModelVersion,
		ModelVersionRef: svc.ModelVersionRef, SourceRunID: svc.SourceRunID,
	}
	if svc.SourceRunID == "" && svc.ModelVersionRef == "" {
		return resp, nil
	}
	if l.svcCtx.MLflow == nil {
		resp.Warning = "mlflow not configured; lineage metadata only"
		return resp, nil
	}
	var warnings []string
	if svc.SourceRunID != "" {
		run, err := l.svcCtx.MLflow.GetRun(l.ctx, svc.SourceRunID)
		if err != nil {
			warnings = append(warnings, "fetch mlflow run failed: "+err.Error())
		} else {
			resp.MLflowRun = run
		}
	}
	if svc.ModelVersionRef != "" {
		name := svc.ModelVersionRef
		versionFilter := ""
		if i := strings.LastIndex(name, ":"); i > 0 {
			versionFilter = name[i+1:]
			name = name[:i]
		}
		filter := fmt.Sprintf("name='%s'", strings.ReplaceAll(name, "'", ""))
		versions, err := l.svcCtx.MLflow.SearchModelVersions(l.ctx, filter, 20)
		if err != nil {
			warnings = append(warnings, "fetch mlflow model versions failed: "+err.Error())
		} else {
			if versionFilter != "" {
				filtered := make([]any, 0, 1)
				for _, v := range versions {
					if v.Version == versionFilter {
						filtered = append(filtered, v)
					}
				}
				if len(filtered) == 0 {
					resp.MLflowModelVersions = versions
				} else {
					resp.MLflowModelVersions = filtered
				}
			} else {
				resp.MLflowModelVersions = versions
			}
		}
	}
	if len(warnings) > 0 {
		resp.Warning = strings.Join(warnings, "; ")
	}
	return resp, nil
}
