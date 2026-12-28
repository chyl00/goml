// 阶段 C：Mini Inference Platform 推理服务业务逻辑
package logic

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"base/internal/mapping"
	"base/internal/model"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
	"base/internal/util"
)

// InferenceLogic 封装推理服务 CRUD / 手动扩缩容 / 网关指标与请求日志查询
type InferenceLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewInferenceLogic(ctx context.Context, svcCtx *svc.ServiceContext) *InferenceLogic {
	return &InferenceLogic{ctx: ctx, svcCtx: svcCtx}
}

// defaultInferenceHealthPath 按引擎选择默认探针路径（Triton/MLP 使用 /v2/health/ready）。
func defaultInferenceHealthPath(engine string) string {
	switch strings.ToLower(strings.TrimSpace(engine)) {
	case "triton", "mlp", "pytorch_mlp":
		return "/v2/health/ready"
	default:
		return "/health"
	}
}

func autoscalingFromReq(req *types.InferenceAutoscalingReq) model.InferenceAutoscaling {
	if req == nil {
		return model.InferenceAutoscaling{}
	}
	return model.InferenceAutoscaling{
		Enabled:                req.Enabled != nil && *req.Enabled,
		TargetLatencyMs:        req.TargetLatencyMs,
		TargetConcurrency:      req.TargetConcurrency,
		TargetGPUCacheUsage:    req.TargetGPUCacheUsage,
		ScaleUpCooldownSeconds: req.ScaleUpCooldownSeconds,
		ScaleDownAfterSeconds:  req.ScaleDownAfterSeconds,
	}
}

func autoscalingToResp(a model.InferenceAutoscaling) *types.InferenceAutoscalingReq {
	enabled := a.Enabled
	return &types.InferenceAutoscalingReq{
		Enabled:                &enabled,
		TargetLatencyMs:        a.TargetLatencyMs,
		TargetConcurrency:      a.TargetConcurrency,
		TargetGPUCacheUsage:    a.TargetGPUCacheUsage,
		ScaleUpCooldownSeconds: a.ScaleUpCooldownSeconds,
		ScaleDownAfterSeconds:  a.ScaleDownAfterSeconds,
	}
}

func inferenceToResp(s *model.InferenceService) *types.InferenceServiceResp {
	return &types.InferenceServiceResp{
		ID: s.ID, Name: s.Name, ModelName: s.ModelName, ModelVersion: s.ModelVersion,
		Engine: s.Engine, Backend: s.Backend, Image: s.Image, Command: s.Command, Args: s.Args,
		Port: s.Port, Replicas: s.Replicas, MinReplicas: s.MinReplicas, MaxReplicas: s.MaxReplicas,
		GPUPerReplica: s.GPUPerReplica, Resources: s.Resources, Env: s.Env, Endpoint: s.Endpoint,
		ServiceType: s.ServiceType, NodePort: s.NodePort, HealthPath: s.HealthPath,
		MaxConcurrency: s.MaxConcurrency, Autoscaling: autoscalingToResp(s.Autoscaling),
		CRDName: s.CRDName, Phase: s.Phase, ReadyReplicas: s.ReadyReplicas,
		CurrentReplicas: s.CurrentReplicas, Message: s.Message, Submitter: s.Submitter,
		ModelVersionRef: s.ModelVersionRef, SourceRunID: s.SourceRunID,
		PreviousModelVersion: s.PreviousModelVersion, PreviousModelVersionRef: s.PreviousModelVersionRef,
		PreviousSourceRunID: s.PreviousSourceRunID, PreviousImage: s.PreviousImage,
		TrainingImage: s.TrainingImage, CheckpointSHA256: s.CheckpointSHA256,
		CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
	}
}

