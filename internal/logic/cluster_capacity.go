package logic

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"base/internal/gpuinventory"
	"base/internal/svc"
	"base/internal/types"
)

const maxGPUPerWorker = 8

// GetClusterGPUCapacity 返回实时 GPU 总算力、已占用、空闲量、命名空间配额及当前可用额度。
// 数据来源优先级：Kubernetes 调度资源（节点 allocatable + Pod requests）> 节点 GPU 采集器快照。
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
		Reason:          "当前为单机部署，未启用 Kubernetes 集群且未配置 GPU 节点采集器；GPU 按 0-8 卡提供选择，提交时由平台校验",
		Namespace:       ns,
		MaxGPUPerWorker: maxGPUPerWorker,
	}
	if svcCtx == nil {
		return resp, nil
	}
	if svcCtx.K8s != nil {
		cap, err := svcCtx.K8s.GPUCapacity(ctx, ns)
		if err != nil {
			return nil, fmt.Errorf("query cluster gpu capacity: %w", err)
		}
		resp.Supported = true
		resp.Source = "kubernetes"
		resp.Reason = ""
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
	if svcCtx.GPUInventory != nil {
		return nodeAgentCapacity(ctx, svcCtx, ns), nil
	}
	return resp, nil
}

// nodeAgentCapacity 从宿主 GPU 采集器上报的在线节点聚合容量。
// 只有“在线”（最近 20 秒内上报）节点的卡参与统计；离线节点保留最后快照供管理员页查看，不计入可用额度。
func nodeAgentCapacity(ctx context.Context, svcCtx *svc.ServiceContext, ns string) *types.ClusterGPUCapacityResp {
	now := time.Now().UTC()
	resp := &types.ClusterGPUCapacityResp{
		Supported: true,
		Source:    "node-agent",
		Namespace: ns,
	}
	nodes, err := svcCtx.GPUInventory.Nodes(ctx, now)
	if err != nil {
		resp.Reason = "读取 GPU 节点状态失败，暂无法选择 GPU；请稍后刷新"
		return resp
	}
	modelSet := map[string]struct{}{}
	var latest time.Time
	onlineNodes, total, used := 0, 0, 0
	for _, n := range nodes {
		if n.ReportedAt.After(latest) {
			latest = n.ReportedAt
		}
		if !n.Online {
			continue
		}
		onlineNodes++
		total += len(n.Report.GPUs)
		for _, g := range n.Report.GPUs {
			if g.Occupied {
				used++
			}
			if m := strings.TrimSpace(g.Model); m != "" {
				modelSet[m] = struct{}{}
			}
		}
	}
	available := total - used
	if available < 0 {
		available = 0
	}
	resp.NodeCount = onlineNodes
	resp.TotalGPUs = total
	resp.UsedGPUs = used
	resp.AvailableGPUs = available
	resp.NamespaceAvailableGPUs = available
	resp.MyRemainingGPUs = available
	resp.MaxGPUPerWorker = available
	if resp.MaxGPUPerWorker > maxGPUPerWorker {
		resp.MaxGPUPerWorker = maxGPUPerWorker
	}
	resp.GPUModel = joinSortedKeys(modelSet, " / ")
	if !latest.IsZero() {
		resp.UpdatedAt = latest.Format(time.RFC3339)
	}
	switch {
	case len(nodes) > 0 && onlineNodes == 0:
		resp.Reason = "GPU 节点上报已超时，当前无在线节点；请检查节点 GPU 采集器"
	case onlineNodes == 0:
		resp.Reason = "暂无 GPU 节点上报，请确认节点 GPU 采集器已启动并上报"
	case available == 0 && total > 0:
		resp.Reason = "当前没有空闲 GPU，作业仅可选择 0 卡或等待释放"
	}
	return resp
}

// ValidateGPURequest 提交前按最新容量快照校验申请卡数；仅当平台具备可信容量来源（K8s 或节点采集器）时生效。
func ValidateGPURequest(ctx context.Context, svcCtx *svc.ServiceContext, requested int) error {
	if requested <= 0 {
		return nil
	}
	cap, err := GetClusterGPUCapacity(ctx, svcCtx)
	if err != nil || cap == nil || !cap.Supported {
		return nil
	}
	if requested > cap.MyRemainingGPUs {
		return fmt.Errorf("%w: GPU 算力不足：申请 %d 卡，当前空闲 %d 卡", ErrInvalidArgument, requested, cap.MyRemainingGPUs)
	}
	return nil
}

func joinSortedKeys(set map[string]struct{}, sep string) string {
	if len(set) == 0 {
		return ""
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, sep)
}

// gpuInventoryNodes 是给 cluster_nodes_logic 复用的快照读取封装。
func gpuInventoryNodes(ctx context.Context, svcCtx *svc.ServiceContext, now time.Time) ([]gpuinventory.Node, error) {
	if svcCtx == nil || svcCtx.GPUInventory == nil {
		return nil, nil
	}
	return svcCtx.GPUInventory.Nodes(ctx, now)
}
