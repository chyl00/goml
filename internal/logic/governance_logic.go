// 阶段 C 优化：网关治理业务逻辑（多厂商目录 / API Key / 成本台账 / 评测门禁 / 模型资产血缘）
package logic

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"base/internal/mapping"
	"base/internal/model"
	"base/internal/ports"
	"base/internal/store"
	"base/internal/types"
	"base/internal/util"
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

// normalizeAPIKeyScopes 校验并规范化 API Key Scope：缺省授予默认最小权限集合；
// 未知/空字符串 scope 直接拒绝（避免拼写错误导致 Key 创建后不可用或意外宽松）。
func normalizeAPIKeyScopes(in []string) ([]string, error) {
	if len(in) == 0 {
		return ports.DefaultScopes(), nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		s := strings.TrimSpace(raw)
		if s == "" {
			return nil, fmt.Errorf("%w: scope must not be empty", ErrInvalidArgument)
		}
		if !ports.IsValidScope(s) {
			return nil, fmt.Errorf("%w: unsupported scope %q (allowed: %s, %s)", ErrInvalidArgument, s, ports.ScopeInferenceInvoke, ports.ScopeModelsList)
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out, nil
}

// normalizeStringList 清理字符串列表：trim、去重、拒绝空元素。
func normalizeStringList(field string, in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		v := strings.TrimSpace(raw)
		if v == "" {
			return nil, fmt.Errorf("%w: %s must not contain empty values", ErrInvalidArgument, field)
		}
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out, nil
}

// CreateAPIKey 创建推理 API Key（仅返回一次明文，库中只存 sha256 哈希）
func (l *InferenceLogic) CreateAPIKey(req *types.CreateInferenceAPIKeyReq, actor string) (*types.InferenceAPIKeyResp, error) {
	if strings.TrimSpace(req.Name) == "" {
		return nil, fmt.Errorf("%w: name is required", ErrInvalidArgument)
	}
	scopes, err := normalizeAPIKeyScopes(req.Scopes)
	if err != nil {
		return nil, err
	}
	allowedModels, err := normalizeStringList("allowedModels", req.AllowedModels)
	if err != nil {
		return nil, err
	}
	allowedProjects, err := normalizeStringList("allowedProjects", req.AllowedProjects)
	if err != nil {
		return nil, err
	}
	if req.RPMLimit < 0 || req.TPMLimit < 0 || req.TokenBudget < 0 {
		return nil, fmt.Errorf("%w: quota limits must be >= 0", ErrInvalidArgument)
	}
	plaintext, prefix, hash, err := ports.GenerateAPIKey()
	if err != nil {
		return nil, fmt.Errorf("generate api key: %w", err)
	}
	project := strings.TrimSpace(req.Project)
	if project == "" {
		project = "default"
	}
	// 项目存在性校验：default 为历史保留默认项目；其它项目必须存在且启用（admin 也不能绑定到不存在的项目）。
	if project != "default" {
		p, pErr := l.svcCtx.Store.GetProjectByName(l.ctx, project)
		if pErr != nil {
			if errors.Is(pErr, store.ErrNotFound) {
				return nil, fmt.Errorf("%w: project %q not found", ErrInvalidArgument, project)
			}
			return nil, pErr
		}
		if !p.Enabled {
			return nil, fmt.Errorf("%w: project %q is disabled", ErrInvalidArgument, project)
		}
	}
	if len(allowedProjects) > 0 && !slices.Contains(allowedProjects, project) {
		return nil, fmt.Errorf("%w: allowedProjects must include key project %q", ErrInvalidArgument, project)
	}
	// 多租户隔离：非 admin 只能在自己的项目下创建 API Key，且 CreatedBy 强制为本人（审计 P1-9）；
	// 项目成员还需具备写角色（viewer 只读，不能签发新凭据）。
	if !isAdminRequest(l.ctx) {
		p, err := requireProjectAccessByName(l.ctx, l.svcCtx.Store, project)
		if err != nil {
			return nil, err
		}
		if err := requireProjectWriteAccess(l.ctx, l.svcCtx.Store, p, "api key "+req.Name); err != nil {
			return nil, err
		}
	}
	createdBy := req.CreatedBy
	if createdBy == "" {
		createdBy = actorOr(actor)
	}
	if subject, admin, ok := actorIdentity(l.ctx); ok && !admin {
		createdBy = subject
	}
	k := &model.InferenceAPIKey{
		ID: newGovernanceID("key"), Name: req.Name, KeyPrefix: prefix, KeyHash: hash,
		Project: project, Scopes: scopes, AllowedModels: allowedModels, AllowedProjects: allowedProjects,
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
		map[string]any{"name": k.Name, "project": k.Project, "keyPrefix": k.KeyPrefix, "scopes": k.Scopes, "allowedModels": k.AllowedModels, "allowedProjects": k.AllowedProjects}, "")
	resp := inferenceAPIKeyToResp(k)
	resp.APIKey = plaintext
	return resp, nil
}

// ListAPIKeys 列出 API Key 元数据（永不返回哈希/明文）。
// 非 admin 仅能查看自己拥有的项目的 Key，不能通过 project 参数越权读取他人项目（审计 P1-9）。
func (l *InferenceLogic) ListAPIKeys(project, limitStr string) ([]*types.InferenceAPIKeyResp, error) {
	limit, _ := strconv.Atoi(limitStr)
	project = strings.TrimSpace(project)
	if !isAdminRequest(l.ctx) {
		var projects []string
		if project != "" {
			if _, err := requireProjectAccessByName(l.ctx, l.svcCtx.Store, project); err != nil {
				return nil, err
			}
			projects = []string{project}
		} else {
			names, err := accessibleProjectNames(l.ctx, l.svcCtx.Store)
			if err != nil {
				return nil, err
			}
			projects = names
		}
		normLimit := util.NormalizeListLimit(limit)
		items := make([]*model.InferenceAPIKey, 0)
		for _, p := range projects {
			page, err := l.svcCtx.Store.ListInferenceAPIKeys(l.ctx, p, normLimit)
			if err != nil {
				return nil, err
			}
			items = append(items, page...)
		}
		sort.SliceStable(items, func(i, j int) bool { return items[i].CreatedAt.After(items[j].CreatedAt) })
		if len(items) > normLimit {
			items = items[:normLimit]
		}
		out := make([]*types.InferenceAPIKeyResp, 0, len(items))
		for _, k := range items {
			out = append(out, inferenceAPIKeyToResp(k))
		}
		return out, nil
	}
	var (
		items []*model.InferenceAPIKey
		err   error
	)
	if project == "" {
		// 管理员不指定项目时查看全量 Key；Store 层保留空 project 返回空的隔离兜底。
		items, err = l.svcCtx.Store.ListAllInferenceAPIKeys(l.ctx, limit)
	} else {
		items, err = l.svcCtx.Store.ListInferenceAPIKeys(l.ctx, project, limit)
	}
	if err != nil {
		return nil, err
	}
	out := make([]*types.InferenceAPIKeyResp, 0, len(items))
	for _, k := range items {
		out = append(out, inferenceAPIKeyToResp(k))
	}
	return out, nil
}

// RevokeAPIKey 吊销 API Key（软删除 + 清缓存立即生效）；非 admin 只能吊销自己的 Key。
func (l *InferenceLogic) RevokeAPIKey(id, actor string) error {
	if !isAdminRequest(l.ctx) {
		k, err := l.svcCtx.Store.GetInferenceAPIKey(l.ctx, id)
		if err != nil {
			return err
		}
		if err := l.requireAPIKeyManage(k, id); err != nil {
			return err
		}
	}
	if err := l.svcCtx.Store.RevokeInferenceAPIKey(l.ctx, id); err != nil {
		return err
	}
	if l.svcCtx.Gateway != nil {
		l.svcCtx.Gateway.InvalidateAPIKeyCache()
	}
	_ = l.svcCtx.Store.CreateAuditLog(l.ctx, actorOr(actor), "revoke_inference_api_key", "inference_api_key", id, nil, "")
	return nil
}

// requireAPIKeyManage 校验调用方是否可管理指定 API Key：
// admin 全通；普通用户仅能管理自己创建的 Key 或其所属项目的 owner。
func (l *InferenceLogic) requireAPIKeyManage(k *model.InferenceAPIKey, id string) error {
	if isAdminRequest(l.ctx) {
		return nil
	}
	subject, _, _ := actorIdentity(l.ctx)
	allowed := k.CreatedBy == subject
	if !allowed && k.Project != "" {
		if p, pErr := l.svcCtx.Store.GetProjectByName(l.ctx, k.Project); pErr == nil && p.Owner == subject {
			allowed = true
		}
	}
	if !allowed {
		return fmt.Errorf("%w: api key %q belongs to another user", ErrForbidden, id)
	}
	return nil
}

// RotateAPIKey 轮转 API Key：生成同权限/配额的新 Key，默认立即吊销旧 Key；
// 可通过 GraceSeconds 给旧 Key 一个截止宽限期用于无停机切换。新明文仅本次响应返回。
func (l *InferenceLogic) RotateAPIKey(id string, req *types.RotateInferenceAPIKeyReq, actor string) (*types.InferenceAPIKeyResp, error) {
	if req == nil {
		req = &types.RotateInferenceAPIKeyReq{}
	}
	const maxGraceSeconds = 7 * 24 * 3600
	if req.GraceSeconds < 0 || req.GraceSeconds > maxGraceSeconds {
		return nil, fmt.Errorf("%w: graceSeconds must be in [0, %d]", ErrInvalidArgument, maxGraceSeconds)
	}
	old, err := l.svcCtx.Store.GetInferenceAPIKey(l.ctx, id)
	if err != nil {
		return nil, err
	}
	if err := l.requireAPIKeyManage(old, id); err != nil {
		return nil, err
	}
	if !old.Enabled {
		return nil, fmt.Errorf("%w: api key %q is already revoked", ErrInvalidArgument, id)
	}
	plaintext, prefix, hash, err := ports.GenerateAPIKey()
	if err != nil {
		return nil, fmt.Errorf("generate api key: %w", err)
	}
	newExpiry := req.ExpiresAt
	if newExpiry == nil && old.ExpiresAt != nil && old.ExpiresAt.After(time.Now()) {
		t := *old.ExpiresAt
		newExpiry = &t
	}
	createdBy := actorOr(actor)
	if subject, _, ok := actorIdentity(l.ctx); ok && strings.TrimSpace(subject) != "" {
		createdBy = subject
	} else if createdBy == "" {
		createdBy = old.CreatedBy
	}
	next := &model.InferenceAPIKey{
		ID: newGovernanceID("key"), Name: old.Name, KeyPrefix: prefix, KeyHash: hash,
		Project: old.Project, Scopes: old.Scopes, AllowedModels: old.AllowedModels,
		AllowedProjects: old.AllowedProjects, RPMLimit: old.RPMLimit, TPMLimit: old.TPMLimit,
		TokenBudget: old.TokenBudget, Enabled: true, ExpiresAt: newExpiry, CreatedBy: createdBy,
	}
	if err := l.svcCtx.Store.CreateInferenceAPIKey(l.ctx, next); err != nil {
		return nil, err
	}
	// 旧 Key 处置：宽限期内设置过期时间（保留既有更早的过期时间），否则立即吊销。
	if req.GraceSeconds > 0 {
		graceUntil := time.Now().Add(time.Duration(req.GraceSeconds) * time.Second)
		if old.ExpiresAt != nil && old.ExpiresAt.Before(graceUntil) {
			graceUntil = *old.ExpiresAt
		}
		if err := l.svcCtx.Store.SetInferenceAPIKeyExpiresAt(l.ctx, old.ID, &graceUntil); err != nil {
			_ = l.svcCtx.Store.RevokeInferenceAPIKey(l.ctx, next.ID)
			return nil, fmt.Errorf("rotate api key: expire old key: %w", err)
		}
	} else {
		if err := l.svcCtx.Store.RevokeInferenceAPIKey(l.ctx, old.ID); err != nil {
			_ = l.svcCtx.Store.RevokeInferenceAPIKey(l.ctx, next.ID)
			return nil, fmt.Errorf("rotate api key: revoke old key: %w", err)
		}
	}
	if l.svcCtx.Gateway != nil {
		l.svcCtx.Gateway.InvalidateAPIKeyCache()
	}
	_ = l.svcCtx.Store.CreateAuditLog(l.ctx, actorOr(actor), "rotate_inference_api_key", "inference_api_key", next.ID,
		map[string]any{"rotatedFrom": old.ID, "name": next.Name, "project": next.Project, "keyPrefix": next.KeyPrefix, "graceSeconds": req.GraceSeconds}, "")
	resp := inferenceAPIKeyToResp(next)
	resp.APIKey = plaintext
	resp.RotatedFrom = old.ID
	return resp, nil
}

// Usage 查询 Token/成本台账（非 admin 只能查询自己项目的用量，以及自己发起的 AI 助手 / Playground 流水）
func (l *InferenceLogic) Usage(modelName, project, limitStr string) ([]*types.InferenceUsageResp, error) {
	limit, _ := strconv.Atoi(limitStr)
	project = strings.TrimSpace(project)
	var items []*model.InferenceUsage
	if !isAdminRequest(l.ctx) {
		normLimit := util.NormalizeListLimit(limit)
		var projects []string
		if project != "" {
			if _, err := requireProjectAccessByName(l.ctx, l.svcCtx.Store, project); err != nil {
				return nil, err
			}
			projects = []string{project}
		} else {
			names, err := accessibleProjectNames(l.ctx, l.svcCtx.Store)
			if err != nil {
				return nil, err
			}
			projects = names
		}
		for _, p := range projects {
			page, err := l.svcCtx.Store.ListInferenceUsage(l.ctx, modelName, p, normLimit)
			if err != nil {
				return nil, err
			}
			items = append(items, page...)
		}
		// 未指定项目时，额外附带自己发起的 AI 助手 / Playground 等无项目归属流水。
		if project == "" {
			if owner := usageOwnerFromContext(l.ctx); owner != "" {
				page, err := l.svcCtx.Store.ListInferenceUsageByOwner(l.ctx, owner, modelName, normLimit)
				if err != nil {
					return nil, err
				}
				items = append(items, page...)
			}
		}
		sort.SliceStable(items, func(i, j int) bool { return items[i].CreatedAt.After(items[j].CreatedAt) })
		seen := make(map[string]struct{}, len(items))
		deduped := items[:0]
		for _, u := range items {
			key := u.RequestID
			if u.ID > 0 {
				key = strconv.FormatInt(u.ID, 10)
			}
			if _, ok := seen[key]; ok && key != "" {
				continue
			}
			seen[key] = struct{}{}
			deduped = append(deduped, u)
		}
		items = deduped
		if len(items) > normLimit {
			items = items[:normLimit]
		}
	} else {
		var page []*model.InferenceUsage
		var err error
		if project == "" {
			// 管理员默认查看全平台流水（含未绑定项目的 AI 助手调用）
			page, err = l.svcCtx.Store.ListAllInferenceUsage(l.ctx, modelName, limit)
		} else {
			page, err = l.svcCtx.Store.ListInferenceUsage(l.ctx, modelName, project, limit)
		}
		if err != nil {
			return nil, err
		}
		items = page
	}
	out := make([]*types.InferenceUsageResp, 0, len(items))
	for _, u := range items {
		out = append(out, &types.InferenceUsageResp{
			ID: u.ID, RequestID: u.RequestID, Provider: u.Provider, Model: u.Model,
			ModelVersion: u.ModelVersion, ServiceID: u.ServiceID, APIKeyID: u.APIKeyID,
			Project: u.Project, Owner: u.Owner, PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens,
			CachedTokens: u.CachedTokens, InputCost: u.InputCost, OutputCost: u.OutputCost,
			TotalCost: u.TotalCost, LatencyMs: u.LatencyMs, TTFTMs: u.TTFTMs, TPOTMs: u.TPOTMs,
			Status: u.Status, Stream: u.Stream, IsCanary: u.IsCanary, FallbackFrom: u.FallbackFrom,
			Error: u.Error, Source: u.Source, CreatedAt: u.CreatedAt,
		})
	}
	return out, nil
}

// SummarizeUsage 按 model+provider 聚合成本台账（总 token / 总 cost / 请求数 / 平均延迟）。
// 非 admin 聚合自己拥有的项目 + 自己发起的 AI 助手 / Playground 流水（审计 P1-9）。
func (l *InferenceLogic) SummarizeUsage(project string) ([]*store.InferenceUsageSummary, error) {
	project = strings.TrimSpace(project)
	if isAdminRequest(l.ctx) {
		if project == "" {
			return l.svcCtx.Store.SummarizeAllInferenceUsage(l.ctx)
		}
		return l.svcCtx.Store.SummarizeInferenceUsage(l.ctx, project)
	}
	var projects []string
	if project != "" {
		if _, err := requireProjectAccessByName(l.ctx, l.svcCtx.Store, project); err != nil {
			return nil, err
		}
		projects = []string{project}
	} else {
		names, err := accessibleProjectNames(l.ctx, l.svcCtx.Store)
		if err != nil {
			return nil, err
		}
		projects = names
	}
	merged := map[string]*store.InferenceUsageSummary{}
	latencyWeighted := map[string]float64{}
	order := make([]string, 0)
	merge := func(list []*store.InferenceUsageSummary) {
		for _, s := range list {
			key := s.Model + "\x00" + s.Provider
			cur, exists := merged[key]
			if !exists {
				copyVal := *s
				cur = &copyVal
				merged[key] = cur
				order = append(order, key)
				latencyWeighted[key] = s.AvgLatencyMs * float64(s.RequestCount)
				continue
			}
			latencyWeighted[key] += s.AvgLatencyMs * float64(s.RequestCount)
			cur.RequestCount += s.RequestCount
			cur.PromptTokens += s.PromptTokens
			cur.CompletionTok += s.CompletionTok
			cur.TotalCost += s.TotalCost
		}
	}
	for _, p := range projects {
		list, err := l.svcCtx.Store.SummarizeInferenceUsage(l.ctx, p)
		if err != nil {
			return nil, err
		}
		merge(list)
	}
	if project == "" {
		if owner := usageOwnerFromContext(l.ctx); owner != "" {
			own, err := l.svcCtx.Store.SummarizeInferenceUsageByOwner(l.ctx, owner)
			if err != nil {
				return nil, err
			}
			merge(own)
		}
	}
	out := make([]*store.InferenceUsageSummary, 0, len(order))
	for _, key := range order {
		s := merged[key]
		if s.RequestCount > 0 {
			s.AvgLatencyMs = latencyWeighted[key] / float64(s.RequestCount)
		}
		out = append(out, s)
	}
	return out, nil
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
	Summary *ports.EvalSummary `json:"summary"`
	Gate    evalGateResult     `json:"gate"`
}

func evaluationToResp(e *model.InferenceEvaluation) *types.InferenceEvaluationResp {
	resp := &types.InferenceEvaluationResp{
		ID: e.ID, Model: e.Model, Status: e.Status, TotalSamples: e.TotalSamples,
		PassedSamples: e.PassedSamples, PassRate: e.PassRate, AvgScore: e.AvgScore,
		AvgLatencyMs: e.AvgLatencyMs, TotalCost: e.TotalCost, Result: e.Result,
		Error: e.Error, ProjectID: e.ProjectID, CreatedBy: e.CreatedBy,
		CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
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
	if len(req.Samples) > 500 {
		return nil, fmt.Errorf("%w: samples must be <= 500", ErrInvalidArgument)
	}
	for i, s := range req.Samples {
		if len(s.Input) > 64*1024 || len(s.Expected) > 64*1024 {
			return nil, fmt.Errorf("%w: samples[%d] input/expected exceeds 64KB", ErrInvalidArgument, i)
		}
	}
	if req.MaxTokens <= 0 {
		req.MaxTokens = 128
	}
	if req.MaxTokens > 32768 {
		return nil, fmt.Errorf("%w: maxTokens must be <= 32768", ErrInvalidArgument)
	}
	// S-03/S-05：评测绑定创建者与可选项目域，禁止把评测挂到他人项目下。
	projectID := strings.TrimSpace(req.ProjectID)
	if err := requireProjectScope(l.ctx, l.svcCtx.Store, projectID); err != nil {
		return nil, err
	}
	e := &model.InferenceEvaluation{
		ID: newGovernanceID("eval"), Model: req.Model, Status: "Running",
		TotalSamples: len(req.Samples), Result: json.RawMessage(`{}`),
		ProjectID: projectID, CreatedBy: ownershipActor(l.ctx, actor),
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

	samples := make([]ports.EvalSample, 0, len(req.Samples))
	for _, s := range req.Samples {
		samples = append(samples, ports.EvalSample{Input: s.Input, Expected: s.Expected})
	}
	maxTokens := req.MaxTokens
	temperature := req.Temperature
	passRateMin := req.PassRateMin
	avgLatencyMaxMs := req.AvgLatencyMaxMs
	evalID := e.ID
	modelName := req.Model

	go func() {
		upd := &model.InferenceEvaluation{ID: evalID, Model: modelName, TotalSamples: len(samples), Status: "Failed"}
		// 最终状态使用独立短超时上下文落库：即使评测主 ctx 已超时，也能写回 failed/succeeded。
		persist := func() {
			pctx, pcancel := context.WithTimeout(context.WithoutCancel(l.ctx), 10*time.Second)
			defer pcancel()
			if err := l.svcCtx.Store.UpdateInferenceEvaluation(pctx, upd); err != nil {
				log.Printf("evaluation %s: update failed: %v", evalID, err)
			}
		}
		defer func() {
			if r := recover(); r != nil {
				upd.Status = "Failed"
				upd.Error = fmt.Sprintf("evaluation panic: %v", r)
				upd.UpdatedAt = time.Now()
				persist()
				log.Printf("evaluation %s panic: %v", evalID, r)
			}
		}()
		// 异步评测：继承请求 ctx 的值但不继承取消信号（WithoutCancel），
		// 请求完成后 goroutine 仍可运行 10 分钟。
		ctx, cancel := context.WithTimeout(context.WithoutCancel(l.ctx), 10*time.Minute)
		defer cancel()
		ctx = util.WithUsageOwner(ctx, usageOwnerFromContext(l.ctx))
		if l.svcCtx.Gateway == nil {
			upd.Error = "gateway not enabled"
			upd.UpdatedAt = time.Now()
			persist()
			return
		}
		summary, err := l.svcCtx.Gateway.Evaluate(ctx, modelName, samples, maxTokens, temperature)
		if err != nil {
			upd.Error = err.Error()
			upd.UpdatedAt = time.Now()
			persist()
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
		persist()
	}()
	return evaluationToResp(e), nil
}

// GetEvaluation 查询评测任务状态与结果（S-03：校验归属/项目成员权限）
func (l *InferenceLogic) GetEvaluation(id string) (*types.InferenceEvaluationResp, error) {
	e, err := l.svcCtx.Store.GetInferenceEvaluation(l.ctx, id)
	if err != nil {
		return nil, err
	}
	if err := requireResourceAccess(l.ctx, l.svcCtx.Store, e.CreatedBy, e.ProjectID, "inference evaluation "+id); err != nil {
		return nil, err
	}
	return evaluationToResp(e), nil
}

// ListEvaluations 评测列表（S-03：非 admin 仅返回自己或所属项目下的评测）
func (l *InferenceLogic) ListEvaluations(modelName, limitStr string) ([]*types.InferenceEvaluationResp, error) {
	limit, _ := strconv.Atoi(limitStr)
	var (
		items []*model.InferenceEvaluation
		err   error
	)
	subject, restricted, ok := accessFilterSubject(l.ctx)
	if !ok {
		return nil, fmt.Errorf("%w: authentication required", ErrUnauthorized)
	}
	if restricted {
		items, err = l.svcCtx.Store.ListInferenceEvaluationsScoped(l.ctx, modelName, subject, limit)
	} else {
		items, err = l.svcCtx.Store.ListInferenceEvaluations(l.ctx, modelName, limit)
	}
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
	if err := requireOwnerAccess(l.ctx, svc.Submitter, "inference service "+id); err != nil {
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
	// 若 CRD 失败，PG 已更新但 CRD 旧，由 worker inference dispatch 循环按 PG spec 自动收敛；
	// 若 PG 先行且失败，CRD 未被触碰，状态一致。
	if err := l.svcCtx.Store.UpdateInferenceServiceSpec(l.ctx, svc); err != nil {
		return nil, err
	}
	if l.svcCtx.K8s != nil && svc.CRDName != "" {
		if err := l.svcCtx.K8s.UpdateInferenceServiceCRDSpec(l.ctx, l.svcCtx.Config.K8s.Namespace, svc.CRDName, mapping.InferenceCRDSpec(svc)); err != nil {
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
	// req 可能为 nil：必须在任何字段解引用之前归一化（审计 P2）
	if req == nil {
		req = &types.DeployModelVersionReq{}
	}
	if l.svcCtx.MLflow == nil {
		return nil, 0, ErrMLflowUnavailable
	}
	if strings.TrimSpace(name) == "" || strings.TrimSpace(version) == "" {
		return nil, 0, fmt.Errorf("%w: model name and version are required", ErrInvalidArgument)
	}
	// S-04：发布前校验模型版本归属。平台内已登记版本要求调用方可见；
	// 未登记的内部版本元数据（MLflow 全局 Registry 无租户标签）仅管理员可发布，避免跨租户发布他人模型。
	if mv, err := l.svcCtx.Store.GetModelVersionByModelAndVersion(l.ctx, name, version); err == nil && mv != nil {
		if err := requireResourceAccess(l.ctx, l.svcCtx.Store, mv.CreatedBy, mv.ProjectID, "model version "+name+":"+version); err != nil {
			return nil, http.StatusForbidden, err
		}
	} else if errors.Is(err, store.ErrNotFound) {
		if _, admin, ok := actorIdentity(l.ctx); ok && !admin {
			return nil, http.StatusForbidden, fmt.Errorf("%w: model %s version %s is not registered in the platform (admin required to deploy unregistered MLflow models)", ErrForbidden, name, version)
		}
	} else if err != nil {
		return nil, 0, err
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
	if err := requireOwnerAccess(l.ctx, svc.Submitter, "inference service "+id); err != nil {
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