// validateInferenceService 校验推理服务最终配置（Submit 与 Update 共用，P2-07）。
func (l *InferenceLogic) validateInferenceService(svc *model.InferenceService) error {
	allowPrivate := false
	if l.svcCtx != nil {
		allowPrivate = l.svcCtx.Config.Gateway.AllowPrivateEndpoints
	}
	switch svc.Backend {
	case "external":
		if strings.TrimSpace(svc.Endpoint) == "" {
			return fmt.Errorf("%w: endpoint is required for backend=external", ErrInvalidArgument)
		}
		if err := util.ValidateEndpointURL(svc.Endpoint, allowPrivate); err != nil {
			return fmt.Errorf("%w: endpoint: %v", ErrInvalidArgument, err)
		}
	case "k8s":
		if strings.TrimSpace(svc.Image) == "" {
			return fmt.Errorf("%w: image is required for backend=k8s", ErrInvalidArgument)
		}
		if svc.ServiceType != "NodePort" && svc.ServiceType != "ClusterIP" {
			return fmt.Errorf("%w: serviceType must be NodePort or ClusterIP", ErrInvalidArgument)
		}
		if svc.Replicas <= 0 || svc.Replicas > 100 || svc.MinReplicas <= 0 || svc.MaxReplicas < svc.MinReplicas || svc.MaxReplicas > 100 {
			return fmt.Errorf("%w: replicas must be in [1, 100] and minReplicas <= replicas <= maxReplicas", ErrInvalidArgument)
		}
		if svc.NodePort != 0 && (svc.NodePort < 30000 || svc.NodePort > 32767) {
			return fmt.Errorf("%w: nodePort must be in [30000, 32767]", ErrInvalidArgument)
		}
	default:
		return fmt.Errorf("%w: backend must be k8s or external", ErrInvalidArgument)
	}
	if svc.Port <= 0 || svc.Port > 65535 {
		return fmt.Errorf("%w: port must be in [1, 65535]", ErrInvalidArgument)
	}
	if svc.MaxConcurrency < 0 || svc.MaxConcurrency > 10000 {
		return fmt.Errorf("%w: maxConcurrency must be in [0, 10000]", ErrInvalidArgument)
	}
	if svc.HealthPath != "" && (!strings.HasPrefix(svc.HealthPath, "/") || strings.HasPrefix(svc.HealthPath, "//")) {
		return fmt.Errorf("%w: healthPath must start with a single '/'", ErrInvalidArgument)
	}
	return nil
}

