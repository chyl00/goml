package logic

import (
	"context"
	"fmt"

	"base/internal/svc"
	"base/internal/types"
)

// GetClusterGPUCapacity 返回实时 GPU 总算力、可用量、命名空间配额及当前可用额度。
func GetClusterGPUCapacity(ctx context.Context, svcCtx *svc.ServiceContext) (*types.ClusterGPUCapacityResp, error) {
	ns := "default"
	if svcCtx != nil {
		if v := svcCtx.Config.Training.Namespace; v != "" {
			ns = v
		} else if v := svcCtx.Config.K8s.Namespace; v != "" {
			ns = v
		}
	}
	resp := &types.ClusterGPUCapacityResp{
		Supported:       false,
		Reason:          "kubernetes client is not configured",
		Namespace:       ns,
		MaxGPUPerWorker: 8,
	}
	if svcCtx == nil || svcCtx.K8s == nil {
		return resp, nil
	}
	cap, err := svcCtx.K8s.GPUCapacity(ctx, ns)
	if err != nil {
		return nil, fmt.Errorf("query cluster gpu capacity: %w", err)
	}
	resp.Supported = true
	resp.Namespace = cap.Namespace
	resp.TotalGPUs = cap.TotalGPUs
	resp.UsedGPUs = cap.UsedGPUs
	resp.AvailableGPUs = cap.AvailableGPUs
	resp.NamespaceQuotaGPUs = cap.NamespaceQuotaGPUs
	resp.NamespaceUsedGPUs = cap.NamespaceUsedGPUs
	resp.NamespaceAvailableGPUs = cap.NamespaceAvailableGPUs
	resp.MyRemainingGPUs = cap.MyRemainingGPUs
	resp.MaxGPUPerWorker = cap.MaxGPUPerWorker
	return resp, nil
}
