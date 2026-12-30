package logic

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"base/internal/config"
	"base/internal/gpuinventory"
	"base/internal/svc"
)

func TestGetClusterGPUCapacityWithoutKubernetes(t *testing.T) {
	svcCtx := &svc.ServiceContext{Config: config.Config{
		K8s:      config.K8sConfig{Namespace: "ml-platform"},
		Training: config.TrainingConfig{Namespace: "ml-platform"},
	}}
	resp, err := GetClusterGPUCapacity(context.Background(), svcCtx)
	if err != nil {
		t.Fatalf("GetClusterGPUCapacity error: %v", err)
	}
	if resp == nil || resp.Supported {
		t.Fatalf("expected unsupported single-node response, got %#v", resp)
	}
	if resp.Namespace != "ml-platform" || resp.MaxGPUPerWorker != 8 {
		t.Fatalf("unexpected defaults: %#v", resp)
	}
	if resp.Reason == "" || !strings.Contains(resp.Reason, "未启用 Kubernetes 集群") {
		t.Fatalf("expected friendly Chinese reason, got %q", resp.Reason)
	}
	if strings.Contains(strings.ToLower(resp.Reason), "kubernetes client is not configured") || strings.Contains(resp.Reason, "kubernetes client") {
		t.Fatalf("raw infrastructure error leaked: %q", resp.Reason)
	}
}

func reportForNode(t *testing.T, store *gpuinventory.Store, nodeID string, gpus []gpuinventory.GPU) {
	t.Helper()
	if err := store.Report(context.Background(), gpuinventory.Report{
		NodeID: nodeID, NodeName: "T640", Address: "10.105.2.60", GPUs: gpus,
	}); err != nil {
		t.Fatalf("report gpu: %v", err)
	}
}

func TestGetClusterGPUCapacityFromNodeAgent(t *testing.T) {
	store := gpuinventory.NewStore(time.Minute)
	reportForNode(t, store, "t640", []gpuinventory.GPU{
		{Index: 0, Model: "NVIDIA GeForce RTX 3090", MemoryTotalMB: 24576, MemoryUsedMB: 17749, MemoryFreeMB: 6376, Processes: []gpuinventory.Process{{PID: 1, Name: "VLLM::EngineCore", MemoryMB: 17726}}},
		{Index: 1, Model: "NVIDIA GeForce RTX 3090", MemoryTotalMB: 24576, MemoryUsedMB: 18, MemoryFreeMB: 24107},
		{Index: 2, Model: "NVIDIA GeForce RTX 3090", MemoryTotalMB: 24576, MemoryUsedMB: 18, MemoryFreeMB: 24107},
		{Index: 3, Model: "NVIDIA GeForce RTX 3090", MemoryTotalMB: 24576, MemoryUsedMB: 18, MemoryFreeMB: 24107},
	})
	svcCtx := &svc.ServiceContext{GPUInventory: store}
	resp, err := GetClusterGPUCapacity(context.Background(), svcCtx)
	if err != nil {
		t.Fatalf("GetClusterGPUCapacity error: %v", err)
	}
	if !resp.Supported || resp.Source != "node-agent" {
		t.Fatalf("unexpected source: %#v", resp)
	}
	if resp.TotalGPUs != 4 || resp.UsedGPUs != 1 || resp.AvailableGPUs != 3 || resp.MyRemainingGPUs != 3 {
		t.Fatalf("unexpected capacity: %#v", resp)
	}
	if resp.MaxGPUPerWorker != 3 || resp.NodeCount != 1 || resp.GPUModel != "NVIDIA GeForce RTX 3090" {
		t.Fatalf("unexpected metadata: %#v", resp)
	}
	if resp.Reason != "" || resp.UpdatedAt == "" {
		t.Fatalf("expected healthy capacity metadata, got reason=%q updated=%q", resp.Reason, resp.UpdatedAt)
	}
}

func TestGetClusterGPUCapacityNodeAgentNoReportsIsFailClosed(t *testing.T) {
	svcCtx := &svc.ServiceContext{GPUInventory: gpuinventory.NewStore(time.Minute)}
	resp, err := GetClusterGPUCapacity(context.Background(), svcCtx)
	if err != nil {
		t.Fatalf("GetClusterGPUCapacity error: %v", err)
	}
	if !resp.Supported || resp.Source != "node-agent" {
		t.Fatalf("expected node-agent supported response: %#v", resp)
	}
	if resp.TotalGPUs != 0 || resp.AvailableGPUs != 0 || resp.MyRemainingGPUs != 0 || resp.MaxGPUPerWorker != 0 {
		t.Fatalf("no-report capacity must be zero, got %#v", resp)
	}
	if resp.Reason == "" {
		t.Fatalf("expected a friendly stale/no-report reason")
	}
}

func TestValidateGPURequestUsesLatestCapacity(t *testing.T) {
	store := gpuinventory.NewStore(time.Minute)
	reportForNode(t, store, "t640", []gpuinventory.GPU{
		{Index: 0, Model: "RTX 3090", MemoryTotalMB: 24576, MemoryUsedMB: 17749, MemoryFreeMB: 6376},
		{Index: 1, Model: "RTX 3090", MemoryTotalMB: 24576, MemoryUsedMB: 18, MemoryFreeMB: 24107},
		{Index: 2, Model: "RTX 3090", MemoryTotalMB: 24576, MemoryUsedMB: 18, MemoryFreeMB: 24107},
		{Index: 3, Model: "RTX 3090", MemoryTotalMB: 24576, MemoryUsedMB: 18, MemoryFreeMB: 24107},
	})
	svcCtx := &svc.ServiceContext{GPUInventory: store}
	if err := ValidateGPURequest(context.Background(), svcCtx, 3); err != nil {
		t.Fatalf("3 GPUs should fit in 3 free: %v", err)
	}
	err := ValidateGPURequest(context.Background(), svcCtx, 4)
	if !errors.Is(err, ErrInvalidArgument) || !strings.Contains(err.Error(), "当前空闲 3 卡") {
		t.Fatalf("4 GPUs should be rejected with capacity detail, got %v", err)
	}

	emptyCtx := &svc.ServiceContext{GPUInventory: gpuinventory.NewStore(time.Minute)}
	if err := ValidateGPURequest(context.Background(), emptyCtx, 1); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("empty inventory must reject GPU requests fail-closed, got %v", err)
	}
}
