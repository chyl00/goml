package logic

import (
	"context"
	"fmt"

	"base/internal/model"
	"base/internal/svc"
	"base/internal/types"
)

// ModelVersionLogic 模型版本管理业务逻辑（消融实验/变量控制）
type ModelVersionLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewModelVersionLogic 创建 ModelVersionLogic
func NewModelVersionLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ModelVersionLogic {
	return &ModelVersionLogic{ctx: ctx, svcCtx: svcCtx}
}

// Create 创建模型版本（幂等：id 已存在则直接返回）
func (l *ModelVersionLogic) Create(req types.CreateModelVersionReq) (*model.ModelVersion, error) {
	if req.ID == "" || req.ModelName == "" || req.Version == "" {
		return nil, fmt.Errorf("id, modelName and version are required")
	}
	mv := &model.ModelVersion{
		ID:            req.ID,
		ModelName:     req.ModelName,
		Version:       req.Version,
		TrainingJobID: req.TrainingJobID,
		WeightPath:    req.WeightPath,
		Metrics:       req.Metrics,
		Hyperparams:   req.Hyperparams,
		AblationGroup: req.AblationGroup,
		AblationVars:  req.AblationVars,
		Experimenter:  req.Experimenter,
		Description:   req.Description,
	}
	if err := l.svcCtx.Store.CreateModelVersion(l.ctx, mv); err != nil {
		return nil, err
	}
	return mv, nil
}

// Get 按 id 查模型版本
func (l *ModelVersionLogic) Get(id string) (*model.ModelVersion, error) {
	return l.svcCtx.Store.GetModelVersion(l.ctx, id)
}

// List 分页查询模型版本列表（modelName 非空时按模型名过滤）
func (l *ModelVersionLogic) List(modelName string, limit, offset int) ([]*model.ModelVersion, error) {
	return l.svcCtx.Store.ListModelVersions(l.ctx, modelName, limit, offset)
}

// CompareAblationGroup 消融实验组对比：列出组内全部版本 + 变量差异矩阵
func (l *ModelVersionLogic) CompareAblationGroup(group string, limit int) (*types.AblationCompareResp, error) {
	versions, err := l.svcCtx.Store.ListModelVersionsByAblationGroup(l.ctx, group, limit)
	if err != nil {
		return nil, err
	}
	resp := &types.AblationCompareResp{Group: group}
	for _, mv := range versions {
		resp.Versions = append(resp.Versions, toModelVersionResp(mv))
	}
	// 变量差异矩阵：相邻版本对比
	if len(resp.Versions) >= 2 {
		for i := 1; i < len(resp.Versions); i++ {
			resp.Diffs = append(resp.Diffs, computeDiff(resp.Versions[i-1], resp.Versions[i])...)
		}
	}
	return resp, nil
}

// toModelVersionResp 转换为响应 DTO
func toModelVersionResp(mv *model.ModelVersion) *types.ModelVersionResp {
	return &types.ModelVersionResp{
		ID:            mv.ID,
		ModelName:     mv.ModelName,
		Version:       mv.Version,
		TrainingJobID: mv.TrainingJobID,
		WeightPath:    mv.WeightPath,
		Metrics:       mv.Metrics,
		Hyperparams:   mv.Hyperparams,
		AblationGroup: mv.AblationGroup,
		AblationVars:  mv.AblationVars,
		Experimenter:  mv.Experimenter,
		Description:   mv.Description,
		CreatedAt:     mv.CreatedAt,
	}
}

// computeDiff 计算两个版本之间的变量差异
func computeDiff(v1, v2 *types.ModelVersionResp) []types.ModelVersionDiff {
	diffs := []types.ModelVersionDiff{}
	// 比较 hyperparams 中的字段
	h1, ok1 := v1.Hyperparams.(map[string]any)
	h2, ok2 := v2.Hyperparams.(map[string]any)
	if ok1 && ok2 {
		fields := make(map[string]bool)
		for k := range h1 {
			fields[k] = true
		}
		for k := range h2 {
			fields[k] = true
		}
		for f := range fields {
			d1, _ := h1[f].(string)
			d2, _ := h2[f].(string)
			if d1 != d2 {
				diffs = append(diffs, types.ModelVersionDiff{
					Field:  f,
					Value1: h1[f],
					Value2: h2[f],
					Diff:   fmt.Sprintf("%v → %v", h1[f], h2[f]),
				})
			}
		}
	}
	return diffs
}
