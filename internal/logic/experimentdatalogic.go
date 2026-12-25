package logic

import (
	"context"
	"fmt"

	"base/internal/model"
	"base/internal/svc"
	"base/internal/types"
)

// ExperimentDataLogic 实验数据全链路关联业务逻辑
type ExperimentDataLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewExperimentDataLogic 创建 ExperimentDataLogic
func NewExperimentDataLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ExperimentDataLogic {
	return &ExperimentDataLogic{ctx: ctx, svcCtx: svcCtx}
}

// Create 创建实验数据记录（幂等：id 已存在则直接返回）
func (l *ExperimentDataLogic) Create(req types.CreateExperimentDataReq) (*model.ExperimentData, error) {
	if req.ID == "" || req.DataVersion == "" {
		return nil, fmt.Errorf("id and dataVersion are required")
	}
	ed := &model.ExperimentData{
		ID:             req.ID,
		DataVersion:    req.DataVersion,
		SourceDataset:  req.SourceDataset,
		ModelVersionID: req.ModelVersionID,
		WeightPath:     req.WeightPath,
		Hyperparams:    req.Hyperparams,
		TrainingEnv:    req.TrainingEnv,
		Experimenter:   req.Experimenter,
		Metrics:        req.Metrics,
		Description:    req.Description,
	}
	if err := l.svcCtx.Store.CreateExperimentData(l.ctx, ed); err != nil {
		return nil, err
	}
	return ed, nil
}

// Get 按 id 查实验数据
func (l *ExperimentDataLogic) Get(id string) (*model.ExperimentData, error) {
	return l.svcCtx.Store.GetExperimentData(l.ctx, id)
}

// List 分页查询实验数据列表（experimenter/modelVersionID 非空时按条件过滤）
func (l *ExperimentDataLogic) List(experimenter, modelVersionID string, limit, offset int) ([]*model.ExperimentData, error) {
	return l.svcCtx.Store.ListExperimentData(l.ctx, experimenter, modelVersionID, limit, offset)
}

// FindByModelVersion 按模型版本 ID 反向查询关联的所有实验记录
func (l *ExperimentDataLogic) FindByModelVersion(modelVersionID string, limit int) ([]*model.ExperimentData, error) {
	return l.svcCtx.Store.FindExperimentDataByModelVersion(l.ctx, modelVersionID, limit)
}

// toExperimentDataResp 转换为响应 DTO
func toExperimentDataResp(ed *model.ExperimentData) *types.ExperimentDataResp {
	return &types.ExperimentDataResp{
		ID:             ed.ID,
		DataVersion:    ed.DataVersion,
		SourceDataset:  ed.SourceDataset,
		ModelVersionID: ed.ModelVersionID,
		WeightPath:     ed.WeightPath,
		Hyperparams:    ed.Hyperparams,
		TrainingEnv:    ed.TrainingEnv,
		Experimenter:   ed.Experimenter,
		Metrics:        ed.Metrics,
		Description:    ed.Description,
		CreatedAt:      ed.CreatedAt,
	}
}
