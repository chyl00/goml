// Package mapping 负责领域模型与基础设施 DTO/CRD spec 之间的转换。
// 只依赖 model 与 k8s 包，不依赖 store/logic/handler，供 logic 与 worker 共同复用，
// 避免同一份领域→CRD 映射在多个调用点复制后漂移。
package mapping

import (
	"base/internal/k8s"
	"base/internal/model"
)

// InferenceCRDSpec 将推理服务领域模型转换为 InferenceService CRD 期望 spec。
func InferenceCRDSpec(s *model.InferenceService) *k8s.InferenceServiceSpec {
	if s == nil {
		return &k8s.InferenceServiceSpec{}
	}
	return &k8s.InferenceServiceSpec{
		ModelName: s.ModelName, ModelVersion: s.ModelVersion, Engine: s.Engine, Backend: s.Backend,
		Image: s.Image, Command: s.Command, Args: s.Args, Port: s.Port,
		Replicas: s.Replicas, MinReplicas: s.MinReplicas, MaxReplicas: s.MaxReplicas,
		GPUPerReplica: s.GPUPerReplica, Resources: s.Resources, Env: s.Env,
		Endpoint: s.Endpoint, ServiceType: s.ServiceType, NodePort: s.NodePort,
		HealthPath: s.HealthPath, MaxConcurrency: int32(s.MaxConcurrency),
		Autoscaling: k8s.InferenceAutoscalingSpec{
			Enabled:                s.Autoscaling.Enabled,
			TargetLatencyMs:        int32(s.Autoscaling.TargetLatencyMs),
			TargetConcurrency:      int32(s.Autoscaling.TargetConcurrency),
			TargetGPUCacheUsage:    s.Autoscaling.TargetGPUCacheUsage,
			ScaleUpCooldownSeconds: int32(s.Autoscaling.ScaleUpCooldownSeconds),
			ScaleDownAfterSeconds:  int32(s.Autoscaling.ScaleDownAfterSeconds),
		},
	}
}
