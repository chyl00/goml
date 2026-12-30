package logic

import (
	"context"
	"strings"
	"testing"

	"base/internal/config"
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
