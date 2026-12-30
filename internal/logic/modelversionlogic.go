package logic

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"base/internal/model"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
)

// ModelVersionLogic 模型版本管理业务逻辑（自动版本/权重归档/消融实验/变量控制）
type ModelVersionLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewModelVersionLogic 创建 ModelVersionLogic
func NewModelVersionLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ModelVersionLogic {
	return &ModelVersionLogic{ctx: ctx, svcCtx: svcCtx}
}

// Create 创建模型版本：
//   - 缺省 ID 由服务端生成唯一 ID，缺省版本号按模型自动生成 vN；
//   - 本地权重自动归档并计算 SHA256；外部 URI 记录为 external；
//   - 消融组内缺省以组内首个版本为基线，未显式填写 ablationVars 时自动计算超参数差异。
func (l *ModelVersionLogic) Create(req types.CreateModelVersionReq) (*model.ModelVersion, error) {
	modelName := strings.TrimSpace(req.ModelName)
	if modelName == "" {
		return nil, fmt.Errorf("%w: modelName is required", ErrInvalidArgument)
	}
	projectID := strings.TrimSpace(req.ProjectID)
	if err := requireProjectScope(l.ctx, l.svcCtx.Store, projectID); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(req.ID)
	if id != "" {
		// 兼容旧幂等语义：相同 ID 重复提交直接返回既有记录（必须先确认调用方有权访问该记录，S-04）。
		if existing, err := l.svcCtx.Store.GetModelVersion(l.ctx, id); err == nil {
			if err := requireResourceAccess(l.ctx, l.svcCtx.Store, existing.CreatedBy, existing.ProjectID, "model version "+existing.ID); err != nil {
				return nil, err
			}
			return existing, nil
		} else if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
	} else {
		id = generateResourceID("mv")
	}
	version := strings.TrimSpace(req.Version)
	if version == "" {
		next, err := l.svcCtx.Store.NextModelVersionNumber(l.ctx, modelName)
		if err != nil {
			return nil, err
		}
		version = fmt.Sprintf("v%d", next)
	} else if existing, err := l.svcCtx.Store.GetModelVersionByModelAndVersion(l.ctx, modelName, version); err == nil && existing != nil {
		return nil, fmt.Errorf("%w: model %s version %s already exists", ErrInvalidArgument, modelName, version)
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}

	mv := &model.ModelVersion{
		ID:              id,
		ModelName:       modelName,
		Version:         version,
		TrainingJobID:   strings.TrimSpace(req.TrainingJobID),
		WeightPath:      strings.TrimSpace(req.WeightPath),
		Metrics:         req.Metrics,
		Hyperparams:     req.Hyperparams,
		AblationGroup:   strings.TrimSpace(req.AblationGroup),
		AblationVars:    req.AblationVars,
		ExperimentBatch: strings.TrimSpace(req.ExperimentBatch),
		Iteration:       req.Iteration,
		Experimenter:    strings.TrimSpace(req.Experimenter),
		Description:     req.Description,
		ProjectID:       projectID,
		CreatedBy:       ownershipActor(l.ctx, req.Experimenter),
	}

	if mv.AblationGroup != "" {
		var baseline *model.ModelVersion
		if baselineID := strings.TrimSpace(req.BaselineVersionID); baselineID != "" {
			b, err := l.svcCtx.Store.GetModelVersion(l.ctx, baselineID)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return nil, fmt.Errorf("%w: baselineVersionId %s not found", ErrInvalidArgument, baselineID)
				}
				return nil, err
			}
			// 显式基线必须对调用方可见，禁止把他人版本设为基线并借此推导其超参差异。
			if err := requireResourceAccess(l.ctx, l.svcCtx.Store, b.CreatedBy, b.ProjectID, "baseline model version "+baselineID); err != nil {
				return nil, err
			}
			baseline = b
		} else if b, err := l.svcCtx.Store.GetAblationBaseline(l.ctx, mv.AblationGroup); err == nil {
			// 自动基线仅在调用方可见时采用（跨租户组名碰撞不得泄露他人版本）。
			if allowed, accessErr := actorCanAccessResource(l.ctx, l.svcCtx.Store, b.CreatedBy, b.ProjectID); accessErr != nil {
				return nil, accessErr
			} else if allowed {
				baseline = b
			}
		} else if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		if baseline != nil && baseline.ID != mv.ID {
			mv.BaselineVersionID = baseline.ID
			if isEmptyJSONValue(mv.AblationVars) {
				mv.AblationVars = computeAblationDiff(baseline.Hyperparams, mv.Hyperparams)
			}
		}
	}

	mv.WeightArchivePath, mv.WeightSHA256, mv.ArchiveStatus, mv.WeightSize = archiveModelWeight(mv.ModelName, mv.Version, mv.WeightPath)

	if err := l.svcCtx.Store.CreateModelVersion(l.ctx, mv); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "duplicate key") {
			return nil, fmt.Errorf("%w: model %s version %s already exists", ErrInvalidArgument, modelName, version)
		}
		return nil, err
	}
	// 回读数据库记录，确保 createdAt/默认值等字段与持久化一致（含 ON CONFLICT 幂等场景）。
	return l.svcCtx.Store.GetModelVersion(l.ctx, id)
}

