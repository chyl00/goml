package logic

import (
	"context"
	"fmt"
	"strings"

	"base/internal/mlflow"
	"base/internal/svc"
	"base/internal/types"
)

// ModelLogic 模型版本相关业务逻辑（版本对比等）
type ModelLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewModelLogic 创建 ModelLogic
func NewModelLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ModelLogic {
	return &ModelLogic{ctx: ctx, svcCtx: svcCtx}
}

// CompareVersions 对比两个模型版本的评测分数/延迟/token/成本
// 从 MLflow Registered Model 版本取来源 Run，聚合 Run 指标与推理台账。
func (l *ModelLogic) CompareVersions(name, v1, v2 string) (*types.ModelVersionCompareResp, error) {
	if strings.TrimSpace(name) == "" || strings.TrimSpace(v1) == "" || strings.TrimSpace(v2) == "" {
		return nil, fmt.Errorf("%w: model name and both versions are required", ErrInvalidArgument)
	}
	if l.svcCtx.MLflow == nil {
		return nil, ErrMLflowUnavailable
	}
	versions, err := l.svcCtx.MLflow.SearchModelVersions(l.ctx, fmt.Sprintf("name='%s'", strings.ReplaceAll(name, "'", "")), 100)
	if err != nil {
		return nil, err
	}
	byVersion := make(map[string]mlflow.ModelVersion, len(versions))
	for _, v := range versions {
		byVersion[v.Version] = v
	}
	item := func(version string) (*types.ModelVersionCompareItem, error) {
		mv, ok := byVersion[version]
		if !ok {
			return nil, fmt.Errorf("%w: model %s version %s not found", ErrInvalidArgument, name, version)
		}
		it := &types.ModelVersionCompareItem{Version: version, RunID: mv.RunID}
		if mv.RunID != "" {
			if run, runErr := l.svcCtx.MLflow.GetRun(l.ctx, mv.RunID); runErr == nil {
				if run.Metrics != nil {
					if s, ok := run.Metrics["avg_score"]; ok {
						it.AvgScore = s
					} else if s, ok := run.Metrics["pass_rate"]; ok {
						it.AvgScore = s
					}
					if lat, ok := run.Metrics["avg_latency_ms"]; ok {
						it.AvgLatencyMs = lat
					}
				}
			}
		}
		return it, nil
	}
	i1, err := item(v1)
	if err != nil {
		return nil, err
	}
	i2, err := item(v2)
	if err != nil {
		return nil, err
	}
	return &types.ModelVersionCompareResp{Model: name, V1: i1, V2: i2}, nil
}
