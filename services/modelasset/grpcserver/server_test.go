package grpcserver

import (
	"context"
	"fmt"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	modelassetv1 "base/gen/modelasset/v1"
	"base/internal/mlflow"
	"base/internal/model"
	"base/internal/store"
	"base/internal/svc"
	"base/services/internal/rpctest"
)

type notFoundModelVersionStore struct{ store.Store }

func (notFoundModelVersionStore) GetModelVersion(context.Context, string) (*model.ModelVersion, error) {
	return nil, fmt.Errorf("model version lookup: %w", store.ErrNotFound)
}

func TestRegisterModelAssetService(t *testing.T) {
	srv := grpc.NewServer()
	Register(srv, nil, nil)
	rpctest.HasService(t, srv.GetServiceInfo(), modelassetv1.ModelAssetService_ServiceDesc.ServiceName,
		"GetModelVersion", "ListModelVersions", "RegisterModelFromRun", "TransitionModelStage")
}

func TestModelAssetGetVersionMapsNotFound(t *testing.T) {
	conn, _ := rpctest.Serve(t, func(s *grpc.Server) {
		Register(s, &svc.ServiceContext{Store: notFoundModelVersionStore{}}, nil)
	})
	_, err := modelassetv1.NewModelAssetServiceClient(conn).GetModelVersion(context.Background(),
		&modelassetv1.GetModelVersionRequest{Id: "missing"})
	if status.Code(err) != codes.NotFound {
		t.Fatalf("GetModelVersion missing id: code=%v err=%v, want NotFound", status.Code(err), err)
	}
}

func TestModelAssetVersionMappers(t *testing.T) {
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	local := localVersionToProto(&model.ModelVersion{
		ID: "mv1", ModelName: "qwen", Version: "v2", TrainingJobID: "tr1", WeightPath: "/w",
		Metrics: map[string]any{"acc": 0.9}, Hyperparams: map[string]any{"lr": 0.1},
		Iteration: 3, Experimenter: "alice", CreatedAt: now,
	})
	if local.GetId() != "mv1" || local.GetModelName() != "qwen" || local.GetVersion() != "v2" ||
		local.GetIteration() != 3 || local.GetCreatedAt().AsTime().Unix() != now.Unix() {
		t.Fatalf("localVersionToProto field mismatch: %+v", local)
	}
	if local.GetMetrics().GetFields()["acc"].GetNumberValue() != 0.9 {
		t.Fatalf("localVersionToProto metrics mismatch: %+v", local.GetMetrics())
	}
	if localVersionToProto(nil) != nil {
		t.Fatal("localVersionToProto(nil) should be nil")
	}

	reg := mlflowVersionToProto(&mlflow.ModelVersion{
		Name: "qwen", Version: "2", RunID: "run1", Stage: "Staging", Source: "run", Status: "READY",
	})
	if reg.GetName() != "qwen" || reg.GetVersion() != "2" || reg.GetRunId() != "run1" ||
		reg.GetStage() != "Staging" || reg.GetStatus() != "READY" {
		t.Fatalf("mlflowVersionToProto field mismatch: %+v", reg)
	}
	if mlflowVersionToProto(nil) != nil {
		t.Fatal("mlflowVersionToProto(nil) should be nil")
	}
}