// Get 按 id 查模型版本（S-04：校验资源归属/项目成员权限）
func (l *ModelVersionLogic) Get(id string) (*model.ModelVersion, error) {
	mv, err := l.svcCtx.Store.GetModelVersion(l.ctx, id)
	if err != nil {
		return nil, err
	}
	if err := requireResourceAccess(l.ctx, l.svcCtx.Store, mv.CreatedBy, mv.ProjectID, "model version "+id); err != nil {
		return nil, err
	}
	return mv, nil
}

// List 分页查询模型版本列表（modelName 非空时按模型名过滤，兼容旧调用）
func (l *ModelVersionLogic) List(modelName string, limit, offset int) ([]*model.ModelVersion, error) {
	filter := model.ModelVersionFilter{ModelName: modelName, Limit: limit, Offset: offset}
	subject, restricted, ok := accessFilterSubject(l.ctx)
	if !ok {
		return nil, fmt.Errorf("%w: authentication required", ErrUnauthorized)
	}
	if restricted {
		filter.AccessSubject = subject
	}
	return l.svcCtx.Store.ListModelVersionsFiltered(l.ctx, filter)
}

// ListFiltered 按多维条件筛选模型版本（模型/消融组/批次/实验人/迭代区间/指标范围/归档状态）。
func (l *ModelVersionLogic) ListFiltered(filter model.ModelVersionFilter) ([]*model.ModelVersion, error) {
	if filter.MetricName == "" && (filter.MetricMin != nil || filter.MetricMax != nil) {
		return nil, fmt.Errorf("%w: metricName is required when metric range is set", ErrInvalidArgument)
	}
	if filter.MetricMin != nil && filter.MetricMax != nil && *filter.MetricMin > *filter.MetricMax {
		return nil, fmt.Errorf("%w: metricMin must be <= metricMax", ErrInvalidArgument)
	}
	if filter.IterationMin != nil && filter.IterationMax != nil && *filter.IterationMin > *filter.IterationMax {
		return nil, fmt.Errorf("%w: iterationMin must be <= iterationMax", ErrInvalidArgument)
	}
	// S-04：非 admin 用户只能列出自己创建或所属项目的模型版本（SQL 层过滤，非分页后内存裁剪）。
	subject, restricted, ok := accessFilterSubject(l.ctx)
	if !ok {
		return nil, fmt.Errorf("%w: authentication required", ErrUnauthorized)
	}
	if restricted {
		filter.AccessSubject = subject
	}
	return l.svcCtx.Store.ListModelVersionsFiltered(l.ctx, filter)
}

// Archive 重新归档指定版本权重（用于本地权重后补或路径修正后的刷新）。
func (l *ModelVersionLogic) Archive(id string) (*model.ModelVersion, error) {
	mv, err := l.svcCtx.Store.GetModelVersion(l.ctx, id)
	if err != nil {
		return nil, err
	}
	if err := requireResourceWrite(l.ctx, l.svcCtx.Store, mv.CreatedBy, mv.ProjectID, "model version "+id); err != nil {
		return nil, err
	}
	archivePath, sha, status, size := archiveModelWeight(mv.ModelName, mv.Version, mv.WeightPath)
	if err := l.svcCtx.Store.UpdateModelVersionArchive(l.ctx, mv.ID, archivePath, sha, status, size); err != nil {
		return nil, err
	}
	return l.svcCtx.Store.GetModelVersion(l.ctx, mv.ID)
}

// Delete 删除平台模型版本索引（不影响 MLflow 指标/注册状态）：
//   - 仍被推理服务引用时拒绝删除，避免推理服务指向不存在的版本；
//   - 归档到平台目录的本地权重随版本一起清理；外部 s3/http 权重引用不越权删除对象存储中的对象；
//   - 数据库内联动清理消融基线引用、实验数据版本引用与谱系边。
func (l *ModelVersionLogic) Delete(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("%w: id is required", ErrInvalidArgument)
	}
	mv, err := l.svcCtx.Store.GetModelVersion(l.ctx, id)
	if err != nil {
		return err
	}
	if err := requireResourceWrite(l.ctx, l.svcCtx.Store, mv.CreatedBy, mv.ProjectID, "model version "+id); err != nil {
		return err
	}
	refs, err := l.svcCtx.Store.CountInferenceServicesByModelVersion(l.ctx, mv.ID, mv.ModelName, mv.Version)
	if err != nil {
		return err
	}
	if refs > 0 {
		return fmt.Errorf("%w: 模型版本 %s %s 仍被 %d 个推理服务引用，请先切换或删除推理服务", ErrConflict, mv.ModelName, mv.Version, refs)
	}
	if mv.ArchiveStatus == "archived" && mv.WeightArchivePath != "" {
		if err := removeArchivedModelWeight(mv.WeightArchivePath); err != nil {
			return err
		}
	}
	return l.svcCtx.Store.DeleteModelVersion(l.ctx, mv.ID)
}

