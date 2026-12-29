package grpcserver

import (
	"context"
	"fmt"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	taskv1 "base/gen/task/v1"
	"base/internal/model"
	"base/internal/store"
	"base/internal/svc"
	"base/internal/types"
	"base/services/internal/rpctest"
)

type notFoundTaskStore struct{ store.Store }

func (notFoundTaskStore) Get(context.Context, string) (*model.Task, error) {
	return nil, fmt.Errorf("task lookup: %w", store.ErrNotFound)
}

func TestRegisterTaskService(t *testing.T) {
	srv := grpc.NewServer()
	Register(srv, nil, nil)
	rpctest.HasService(t, srv.GetServiceInfo(), taskv1.TaskService_ServiceDesc.ServiceName,
		"GetTask", "ListTasks", "CancelTask", "GetTaskStats", "ListClusters", "CreateCluster", "DeleteCluster")
}

func TestTaskGetMapsNotFound(t *testing.T) {
	conn, _ := rpctest.Serve(t, func(s *grpc.Server) {
		Register(s, &svc.ServiceContext{Store: notFoundTaskStore{}}, nil)
	})
	_, err := taskv1.NewTaskServiceClient(conn).GetTask(context.Background(), &taskv1.GetTaskRequest{Id: "missing"})
	if status.Code(err) != codes.NotFound {
		t.Fatalf("GetTask missing id: code=%v err=%v, want NotFound", status.Code(err), err)
	}
}

func TestTaskAndClusterToProto(t *testing.T) {
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	task := taskToProto(&types.TaskResp{
		ID: "t1", UID: "uid1", JobName: "job1", Phase: "Running", Priority: 5,
		DependsOn: []string{"t0"}, Resources: map[string]string{"gpu": "1"},
		CancelRequested: true, Submitter: "alice", CreatedAt: now, UpdatedAt: now.Add(time.Minute),
	})
	if task.GetId() != "t1" || task.GetUid() != "uid1" || task.GetJobName() != "job1" ||
		task.GetPriority() != 5 || !task.GetCancelRequested() || task.GetResources()["gpu"] != "1" {
		t.Fatalf("taskToProto field mismatch: %+v", task)
	}
	if task.GetCreatedAt().AsTime().Unix() != now.Unix() || task.GetUpdatedAt().AsTime().Unix() != now.Add(time.Minute).Unix() {
		t.Fatalf("taskToProto timestamp mismatch: %+v", task)
	}
	if taskToProto(nil) != nil {
		t.Fatal("taskToProto(nil) should be nil")
	}

	cluster := clusterToProto(&types.ClusterResp{
		ID: "c1", Name: "cluster", Namespace: "default", Endpoint: "https://k8s", Enabled: true,
		CreatedAt: now, UpdatedAt: now.Add(time.Minute),
	})
	if cluster.GetId() != "c1" || cluster.GetName() != "cluster" || cluster.GetNamespace() != "default" ||
		cluster.GetEndpoint() != "https://k8s" || !cluster.GetEnabled() {
		t.Fatalf("clusterToProto field mismatch: %+v", cluster)
	}
	if clusterToProto(nil) != nil {
		t.Fatal("clusterToProto(nil) should be nil")
	}
}