// Submit 幂等提交推理服务（PG Pending → dispatch loop 下发 InferenceService CRD）
func (l *InferenceLogic) Submit(req *types.SubmitInferenceServiceReq) (*types.InferenceServiceResp, int, error) {
	if req.ID == "" || req.ModelName == "" {
		return nil, 422, fmt.Errorf("%w: id and modelName are required", ErrInvalidArgument)
	}
	req.Submitter = actorSubmitter(l.ctx, req.Submitter)
	existing, err := l.svcCtx.Store.GetInferenceService(l.ctx, req.ID)
	if err == nil && existing != nil {
		if !actorCanAccessOwner(l.ctx, existing.Submitter) {
			return nil, 403, fmt.Errorf("%w: inference service %s belongs to another submitter", ErrForbidden, req.ID)
		}
		return inferenceToResp(existing), 200, nil
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, 500, err
	}
	// modelName 唯一：网关按 model 字段路由
	if owner, err := l.svcCtx.Store.GetInferenceServiceByModel(l.ctx, req.ModelName); err == nil && owner.ID != req.ID {
		return nil, 409, fmt.Errorf("%w: modelName %q already served by service %s", store.ErrIllegalTransition, req.ModelName, owner.ID)
	}
	svc := &model.InferenceService{
		ID: req.ID, Name: req.Name, ModelName: req.ModelName, ModelVersion: req.ModelVersion,
		Engine: req.Engine, Backend: req.Backend, Image: req.Image, Command: req.Command, Args: req.Args,
		Port: req.Port, Replicas: req.Replicas, MinReplicas: req.MinReplicas, MaxReplicas: req.MaxReplicas,
		GPUPerReplica: req.GPUPerReplica, Resources: req.Resources, Env: req.Env,
		Endpoint: req.Endpoint, ServiceType: req.ServiceType, NodePort: req.NodePort,
		HealthPath: req.HealthPath, MaxConcurrency: req.MaxConcurrency,
		Autoscaling: autoscalingFromReq(req.Autoscaling), Submitter: req.Submitter,
		ModelVersionRef: req.ModelVersionRef, SourceRunID: req.SourceRunID,
	}
	if svc.Name == "" {
		svc.Name = svc.ID
	}
	if svc.ModelVersion == "" {
		svc.ModelVersion = "v1"
	}
	if svc.Engine == "" {
		svc.Engine = "vllm"
	}
	if svc.Backend == "" {
		svc.Backend = "k8s"
	}
	if svc.Port <= 0 {
		svc.Port = 8000
	}
	if svc.HealthPath == "" {
		svc.HealthPath = defaultInferenceHealthPath(svc.Engine)
	}
	if svc.MaxConcurrency <= 0 {
		svc.MaxConcurrency = l.svcCtx.Config.Gateway.DefaultMaxConcurrency
		if svc.MaxConcurrency <= 0 {
			svc.MaxConcurrency = 8
		}
	}
	if svc.Backend == "k8s" {
		if svc.ServiceType == "" {
			svc.ServiceType = "NodePort"
		}
	} else if svc.Backend == "external" {
		svc.ServiceType = ""
	}
	if svc.Replicas <= 0 {
		svc.Replicas = 1
	}
	if svc.Backend == "external" {
		svc.Replicas, svc.MinReplicas, svc.MaxReplicas = 1, 1, 1
	}
	if svc.MinReplicas <= 0 {
		svc.MinReplicas = svc.Replicas
	}
	if svc.MaxReplicas < svc.MinReplicas {
		svc.MaxReplicas = svc.MinReplicas
	}
	if svc.Replicas < svc.MinReplicas {
		svc.Replicas = svc.MinReplicas
	}
	if svc.Replicas > svc.MaxReplicas {
		svc.Replicas = svc.MaxReplicas
	}
	if svc.Replicas > 100 {
		return nil, 422, fmt.Errorf("%w: replicas must be <= 100", ErrInvalidArgument)
	}
	if err := l.validateInferenceService(svc); err != nil {
		return nil, 422, err
	}
	if err := l.svcCtx.Store.CreateInferenceService(l.ctx, svc); err != nil {
		return nil, 500, err
	}
	created, err := l.svcCtx.Store.GetInferenceService(l.ctx, svc.ID)
	if err != nil {
		return nil, 500, err
	}
	return inferenceToResp(created), 201, nil
}

func (l *InferenceLogic) Get(id string) (*types.InferenceServiceResp, error) {
	svc, err := l.svcCtx.Store.GetInferenceService(l.ctx, id)
	if err != nil {
		return nil, err
	}
	if err := requireOwnerAccess(l.ctx, svc.Submitter, "inference service "+id); err != nil {
		return nil, err
	}
	return inferenceToResp(svc), nil
}

func (l *InferenceLogic) List(phase, limitStr, offsetStr string) ([]*types.InferenceServiceResp, error) {
	limit, _ := strconv.Atoi(limitStr)
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset, _ := strconv.Atoi(offsetStr)
	if offset < 0 {
		offset = 0
	}
	items, err := l.svcCtx.Store.ListInferenceServices(l.ctx, phase, limit, offset)
	if err != nil {
		return nil, err
	}
	out := make([]*types.InferenceServiceResp, 0, len(items))
	for _, s := range items {
		if !actorCanAccessOwner(l.ctx, s.Submitter) {
			continue
		}
		out = append(out, inferenceToResp(s))
	}
	return out, nil
}

