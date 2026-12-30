package logic

import (
	"context"
	"testing"
	"time"

	"base/internal/gpuinventory"
	"base/internal/svc"
)

func TestGetClusterNodesIncludesPerGpuDetails(t *testing.T) {
	store := gpuinventory.NewStore(time.Minute)
	reportForNode(t, store, "t640", []gpuinventory.GPU{
		{Index: 0, UUID: "GPU-0", Model: "NVIDIA GeForce RTX 3090", MemoryTotalMB: 24576, MemoryUsedMB: 17749, MemoryFreeMB: 6376, TemperatureC: 36, PowerDrawW: 23.67, PowerLimitW: 300, Processes: []gpuinventory.Process{{PID: 1187719, Name: "VLLM::EngineCore", MemoryMB: 17726}}},
		{Index: 1, UUID: "GPU-1", Model: "NVIDIA GeForce RTX 3090", MemoryTotalMB: 24576, MemoryUsedMB: 18, MemoryFreeMB: 24107, TemperatureC: 34, PowerDrawW: 32.51, PowerLimitW: 300},
	})
	resp, err := GetClusterNodes(context.Background(), &svc.ServiceContext{GPUInventory: store})
	if err != nil {
		t.Fatalf("GetClusterNodes error: %v", err)
	}
	if !resp.Supported || resp.Source != "node-agent" {
		t.Fatalf("unexpected response header: %#v", resp)
	}
	if resp.TotalNodes != 1 || resp.OnlineNodes != 1 || resp.TotalGPUs != 2 || resp.UsedGPUs != 1 || resp.AvailableGPUs != 1 {
		t.Fatalf("unexpected summary: %#v", resp)
	}
	if len(resp.Nodes) != 1 || len(resp.Nodes[0].GPUs) != 2 {
		t.Fatalf("unexpected nodes: %#v", resp.Nodes)
	}
	node := resp.Nodes[0]
	if !node.Online || node.NodeID != "t640" || node.DriverVersion != "" || node.LastReportAt == "" {
		t.Fatalf("unexpected node metadata: %#v", node)
	}
	gpu0 := node.GPUs[0]
	if !gpu0.Occupied || len(gpu0.Processes) != 1 || gpu0.Processes[0].Name != "VLLM::EngineCore" {
		t.Fatalf("unexpected gpu0: %#v", gpu0)
	}
	if node.GPUs[1].Occupied {
		t.Fatalf("idle gpu1 should not be occupied: %#v", node.GPUs[1])
	}
}

func TestGetClusterNodesUnsupportedWithoutInventory(t *testing.T) {
	resp, err := GetClusterNodes(context.Background(), &svc.ServiceContext{})
	if err != nil {
		t.Fatalf("GetClusterNodes error: %v", err)
	}
	if resp.Supported || resp.Reason == "" || resp.Nodes == nil {
		t.Fatalf("expected unsupported response with empty nodes slice: %#v", resp)
	}
}
