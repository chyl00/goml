package logic

import (
	"fmt"

	"base/internal/types"
)

// constGPUHourlyPrice 默认 GPU 单价（美元/GPU·小时）；实际可按 config/计费表覆盖
const constGPUHourlyPrice = 2.0

// EstimateCost 训练成本预估：workers × gpuPerWorker × timeout × 单价
func (l *TrainingLogic) EstimateCost(req types.CostEstimateReq) (*types.CostEstimateResp, error) {
	if req.Workers <= 0 {
		return nil, fmt.Errorf("%w: workers must be > 0", ErrInvalidArgument)
	}
	if req.GPUPerWorker < 0 {
		return nil, fmt.Errorf("%w: gpuPerWorker must be >= 0", ErrInvalidArgument)
	}
	if req.TimeoutSeconds <= 0 {
		return nil, fmt.Errorf("%w: timeoutSeconds must be > 0", ErrInvalidArgument)
	}
	gpuHours := float64(req.Workers) * float64(req.GPUPerWorker) * float64(req.TimeoutSeconds) / 3600.0
	return &types.CostEstimateResp{
		GPUHours:      gpuHours,
		EstimatedCost: gpuHours * constGPUHourlyPrice,
	}, nil
}