// Update 更新部署配置/模型版本/副本（触发 CRD spec 更新 → Controller 滚动更新）
func (l *InferenceLogic) Update(id string, req *types.UpdateInferenceServiceReq) (*types.InferenceServiceResp, error) {
	svc, err := l.svcCtx.Store.GetInferenceService(l.ctx, id)
	if err != nil {
		return nil, err
	}
	if err := requireOwnerAccess(l.ctx, svc.Submitter, "inference service "+id); err != nil {
		return nil, err
	}
	// 记录上一可用版本快照：版本/镜像/模型资产引用变化时用于一键回滚
	prevVersion, prevRef, prevRun, prevImage := svc.ModelVersion, svc.ModelVersionRef, svc.SourceRunID, svc.Image
	prevModelName := svc.ModelName
	if req.Name != "" {
		svc.Name = req.Name
	}
	if req.ModelName != "" && req.ModelName != svc.ModelName {
		if owner, err := l.svcCtx.Store.GetInferenceServiceByModel(l.ctx, req.ModelName); err == nil && owner.ID != id {
			return nil, fmt.Errorf("%w: modelName %q already served by service %s", store.ErrIllegalTransition, req.ModelName, owner.ID)
		}
		svc.ModelName = req.ModelName
	}
	if req.ModelVersion != "" {
		svc.ModelVersion = req.ModelVersion
	}
	if req.Engine != "" {
		svc.Engine = req.Engine
	}
	if req.Backend != "" {
		if req.Backend != "k8s" && req.Backend != "external" {
			return nil, fmt.Errorf("%w: backend must be k8s or external", ErrInvalidArgument)
		}
		svc.Backend = req.Backend
	}
	if req.Image != "" {
		svc.Image = req.Image
	}
	if len(req.Command) > 0 {
		svc.Command = req.Command
	}
	if len(req.Args) > 0 {
		svc.Args = req.Args
	}
	if req.Port > 0 {
		svc.Port = req.Port
	}
	if req.Replicas > 0 {
		svc.Replicas = req.Replicas
	}
	if req.MinReplicas > 0 {
		svc.MinReplicas = req.MinReplicas
	}
	if req.MaxReplicas > 0 {
		svc.MaxReplicas = req.MaxReplicas
	}
	if req.GPUPerReplica > 0 {
		svc.GPUPerReplica = req.GPUPerReplica
	}
	if req.Resources != nil {
		svc.Resources = req.Resources
	}
	if req.Env != nil {
		svc.Env = req.Env
	}
	if strings.TrimSpace(req.Endpoint) != "" {
		svc.Endpoint = strings.TrimSpace(req.Endpoint)
	}
	if req.ServiceType != "" {
		svc.ServiceType = req.ServiceType
	}
	if req.NodePort > 0 {
		svc.NodePort = req.NodePort
	}
	if req.HealthPath != "" {
		svc.HealthPath = req.HealthPath
	}
	if req.MaxConcurrency > 0 {
		svc.MaxConcurrency = req.MaxConcurrency
	}
	if req.Autoscaling != nil {
		// 逐字段合并：仅覆盖请求中非零字段，保留未提及的已有配置。
		// wholesale 替换会零掉未在请求中出现的阈值（如只发 enabled:true 时
		// TargetLatencyMs/TargetConcurrency 等被清零），导致静默配置丢失。
		a := svc.Autoscaling
		if req.Autoscaling.Enabled != nil {
			a.Enabled = *req.Autoscaling.Enabled
		}
		if req.Autoscaling.TargetLatencyMs > 0 {
			a.TargetLatencyMs = req.Autoscaling.TargetLatencyMs
		}
		if req.Autoscaling.TargetConcurrency > 0 {
			a.TargetConcurrency = req.Autoscaling.TargetConcurrency
		}
		if req.Autoscaling.TargetGPUCacheUsage > 0 {
			a.TargetGPUCacheUsage = req.Autoscaling.TargetGPUCacheUsage
		}
		if req.Autoscaling.ScaleUpCooldownSeconds > 0 {
			a.ScaleUpCooldownSeconds = req.Autoscaling.ScaleUpCooldownSeconds
		}
		if req.Autoscaling.ScaleDownAfterSeconds > 0 {
			a.ScaleDownAfterSeconds = req.Autoscaling.ScaleDownAfterSeconds
		}
		svc.Autoscaling = a
	}
	if req.ModelVersionRef != "" {
		svc.ModelVersionRef = req.ModelVersionRef
	}
	if req.SourceRunID != "" {
		svc.SourceRunID = req.SourceRunID
	}
	if svc.ModelVersion != prevVersion || svc.Image != prevImage ||
		svc.ModelVersionRef != prevRef || svc.SourceRunID != prevRun {
		svc.PreviousModelVersion = prevVersion
		svc.PreviousModelVersionRef = prevRef
		svc.PreviousSourceRunID = prevRun
		svc.PreviousImage = prevImage
	}
	if svc.Backend == "external" {
		svc.Replicas, svc.MinReplicas, svc.MaxReplicas = 1, 1, 1
	} else if svc.Backend == "k8s" {
		if svc.ServiceType == "" {
			svc.ServiceType = "NodePort"
		}
		if svc.MinReplicas <= 0 {
			svc.MinReplicas = 1
		}
		if svc.MaxReplicas <= 0 {
			svc.MaxReplicas = svc.MinReplicas
		}
		if svc.MaxReplicas < svc.MinReplicas {
			return nil, fmt.Errorf("%w: maxReplicas must be >= minReplicas", ErrInvalidArgument)
		}
		if svc.Replicas <= 0 {
			svc.Replicas = svc.MinReplicas
		}
		if svc.Replicas < svc.MinReplicas || svc.Replicas > svc.MaxReplicas {
			return nil, fmt.Errorf("%w: replicas must be between minReplicas and maxReplicas", ErrInvalidArgument)
		}
	}
	if err := l.validateInferenceService(svc); err != nil {
		return nil, err
	}
	// 先写 DB（source of truth），再同步 CRD；CRD 失败时返回错误，
	// 由 worker 的 inference dispatch 对账循环按 PG 期望 spec 自动收敛到 CRD
	// （EnsureInferenceServiceCRD），避免 CRD 已改而 DB 未改的裂脑。
	if err := l.svcCtx.Store.UpdateInferenceServiceSpec(l.ctx, svc); err != nil {
		return nil, err
	}
	if l.svcCtx.K8s != nil && svc.CRDName != "" {
		if err := l.svcCtx.K8s.UpdateInferenceServiceCRDSpec(l.ctx, l.svcCtx.Config.K8s.Namespace, svc.CRDName, mapping.InferenceCRDSpec(svc)); err != nil {
			return nil, fmt.Errorf("update inference crd: %w", err)
		}
	}
	if l.svcCtx.Gateway != nil {
		l.svcCtx.Gateway.InvalidateServiceCache(svc.ModelName)
		if prevModelName != "" && prevModelName != svc.ModelName {
			l.svcCtx.Gateway.InvalidateServiceCache(prevModelName)
		}
	}
	updated, err := l.svcCtx.Store.GetInferenceService(l.ctx, id)
	if err != nil {
		return nil, err
	}
	return inferenceToResp(updated), nil
}