// ListAblationGroups 查询消融实验组摘要列表。
func (l *ModelVersionLogic) ListAblationGroups(modelName string, limit int) ([]*types.AblationGroupResp, error) {
	var (
		groups []*model.AblationGroupSummary
		err    error
	)
	subject, restricted, ok := accessFilterSubject(l.ctx)
	if !ok {
		return nil, fmt.Errorf("%w: authentication required", ErrUnauthorized)
	}
	if restricted {
		groups, err = l.svcCtx.Store.ListAblationGroupsScoped(l.ctx, modelName, subject, limit)
	} else {
		groups, err = l.svcCtx.Store.ListAblationGroups(l.ctx, modelName, limit)
	}
	if err != nil {
		return nil, err
	}
	out := make([]*types.AblationGroupResp, 0, len(groups))
	for _, g := range groups {
		out = append(out, &types.AblationGroupResp{
			Group:             g.Group,
			ModelName:         g.ModelName,
			VersionCount:      g.VersionCount,
			BaselineVersionID: g.BaselineVersionID,
			LatestCreatedAt:   g.LatestCreatedAt,
		})
	}
	return out, nil
}

// CompareAblationGroup 消融实验组对比：列出组内全部版本、相对基线的变量差异与指标变化。
func (l *ModelVersionLogic) CompareAblationGroup(group string, limit int) (*types.AblationCompareResp, error) {
	versions, err := l.svcCtx.Store.ListModelVersionsByAblationGroup(l.ctx, group, limit)
	if err != nil {
		return nil, err
	}
	// S-04：按调用方可见范围过滤，避免组名相同或历史无归属数据跨租户泄露。
	visible := make([]*model.ModelVersion, 0, len(versions))
	for _, mv := range versions {
		allowed, err := actorCanAccessResource(l.ctx, l.svcCtx.Store, mv.CreatedBy, mv.ProjectID)
		if err != nil {
			return nil, err
		}
		if allowed {
			visible = append(visible, mv)
		}
	}
	versions = visible
	resp := &types.AblationCompareResp{
		Group:       group,
		Versions:    []*types.ModelVersionResp{},
		Diffs:       []types.ModelVersionDiff{},
		Comparisons: []types.AblationVersionComparison{},
	}
	if len(versions) == 0 {
		return resp, nil
	}
	// 组内版本按创建时间升序，首个版本即基线（消融组自动基线）。
	baseline := versions[0]
	resp.BaselineID = baseline.ID
	resp.BaselineVersion = baseline.Version
	for i, mv := range versions {
		resp.Versions = append(resp.Versions, toModelVersionResp(mv))
		if i > 0 {
			// 兼容旧契约：diffs 保留相邻版本差异
			resp.Diffs = append(resp.Diffs, diffModelVersions(versions[i-1], mv)...)
		}
		comp := types.AblationVersionComparison{
			VersionID:      mv.ID,
			Version:        mv.Version,
			IsBaseline:     mv.ID == baseline.ID,
			Diffs:          []types.ModelVersionDiff{},
			MetricDeltas:   map[string]float64{},
			ChangedMetrics: []string{},
		}
		if mv.ID != baseline.ID {
			comp.Diffs = diffModelVersions(baseline, mv)
			comp.MetricDeltas, comp.ChangedMetrics = computeMetricDeltas(baseline.Metrics, mv.Metrics)
		}
		resp.Comparisons = append(resp.Comparisons, comp)
	}
	return resp, nil
}

// toModelVersionResp 转换为响应 DTO
func toModelVersionResp(mv *model.ModelVersion) *types.ModelVersionResp {
	if mv == nil {
		return nil
	}
	return &types.ModelVersionResp{
		ID:                mv.ID,
		ModelName:         mv.ModelName,
		Version:           mv.Version,
		TrainingJobID:     mv.TrainingJobID,
		WeightPath:        mv.WeightPath,
		WeightArchivePath: mv.WeightArchivePath,
		WeightSHA256:      mv.WeightSHA256,
		WeightSize:        mv.WeightSize,
		ArchiveStatus:     mv.ArchiveStatus,
		Metrics:           mv.Metrics,
		Hyperparams:       mv.Hyperparams,
		AblationGroup:     mv.AblationGroup,
		AblationVars:      mv.AblationVars,
		BaselineVersionID: mv.BaselineVersionID,
		ExperimentBatch:   mv.ExperimentBatch,
		Iteration:         mv.Iteration,
		Experimenter:      mv.Experimenter,
		Description:       mv.Description,
		ProjectID:         mv.ProjectID,
		CreatedBy:         mv.CreatedBy,
		CreatedAt:         mv.CreatedAt,
	}
}

// computeDiff 计算两个版本响应之间的超参数变量差异（兼容旧调用）。
func computeDiff(v1, v2 *types.ModelVersionResp) []types.ModelVersionDiff {
	if v1 == nil || v2 == nil {
		return []types.ModelVersionDiff{}
	}
	b1 := &model.ModelVersion{Hyperparams: v1.Hyperparams}
	b2 := &model.ModelVersion{Hyperparams: v2.Hyperparams}
	return diffModelVersions(b1, b2)
}
