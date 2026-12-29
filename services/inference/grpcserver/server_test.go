package grpcserver

import (
	"context"
	"fmt"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	inferencev1 "base/gen/inference/v1"
	"base/internal/model"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
	"base/services/internal/rpctest"
)

type notFoundInferenceStore struct{ store.Store }

func (notFoundInferenceStore) GetInferenceService(context.Context, string) (*model.InferenceService, error) {
	return nil, fmt.Errorf("inference service lookup: %w", store.ErrNotFound)
}

func TestRegisterInferenceAndGatewayServices(t *testing.T) {
	srv := grpc.NewServer()
	Register(srv, nil, nil)
	info := srv.GetServiceInfo()
	rpctest.HasService(t, info, inferencev1.InferenceService_ServiceDesc.ServiceName,
		"GetInferenceService", "ListInferenceServices", "GetInferenceLineage")
	rpctest.HasService(t, info, inferencev1.GatewayService_ServiceDesc.ServiceName, "Models", "GetGatewayStats")

	gwOnly := grpc.NewServer()
	RegisterGateway(gwOnly, nil)
	gwInfo := gwOnly.GetServiceInfo()
	if _, ok := gwInfo[inferencev1.InferenceService_ServiceDesc.ServiceName]; ok {
		t.Fatalf("RegisterGateway must not register InferenceService: %v", gwInfo)
	}
	rpctest.HasService(t, gwInfo, inferencev1.GatewayService_ServiceDesc.ServiceName, "Models", "GetGatewayStats")
}

func TestInferenceGetMapsNotFound(t *testing.T) {
	conn, _ := rpctest.Serve(t, func(s *grpc.Server) {
		Register(s, &svc.ServiceContext{Store: notFoundInferenceStore{}}, nil)
	})
	_, err := inferencev1.NewInferenceServiceClient(conn).GetInferenceService(context.Background(),
		&inferencev1.GetInferenceServiceRequest{Id: "missing"})
	if status.Code(err) != codes.NotFound {
		t.Fatalf("GetInferenceService missing id: code=%v err=%v, want NotFound", status.Code(err), err)
	}
}

func TestGatewayModelsContract(t *testing.T) {
	conn, _ := rpctest.Serve(t, func(s *grpc.Server) {
		RegisterGateway(s, &svc.ServiceContext{})
	})
	resp, err := inferencev1.NewGatewayServiceClient(conn).Models(context.Background(), &inferencev1.ModelsRequest{})
	if err != nil {
		t.Fatalf("Gateway.Models: %v", err)
	}
	if resp.GetObject() != "list" || len(resp.GetData()) != 0 {
		t.Fatalf("Gateway.Models empty catalog mismatch: %+v", resp)
	}
}

func TestInferenceServiceToProto(t *testing.T) {
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	enabled := true
	got := serviceToProto(&types.InferenceServiceResp{
		ID: "s1", Name: "demo", ModelName: "qwen", ModelVersion: "v1", Engine: "vllm", Backend: "k8s",
		Port: 8000, Replicas: 2, MaxConcurrency: 8, Phase: "Running", Submitter: "alice",
		Autoscaling: &types.InferenceAutoscalingReq{
			Enabled: &enabled, TargetLatencyMs: 500, TargetConcurrency: 4, TargetGPUCacheUsage: 0.7,
			ScaleUpCooldownSeconds: 30, ScaleDownAfterSeconds: 60,
		},
		CreatedAt: now, UpdatedAt: now.Add(time.Minute),
	})
	if got.GetId() != "s1" || got.GetModelName() != "qwen" || got.GetPort() != 8000 ||
		got.GetMaxConcurrency() != 8 || got.GetPhase() != "Running" || got.GetSubmitter() != "alice" {
		t.Fatalf("serviceToProto field mismatch: %+v", got)
	}
	as := got.GetAutoscaling()
	if as == nil || !as.GetEnabled() || as.GetTargetLatencyMs() != 500 || as.GetTargetConcurrency() != 4 {
		t.Fatalf("serviceToProto autoscaling mismatch: %+v", as)
	}
	if got.GetCreatedAt().AsTime().Unix() != now.Unix() || got.GetUpdatedAt().AsTime().Unix() != now.Add(time.Minute).Unix() {
		t.Fatalf("serviceToProto timestamp mismatch: %+v", got)
	}
	if serviceToProto(nil) != nil {
		t.Fatal("serviceToProto(nil) should be nil")
	}
}