// Scale 手动扩缩容（未开启自动伸缩时由 Controller 同步到 Deployment）
func (l *InferenceLogic) Scale(id string, replicas int32) (*types.InferenceServiceResp, error) {
	if replicas <= 0 {
		return nil, fmt.Errorf("%w: replicas must be > 0", ErrInvalidArgument)
	}
	svc, err := l.svcCtx.Store.GetInferenceService(l.ctx, id)
	if err != nil {
		return nil, err
	}
	if err := requireOwnerAccess(l.ctx, svc.Submitter, "inference service "+id); err != nil {
		return nil, err
	}
	if svc.Backend == "external" {
		return nil, fmt.Errorf("%w: external backend does not support manual scaling", ErrInvalidArgument)
	}
	if svc.MaxReplicas > 0 && replicas > svc.MaxReplicas {
		return nil, fmt.Errorf("%w: replicas %d exceeds maxReplicas %d", ErrInvalidArgument, replicas, svc.MaxReplicas)
	}
	if svc.MinReplicas > 0 && replicas < svc.MinReplicas {
		return nil, fmt.Errorf("%w: replicas %d below minReplicas %d", ErrInvalidArgument, replicas, svc.MinReplicas)
	}
	svc.Replicas = replicas
	// 不自动调整 min/max bounds：手动 scale 仅改当前副本数，bounds 应通过
	// PUT /inference-services/:id 显式修改。自动改 bounds 会导致扩缩容后
	// minReplicas 永久下移/maxReplicas 永久上移，无法恢复原值。
	if err := l.svcCtx.Store.UpdateInferenceServiceSpec(l.ctx, svc); err != nil {
		return nil, err
	}
	if l.svcCtx.K8s != nil && svc.CRDName != "" {
		if err := l.svcCtx.K8s.UpdateInferenceServiceCRDSpec(l.ctx, l.svcCtx.Config.K8s.Namespace, svc.CRDName, mapping.InferenceCRDSpec(svc)); err != nil {
			return nil, fmt.Errorf("scale inference crd: %w", err)
		}
	}
	if l.svcCtx.Gateway != nil {
		l.svcCtx.Gateway.InvalidateServiceCache(svc.ModelName)
	}
	updated, err := l.svcCtx.Store.GetInferenceService(l.ctx, id)
	if err != nil {
		return nil, err
	}
	return inferenceToResp(updated), nil
}

