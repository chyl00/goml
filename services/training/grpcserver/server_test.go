package grpcserver

import (
	"context"
	"fmt"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	trainingv1 "base/gen/training/v1"
	"base/internal/model"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
	"base/services/internal/rpctest"
)

type notFoundTrainingStore struct{ store.Store }

func (notFoundTrainingStore) GetTrainingJob(context.Context, string) (*model.TrainingJob, error) {
	return nil, fmt.Errorf("training job lookup: %w", store.ErrNotFound)
}

func TestRegisterTrainingService(t *testing.T) {
	srv := grpc.NewServer()
	Register(srv, nil, nil)
	rpctest.HasService(t, srv.GetServiceInfo(), trainingv1.TrainingService_ServiceDesc.ServiceName,
		"GetTraining", "ListTrainings", "CancelTraining", "RetryTraining")
}

func TestTrainingGetMapsNotFound(t *testing.T) {
	conn, _ := rpctest.Serve(t, func(s *grpc.Server) {
		Register(s, &svc.ServiceContext{Store: notFoundTrainingStore{}}, nil)
	})
	_, err := trainingv1.NewTrainingServiceClient(conn).GetTraining(context.Background(),
		&trainingv1.GetTrainingRequest{Id: "missing"})
	if status.Code(err) != codes.NotFound {
		t.Fatalf("GetTraining missing id: code=%v err=%v, want NotFound", status.Code(err), err)
	}
}

func TestTrainingToProto(t *testing.T) {
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	got := trainingToProto(&types.TrainingJobResp{
		ID: "tr1", Name: "train", Image: "mini-ml-trainer:latest", Workers: 2, GPUPerWorker: 1,
		Phase: "Failed", Submitter: "alice", ModelName: "qwen", ModelVersion: "v1",
		Diagnosis: &types.TrainingDiagnosis{
			LikelyCause: "OOM", Suggestion: "reduce batch size", MatchedKeywords: []string{"CUDA out of memory"},
		},
		CreatedAt: now, UpdatedAt: now.Add(time.Minute),
	})
	if got.GetId() != "tr1" || got.GetName() != "train" || got.GetWorkers() != 2 ||
		got.GetGpuPerWorker() != 1 || got.GetPhase() != "Failed" || got.GetModelName() != "qwen" {
		t.Fatalf("trainingToProto field mismatch: %+v", got)
	}
	if d := got.GetDiagnosis(); d == nil || d.GetLikelyCause() != "OOM" || len(d.GetMatchedKeywords()) != 1 {
		t.Fatalf("trainingToProto diagnosis mismatch: %+v", d)
	}
	if got.GetCreatedAt().AsTime().Unix() != now.Unix() || got.GetUpdatedAt().AsTime().Unix() != now.Add(time.Minute).Unix() {
		t.Fatalf("trainingToProto timestamp mismatch: %+v", got)
	}
	if trainingToProto(nil) != nil {
		t.Fatal("trainingToProto(nil) should be nil")
	}
}
