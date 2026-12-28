package mapping

import (
	"testing"

	"base/internal/model"
)

func TestInferenceCRDSpec(t *testing.T) {
	svc := &model.InferenceService{
		ModelName: "qwen", ModelVersion: "v2", Engine: "vllm", Backend: "k8s",
		Image: "vllm:latest", Port: 8000, Replicas: 2, MinReplicas: 1, MaxReplicas: 4,
		GPUPerReplica: 1, Resources: map[string]string{"cpu": "4"}, Env: map[string]string{"A": "1"},
		Endpoint: "/v1", ServiceType: "ClusterIP", NodePort: 30080, HealthPath: "/health",
		MaxConcurrency: 32,
		Autoscaling: model.InferenceAutoscaling{
			Enabled: true, TargetLatencyMs: 500, TargetConcurrency: 8,
			TargetGPUCacheUsage: 0.8, ScaleUpCooldownSeconds: 30, ScaleDownAfterSeconds: 120,
		},
	}
	spec := InferenceCRDSpec(svc)
	if spec.ModelName != "qwen" || spec.Backend != "k8s" || spec.Replicas != 2 {
		t.Fatalf("unexpected basic fields: %+v", spec)
	}
	if spec.MaxConcurrency != 32 || !spec.Autoscaling.Enabled {
		t.Fatalf("unexpected autoscaling mapping: %+v", spec.Autoscaling)
	}
	if spec.Autoscaling.TargetLatencyMs != 500 || spec.Autoscaling.ScaleDownAfterSeconds != 120 {
		t.Fatalf("autoscaling int32 conversion mismatch: %+v", spec.Autoscaling)
	}
	if InferenceCRDSpec(nil).ModelName != "" {
		t.Fatal("nil service should map to empty spec")
	}
}
