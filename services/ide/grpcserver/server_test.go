package grpcserver

import (
	"context"
	"fmt"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	idev1 "base/gen/ide/v1"
	"base/internal/model"
	"base/internal/store"
	"base/internal/svc"
	"base/services/internal/rpctest"
)

type notFoundWorkspaceStore struct{ store.Store }

func (notFoundWorkspaceStore) GetWorkspace(context.Context, string) (*model.Workspace, error) {
	return nil, fmt.Errorf("workspace lookup: %w", store.ErrNotFound)
}

func TestRegisterIDEService(t *testing.T) {
	srv := grpc.NewServer()
	Register(srv, nil, nil)
	rpctest.HasService(t, srv.GetServiceInfo(), idev1.IdeService_ServiceDesc.ServiceName,
		"GetWorkspace", "ListWorkspaces")
}

func TestIDEWorkspaceGetMapsNotFound(t *testing.T) {
	conn, _ := rpctest.Serve(t, func(s *grpc.Server) {
		Register(s, &svc.ServiceContext{Store: notFoundWorkspaceStore{}}, nil)
	})
	_, err := idev1.NewIdeServiceClient(conn).GetWorkspace(context.Background(),
		&idev1.GetWorkspaceRequest{Id: "missing"})
	if status.Code(err) != codes.NotFound {
		t.Fatalf("GetWorkspace missing id: code=%v err=%v, want NotFound", status.Code(err), err)
	}
}

func TestWorkspaceToProto(t *testing.T) {
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	got := workspaceToProto(&model.Workspace{
		ID: "w1", UserID: "alice", Name: "demo", Description: "desc",
		Config:    map[string]any{"image": "go:1.26", "cpu": "2"},
		CreatedAt: now, UpdatedAt: now.Add(time.Hour),
	})
	if got.GetId() != "w1" || got.GetUserId() != "alice" || got.GetName() != "demo" || got.GetDescription() != "desc" {
		t.Fatalf("workspaceToProto field mismatch: %+v", got)
	}
	if got.GetConfig().GetFields()["image"].GetStringValue() != "go:1.26" {
		t.Fatalf("workspaceToProto config mismatch: %+v", got.GetConfig())
	}
	if got.GetCreatedAt().AsTime().Unix() != now.Unix() || got.GetUpdatedAt().AsTime().Unix() != now.Add(time.Hour).Unix() {
		t.Fatalf("workspaceToProto timestamp mismatch: %+v", got)
	}
	if workspaceToProto(nil) != nil {
		t.Fatal("workspaceToProto(nil) should be nil")
	}
}
