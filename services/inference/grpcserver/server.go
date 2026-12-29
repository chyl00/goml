// Package grpcserver 实现 inference-service 的 gRPC 服务端（InferenceService + GatewayService）。
package grpcserver

import (
	"context"
	"strconv"

	"google.golang.org/grpc"

	commonv1 "base/gen/common/v1"
	inferencev1 "base/gen/inference/v1"
	"base/internal/auth"
	"base/internal/logic"
	"base/internal/ports"
	"base/internal/provider"
	"base/internal/svc"
	"base/internal/types"
	"base/services/internal/rpcutil"
)

type Server struct {
	inferencev1.UnimplementedInferenceServiceServer
	svcCtx *svc.ServiceContext
}

type GatewayServer struct {
	inferencev1.UnimplementedGatewayServiceServer
	svcCtx *svc.ServiceContext
}

func New(svcCtx *svc.ServiceContext) *Server { return &Server{svcCtx: svcCtx} }

func Register(s *grpc.Server, svcCtx *svc.ServiceContext, _ *auth.Service) {
	inferencev1.RegisterInferenceServiceServer(s, New(svcCtx))
	RegisterGateway(s, svcCtx)
}

// RegisterGateway 仅注册推理网关数据面服务（gateway 角色使用）。
func RegisterGateway(s *grpc.Server, svcCtx *svc.ServiceContext) {
	inferencev1.RegisterGatewayServiceServer(s, &GatewayServer{svcCtx: svcCtx})
}

func serviceToProto(s *types.InferenceServiceResp) *inferencev1.InferenceServiceInfo {
	if s == nil {
		return nil
	}
	out := &inferencev1.InferenceServiceInfo{
		Id: s.ID, Name: s.Name, ModelName: s.ModelName, ModelVersion: s.ModelVersion,
		Engine: s.Engine, Backend: s.Backend, Image: s.Image, Command: s.Command, Args: s.Args,
		Port: s.Port, Replicas: s.Replicas, MinReplicas: s.MinReplicas, MaxReplicas: s.MaxReplicas,
		GpuPerReplica: s.GPUPerReplica, Resources: s.Resources, Env: s.Env, Endpoint: s.Endpoint,
		ServiceType: s.ServiceType, NodePort: s.NodePort, HealthPath: s.HealthPath,
		MaxConcurrency: int32(s.MaxConcurrency), CrdName: s.CRDName, Phase: s.Phase,
		ReadyReplicas: s.ReadyReplicas, CurrentReplicas: s.CurrentReplicas, Message: s.Message,
		Submitter: s.Submitter, ModelVersionRef: s.ModelVersionRef, SourceRunId: s.SourceRunID,
		PreviousModelVersion: s.PreviousModelVersion, PreviousModelVersionRef: s.PreviousModelVersionRef,
		PreviousSourceRunId: s.PreviousSourceRunID, PreviousImage: s.PreviousImage, TrainingImage: s.TrainingImage,
		CreatedAt: rpcutil.Timestamp(s.CreatedAt), UpdatedAt: rpcutil.Timestamp(s.UpdatedAt),
	}
	if s.Autoscaling != nil {
		enabled := false
		if s.Autoscaling.Enabled != nil {
			enabled = *s.Autoscaling.Enabled
		}
		out.Autoscaling = &inferencev1.AutoscalingConfig{
			Enabled: enabled, TargetLatencyMs: int32(s.Autoscaling.TargetLatencyMs),
			TargetConcurrency: int32(s.Autoscaling.TargetConcurrency), TargetGpuCacheUsage: s.Autoscaling.TargetGPUCacheUsage,
			ScaleUpCooldownSeconds: int32(s.Autoscaling.ScaleUpCooldownSeconds), ScaleDownAfterSeconds: int32(s.Autoscaling.ScaleDownAfterSeconds),
		}
	}
	return out
}

