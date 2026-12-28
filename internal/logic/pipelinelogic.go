// 阶段 B4：训练流水线业务逻辑（数据准备 → 训练 → 评估 → 注册）
package logic

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"base/internal/model"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
	"base/internal/util"
)

// PipelineLogic 封装训练流水线 API 业务方法
type PipelineLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewPipelineLogic 构造 PipelineLogic
func NewPipelineLogic(ctx context.Context, svcCtx *svc.ServiceContext) *PipelineLogic {
	return &PipelineLogic{ctx: ctx, svcCtx: svcCtx}
}

// Submit 幂等提交流水线：落 PG Pending，由后台 pipeline loop 顺序驱动四个步骤
func (l *PipelineLogic) Submit(req *types.SubmitPipelineReq) (*types.PipelineResp, int, error) {
	if req.ID == "" || req.ModelName == "" {
		return nil, 422, fmt.Errorf("%w: id and modelName are required", ErrInvalidArgument)
	}
	req.Submitter = actorSubmitter(l.ctx, req.Submitter)
	req.Image = defaultTrainingImageFor(l.svcCtx.Config, req.Image)
	req.ExperimentName = defaultTrainingExperimentName(l.svcCtx.Config, req.ExperimentName)
	if req.Config == "" {
		req.Config = "{}"
	}
	if req.MinAccuracy == 0 {
		req.MinAccuracy = 0.5
	}
	if req.MinAccuracy < 0 || req.MinAccuracy > 1 {
		return nil, 422, fmt.Errorf("%w: minAccuracy must be in [0,1]", ErrInvalidArgument)
	}
	if req.Workers <= 0 {
		req.Workers = 1
	}
	timeout, err := resolveTrainingTimeout(l.svcCtx.Config, req.TimeoutSeconds)
	if err != nil {
		return nil, 422, err
	}
	req.TimeoutSeconds = timeout
	req.BackoffLimit = resolveTrainingBackoff(l.svcCtx.Config, req.BackoffLimit)

	// 幂等：已存在返回 200
	existing, err := l.svcCtx.Store.GetPipeline(l.ctx, req.ID)
	if err == nil && existing != nil {
		if !actorCanAccessOwner(l.ctx, existing.Submitter) {
			return nil, 403, fmt.Errorf("%w: pipeline %s belongs to another submitter", ErrForbidden, req.ID)
		}
		resp, err := l.withSteps(existing)
		if err != nil {
			return nil, 500, err
		}
		return resp, 200, nil
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, 500, err
	}

	p := &model.Pipeline{
		ID: req.ID, Name: req.Name, Image: req.Image, Config: req.Config,
		ExperimentName: req.ExperimentName, ModelName: req.ModelName,
		MinAccuracy: req.MinAccuracy, Workers: req.Workers,
		TimeoutSeconds: req.TimeoutSeconds, BackoffLimit: req.BackoffLimit,
		Phase: model.PhasePending, Submitter: req.Submitter,
	}
	if err := l.svcCtx.Store.CreatePipeline(l.ctx, p); err != nil {
		return nil, 500, err
	}
	created, err := l.svcCtx.Store.GetPipeline(l.ctx, req.ID)
	if err != nil {
		return nil, 500, err
	}
	resp, err := l.withSteps(created)
	if err != nil {
		return nil, 500, err
	}
	return resp, 201, nil
}

// GetPipeline 查询流水线详情（含步骤时间线）
func (l *PipelineLogic) GetPipeline(id string) (*types.PipelineResp, error) {
	p, err := l.svcCtx.Store.GetPipeline(l.ctx, id)
	if err != nil {
		return nil, err
	}
	if err := requireOwnerAccess(l.ctx, p.Submitter, "pipeline "+id); err != nil {
		return nil, err
	}
	return l.withSteps(p)
}

// ListPipelines 分页列表（不含步骤时间线）
func (l *PipelineLogic) ListPipelines(limitStr, offsetStr string) ([]*types.PipelineResp, error) {
	limit, _ := strconv.Atoi(limitStr)
	limit = util.NormalizeListLimit(limit)
	offset, _ := strconv.Atoi(offsetStr)
	if offset < 0 {
		offset = 0
	}
	ps, err := l.svcCtx.Store.ListPipelines(l.ctx, limit, offset)
	if err != nil {
		return nil, err
	}
	visible := ps[:0]
	ids := make([]string, 0, len(ps))
	for _, p := range ps {
		if !actorCanAccessOwner(l.ctx, p.Submitter) {
			continue
		}
		visible = append(visible, p)
		ids = append(ids, p.ID)
	}
	stepsByPipeline, err := l.svcCtx.Store.ListPipelineStepsBatch(l.ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]*types.PipelineResp, 0, len(visible))
	for _, p := range visible {
		out = append(out, convertPipeline(p, stepsByPipeline[p.ID]))
	}
	return out, nil
}

// RetryPipeline 手动重试失败流水线（重置 Pending 并递增 attempt，整体重跑）
func (l *PipelineLogic) RetryPipeline(id string) (*types.PipelineResp, error) {
	p, err := l.svcCtx.Store.GetPipeline(l.ctx, id)
	if err != nil {
		return nil, err
	}
	if err := requireOwnerAccess(l.ctx, p.Submitter, "pipeline "+id); err != nil {
		return nil, err
	}
	if err := l.svcCtx.Store.RetryPipeline(l.ctx, id); err != nil {
		return nil, err
	}
	updated, err := l.svcCtx.Store.GetPipeline(l.ctx, id)
	if err != nil {
		return nil, err
	}
	return l.withSteps(updated)
}

func (l *PipelineLogic) withSteps(p *model.Pipeline) (*types.PipelineResp, error) {
	steps, err := l.svcCtx.Store.ListPipelineSteps(l.ctx, p.ID)
	if err != nil {
		return nil, err
	}
	return convertPipeline(p, steps), nil
}

func convertPipeline(p *model.Pipeline, steps []*model.PipelineStep) *types.PipelineResp {
	if p == nil {
		return nil
	}
	resp := &types.PipelineResp{
		ID: p.ID, Name: p.Name, Image: p.Image, Config: p.Config,
		ExperimentName: p.ExperimentName, ModelName: p.ModelName,
		MinAccuracy: p.MinAccuracy, Workers: p.Workers,
		TimeoutSeconds: p.TimeoutSeconds, BackoffLimit: p.BackoffLimit,
		Phase: string(p.Phase), CurrentStep: p.CurrentStep, Message: p.Message,
		DataTaskID: p.DataTaskID, TrainJobID: p.TrainJobID,
		MLflowRunID: p.MLflowRunID, ModelVersion: p.ModelVersion,
		EvalScore: p.EvalScore, Attempt: p.Attempt, Submitter: p.Submitter,
		CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
	for _, s := range steps {
		resp.Steps = append(resp.Steps, types.PipelineStepResp{
			ID: s.ID, Step: s.Step, Phase: s.Phase, Message: s.Message, CreatedAt: s.CreatedAt,
		})
	}
	return resp
}
