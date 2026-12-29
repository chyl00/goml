package grpcserver

import (
	"context"
	"fmt"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	governancev1 "base/gen/governance/v1"
	"base/internal/model"
	"base/internal/store"
	"base/internal/svc"
	"base/services/internal/rpctest"
)

type notFoundProjectStore struct{ store.Store }

func (notFoundProjectStore) GetProject(context.Context, string) (*model.Project, error) {
	return nil, fmt.Errorf("project lookup: %w", store.ErrNotFound)
}

func TestRegisterGovernanceService(t *testing.T) {
	srv := grpc.NewServer()
	Register(srv, nil, nil)
	rpctest.HasService(t, srv.GetServiceInfo(), governancev1.GovernanceService_ServiceDesc.ServiceName,
		"GetProject", "ListProjects", "GetQuickStart")
}

func TestGovernanceGetProjectMapsNotFound(t *testing.T) {
	conn, _ := rpctest.Serve(t, func(s *grpc.Server) {
		Register(s, &svc.ServiceContext{Store: notFoundProjectStore{}}, nil)
	})
	_, err := governancev1.NewGovernanceServiceClient(conn).GetProject(context.Background(),
		&governancev1.GetProjectRequest{Id: "missing"})
	if status.Code(err) != codes.NotFound {
		t.Fatalf("GetProject missing id: code=%v err=%v, want NotFound", status.Code(err), err)
	}
}

func TestGovernanceGetQuickStartMapsAction(t *testing.T) {
	conn, _ := rpctest.Serve(t, func(s *grpc.Server) {
		Register(s, &svc.ServiceContext{}, nil)
	})
	resp, err := governancev1.NewGovernanceServiceClient(conn).GetQuickStart(context.Background(),
		&governancev1.GetQuickStartRequest{Action: "training"})
	if err != nil {
		t.Fatalf("GetQuickStart: %v", err)
	}
	if len(resp.GetSteps()) != 1 || resp.GetSteps()[0].GetAction() != "training" {
		t.Fatalf("GetQuickStart action mapping mismatch: %+v", resp.GetSteps())
	}
}

func TestProjectToProto(t *testing.T) {
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	got := projectToProto(&model.Project{
		ID: "p1", Name: "demo", Namespace: "demo-ns", Owner: "alice",
		TokenBudget: 500, TPMLimit: 20, CPURequest: 1000, GPURequest: 2, Enabled: true,
		CreatedAt: now, UpdatedAt: now.Add(time.Minute),
	})
	if got.GetId() != "p1" || got.GetName() != "demo" || got.GetNamespace() != "demo-ns" ||
		got.GetOwner() != "alice" || got.GetTokenBudgetDaily() != 500 || got.GetTpmLimit() != 20 ||
		got.GetCpuRequest() != 1000 || got.GetGpuRequest() != 2 || !got.GetEnabled() {
		t.Fatalf("projectToProto field mismatch: %+v", got)
	}
	if got.GetCreatedAt().AsTime().Unix() != now.Unix() || got.GetUpdatedAt().AsTime().Unix() != now.Add(time.Minute).Unix() {
		t.Fatalf("projectToProto timestamp mismatch: %+v", got)
	}
	if projectToProto(nil) != nil {
		t.Fatal("projectToProto(nil) should be nil")
	}
}
