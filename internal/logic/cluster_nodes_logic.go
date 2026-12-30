package logic

import (
	"context"
	"fmt"
	"time"

	"base/internal/svc"
	"base/internal/types"
)

// GetClusterNodes 返回管理员“节点与算力”页所需的节点与单卡实时状态。
func GetClusterNodes(ctx context.Context, svcCtx *svc.ServiceContext) (*types.ClusterNodesResp, error) {
	resp := &types.ClusterNodesResp{
		Supported: false,
		Reason:    "当前部署未启用节点 GPU 采集器，无法展示节点算力卡状态",
		Nodes:     []types.GPUNodeResp{},
	}
	if svcCtx == nil || svcCtx.GPUInventory == nil {
		return resp, nil
	}
	now := time.Now().UTC()
	nodes, err := gpuInventoryNodes(ctx, svcCtx, now)
	if err != nil {
		return nil, fmt.Errorf("list gpu nodes: %w", err)
	}
	resp.Supported = true
	resp.Source = "node-agent"
	resp.Reason = ""
	var latest time.Time
	total, used := 0, 0
	for _, n := range nodes {
		node := types.GPUNodeResp{
			NodeID:          n.Report.NodeID,
			NodeName:        n.Report.NodeName,
			Address:         n.Report.Address,
			DriverVersion:   n.Report.DriverVersion,
			CudaVersion:     n.Report.CudaVersion,
			Online:          n.Online,
			LastReportAt:    n.ReportedAt.Format(time.RFC3339),
			LastSeenSeconds: n.LastSeenSeconds,
			GPUs:            make([]types.GPUDeviceResp, 0, len(n.Report.GPUs)),
		}
		if n.ReportedAt.After(latest) {
			latest = n.ReportedAt
		}
		resp.TotalNodes++
		if n.Online {
			resp.OnlineNodes++
			total += len(n.Report.GPUs)
		}
		for _, g := range n.Report.GPUs {
			dev := types.GPUDeviceResp{
				Index:             g.Index,
				UUID:              g.UUID,
				Model:             g.Model,
				MemoryTotalMB:     g.MemoryTotalMB,
				MemoryUsedMB:      g.MemoryUsedMB,
				MemoryFreeMB:      g.MemoryFreeMB,
				GPUUtilPercent:    g.GPUUtilPercent,
				MemoryUtilPercent: g.MemoryUtilPercent,
				TemperatureC:      g.TemperatureC,
				PowerDrawW:        g.PowerDrawW,
				PowerLimitW:       g.PowerLimitW,
				Occupied:          g.Occupied,
			}
			if len(g.Processes) > 0 {
				dev.Processes = make([]types.GPUProcessResp, 0, len(g.Processes))
				for _, p := range g.Processes {
					dev.Processes = append(dev.Processes, types.GPUProcessResp{
						PID:      p.PID,
						Name:     p.Name,
						MemoryMB: p.MemoryMB,
					})
				}
			}
			if n.Online && g.Occupied {
				used++
			}
			node.GPUs = append(node.GPUs, dev)
		}
		resp.Nodes = append(resp.Nodes, node)
	}
	available := total - used
	if available < 0 {
		available = 0
	}
	resp.TotalGPUs = total
	resp.UsedGPUs = used
	resp.AvailableGPUs = available
	if !latest.IsZero() {
		resp.UpdatedAt = latest.Format(time.RFC3339)
	}
	switch {
	case len(nodes) == 0:
		resp.Reason = "暂无 GPU 节点上报，请确认节点 GPU 采集器已启动"
	case resp.OnlineNodes == 0:
		resp.Reason = "所有 GPU 节点上报均已超时，以下为最后快照"
	}
	return resp, nil
}