func (s *Server) GetInferenceService(ctx context.Context, req *inferencev1.GetInferenceServiceRequest) (*inferencev1.InferenceServiceInfo, error) {
	out, err := logic.NewInferenceLogic(ctx, s.svcCtx).Get(req.GetId())
	if err != nil {
		return nil, rpcutil.StatusError(err)
	}
	return serviceToProto(out), nil
}

func (s *Server) ListInferenceServices(ctx context.Context, req *inferencev1.ListInferenceServicesRequest) (*inferencev1.ListInferenceServicesResponse, error) {
	limit, offset := 50, 0
	if req.GetPage() != nil {
		limit = int(req.GetPage().GetLimit())
		offset = int(req.GetPage().GetOffset())
	}
	items, err := logic.NewInferenceLogic(ctx, s.svcCtx).List("", strconv.Itoa(limit), strconv.Itoa(offset))
	if err != nil {
		return nil, rpcutil.StatusError(err)
	}
	resp := &inferencev1.ListInferenceServicesResponse{Items: make([]*inferencev1.InferenceServiceInfo, 0, len(items)), Page: &commonv1.PageResponse{Total: int32(len(items))}}
	for _, item := range items {
		resp.Items = append(resp.Items, serviceToProto(item))
	}
	return resp, nil
}

func (s *Server) GetInferenceLineage(ctx context.Context, req *inferencev1.GetInferenceServiceRequest) (*inferencev1.InferenceLineageResponse, error) {
	out, err := logic.NewInferenceLogic(ctx, s.svcCtx).Lineage(req.GetId())
	if err != nil {
		return nil, rpcutil.StatusError(err)
	}
	if out == nil {
		return &inferencev1.InferenceLineageResponse{}, nil
	}
	return &inferencev1.InferenceLineageResponse{
		ServiceId: out.ServiceID, ModelName: out.ModelName, ModelVersion: out.ModelVersion,
		ModelVersionRef: out.ModelVersionRef, SourceRunId: out.SourceRunID,
		MlflowRun: rpcutil.Struct(out.MLflowRun), MlflowModelVersions: rpcutil.Struct(out.MLflowModelVersions),
		Warning: out.Warning,
	}, nil
}

// Models 返回 OpenAI /v1/models 兼容模型目录（alias + providers）。
func (s *GatewayServer) Models(ctx context.Context, _ *inferencev1.ModelsRequest) (*inferencev1.ModelsResponse, error) {
	resp := &inferencev1.ModelsResponse{Object: "list"}
	catalog, _ := logic.NewInferenceLogic(ctx, s.svcCtx).Models().([]provider.ModelInfo)
	for _, info := range catalog {
		owner := "platform"
		if len(info.Providers) > 0 {
			owner = info.Providers[0]
		}
		resp.Data = append(resp.Data, &inferencev1.OpenAIModel{Id: info.Alias, Object: "model", OwnedBy: owner})
	}
	return resp, nil
}

// GetGatewayStats 返回各模型的实时网关流量统计。
func (s *GatewayServer) GetGatewayStats(ctx context.Context, _ *inferencev1.GetGatewayStatsRequest) (*inferencev1.GatewayStatsResponse, error) {
	resp := &inferencev1.GatewayStatsResponse{Models: map[string]*inferencev1.ModelSnapshot{}}
	stats := logic.NewInferenceLogic(ctx, s.svcCtx).Stats()
	for name, raw := range stats {
		snap, ok := raw.(ports.StatsSnapshot)
		if !ok {
			continue
		}
		resp.Models[name] = &inferencev1.ModelSnapshot{
			Model: snap.Model, Requests: snap.Requests, Errors: snap.Errors,
			ErrorRate: snap.ErrorRate, AvgLatencyMs: snap.P95LatencyMs,
			Inflight: int32(snap.Inflight), P95LatencyMs: snap.P95LatencyMs,
			LastRequestAt: rpcutil.Timestamp(snap.LastRequestAt),
		}
	}
	return resp, nil
}