// Delete 删除推理服务（CRD + Deployment/Service + PG 行）
func (l *InferenceLogic) Delete(id string) error {
	svc, err := l.svcCtx.Store.GetInferenceService(l.ctx, id)
	if err != nil {
		return err
	}
	if err := requireOwnerAccess(l.ctx, svc.Submitter, "inference service "+id); err != nil {
		return err
	}
	if l.svcCtx.K8s != nil && svc.CRDName != "" {
		if err := l.svcCtx.K8s.DeleteInferenceServiceCRD(l.ctx, l.svcCtx.Config.K8s.Namespace, svc.CRDName); err != nil {
			return err
		}
	}
	if l.svcCtx.Gateway != nil {
		l.svcCtx.Gateway.InvalidateServiceCache(svc.ModelName)
	}
	return l.svcCtx.Store.DeleteInferenceService(l.ctx, id)
}

// Stats 返回网关流量统计快照
func (l *InferenceLogic) Stats() map[string]any {
	if l.svcCtx.Gateway == nil {
		return map[string]any{}
	}
	all := l.svcCtx.Gateway.Stats().SnapshotAll()
	out := make(map[string]any, len(all))
	for k, v := range all {
		out[k] = v
	}
	return out
}

// Requests 查询推理请求日志（非 admin 仅能查看自己拥有项目的请求，防跨项目日志泄露）。
func (l *InferenceLogic) Requests(modelName, limitStr string) ([]*types.InferenceRequestLogResp, error) {
	limit, _ := strconv.Atoi(limitStr)
	logs, err := l.svcCtx.Store.ListInferenceRequestLogs(l.ctx, modelName, limit)
	if err != nil {
		return nil, err
	}
	admin := isAdminRequest(l.ctx)
	var allowedProjects map[string]bool
	if !admin {
		names, err := accessibleProjectNames(l.ctx, l.svcCtx.Store)
		if err != nil {
			return nil, err
		}
		allowedProjects = make(map[string]bool, len(names))
		for _, name := range names {
			allowedProjects[name] = true
		}
	}
	out := make([]*types.InferenceRequestLogResp, 0, len(logs))
	for _, item := range logs {
		if !admin && !allowedProjects[item.Project] {
			continue
		}
		out = append(out, &types.InferenceRequestLogResp{
			ID: item.ID, RequestID: item.RequestID, Model: item.Model, ServiceID: item.ServiceID,
			Provider: item.Provider, ModelVersion: item.ModelVersion, APIKeyID: item.APIKeyID,
			Project: item.Project, IsCanary: item.IsCanary, Status: item.Status, Stream: item.Stream,
			PromptTokens: item.PromptTokens, CompletionTokens: item.CompletionTokens,
			CachedTokens: item.CachedTokens, PromptLength: item.PromptLength, TTFTMs: item.TTFTMs, TPOTMs: item.TPOTMs,
			LatencyMs: item.LatencyMs, TotalCost: item.TotalCost, ClientIP: item.ClientIP,
			Error: item.Error, CreatedAt: item.CreatedAt,
		})
	}
	return out, nil
}
