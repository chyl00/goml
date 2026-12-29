// Package grpcserver 实现 task-service 的 gRPC 服务端（注册到 base/gen/task/v1）。
package grpcserver

import (
	"context"
	"strconv"

	"google.golang.org/grpc"

	commonv1 "base/gen/common/v1"
	taskv1 "base/gen/task/v1"
	"base/internal/auth"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
	"base/services/internal/rpcutil"
)

type Server struct {
	taskv1.UnimplementedTaskServiceServer
	svcCtx *svc.ServiceContext
}

func New(svcCtx *svc.ServiceContext) *Server { return &Server{svcCtx: svcCtx} }

func Register(s *grpc.Server, svcCtx *svc.ServiceContext, _ *auth.Service) {
	taskv1.RegisterTaskServiceServer(s, New(svcCtx))
}

func taskToProto(t *types.TaskResp) *taskv1.Task {
	if t == nil {
		return nil
	}
	return &taskv1.Task{
		Id: t.ID, Uid: t.UID, JobName: t.JobName, QueueId: t.QueueID,
		Phase: t.Phase, Attempt: t.Attempt, Message: t.Message, Priority: int32(t.Priority),
		DependsOn: t.DependsOn, Image: t.Image, Command: t.Command,
		TimeoutSeconds: t.TimeoutSeconds, BackoffLimit: t.BackoffLimit,
		ConcurrencyGroup: t.ConcurrencyGroup, Spot: t.Spot, CallbackUrl: t.CallbackURL,
		Labels: t.Labels, GangSize: int32(t.GangSize), Resources: t.Resources,
		CancelRequested: t.CancelRequested, Submitter: t.Submitter,
		CreatedAt: rpcutil.Timestamp(t.CreatedAt), UpdatedAt: rpcutil.Timestamp(t.UpdatedAt),
	}
}

func (s *Server) GetTask(ctx context.Context, req *taskv1.GetTaskRequest) (*taskv1.Task, error) {
	out, err := logic.NewTaskLogic(ctx, s.svcCtx).GetTask(req.GetId())
	if err != nil {
		return nil, rpcutil.StatusError(err)
	}
	return taskToProto(out), nil
}

func (s *Server) ListTasks(ctx context.Context, req *taskv1.ListTasksRequest) (*taskv1.ListTasksResponse, error) {
	limit, offset := 50, 0
	if req.GetPage() != nil {
		limit = int(req.GetPage().GetLimit())
		offset = int(req.GetPage().GetOffset())
	}
	items, err := logic.NewTaskLogic(ctx, s.svcCtx).ListTasks(req.GetPhase(), strconv.Itoa(limit), strconv.Itoa(offset), "")
	if err != nil {
		return nil, rpcutil.StatusError(err)
	}
	total, err := logic.NewTaskLogic(ctx, s.svcCtx).CountTasks(req.GetPhase(), "")
	if err != nil {
		return nil, rpcutil.StatusError(err)
	}
	resp := &taskv1.ListTasksResponse{Items: make([]*taskv1.Task, 0, len(items))}
	for _, item := range items {
		resp.Items = append(resp.Items, taskToProto(item))
	}
	resp.Page = &commonv1.PageResponse{Total: int32(total), Limit: int32(limit), Offset: int32(offset)}
	return resp, nil
}

func (s *Server) CancelTask(ctx context.Context, req *taskv1.CancelTaskRequest) (*taskv1.Task, error) {
	out, err := logic.NewTaskLogic(ctx, s.svcCtx).CancelTask(req.GetId())
	if err != nil {
		return nil, rpcutil.StatusError(err)
	}
	return taskToProto(out), nil
}

func (s *Server) GetTaskStats(ctx context.Context, _ *taskv1.GetTaskStatsRequest) (*taskv1.TaskStats, error) {
	stats, err := logic.NewTaskLogic(ctx, s.svcCtx).Stats()
	if err != nil {
		return nil, rpcutil.StatusError(err)
	}
	out := &taskv1.TaskStats{ByPhase: map[string]int32{}, RunningByGroup: map[string]int32{}}
	if stats != nil {
		for k, v := range stats.ByPhase {
			out.ByPhase[k] = int32(v)
		}
		for k, v := range stats.RunningByGroup {
			out.RunningByGroup[k] = int32(v)
		}
	}
	return out, nil
}

func clusterToProto(c *types.ClusterResp) *taskv1.Cluster {
	if c == nil {
		return nil
	}
	return &taskv1.Cluster{
		Id: c.ID, Name: c.Name, Namespace: c.Namespace, Endpoint: c.Endpoint, Enabled: c.Enabled,
		CreatedAt: rpcutil.Timestamp(c.CreatedAt), UpdatedAt: rpcutil.Timestamp(c.UpdatedAt),
	}
}

func (s *Server) ListClusters(ctx context.Context, _ *taskv1.ListClustersRequest) (*taskv1.ListClustersResponse, error) {
	items, err := logic.NewTaskLogic(ctx, s.svcCtx).ListClusters()
	if err != nil {
		return nil, rpcutil.StatusError(err)
	}
	resp := &taskv1.ListClustersResponse{Items: make([]*taskv1.Cluster, 0, len(items))}
	for _, item := range items {
		resp.Items = append(resp.Items, clusterToProto(item))
	}
	return resp, nil
}

func (s *Server) CreateCluster(ctx context.Context, req *taskv1.CreateClusterRequest) (*taskv1.Cluster, error) {
	out, err := logic.NewTaskLogic(ctx, s.svcCtx).CreateCluster(&types.ClusterReq{
		ID: req.GetId(), Name: req.GetName(), Namespace: req.GetNamespace(), Endpoint: req.GetEndpoint(), Enabled: req.GetEnabled(),
	})
	if err != nil {
		return nil, rpcutil.StatusError(err)
	}
	return clusterToProto(out), nil
}

func (s *Server) DeleteCluster(ctx context.Context, req *taskv1.DeleteClusterRequest) (*commonv1.Empty, error) {
	if err := logic.NewTaskLogic(ctx, s.svcCtx).DeleteCluster(req.GetId()); err != nil {
		return nil, rpcutil.StatusError(err)
	}
	return &commonv1.Empty{}, nil
}
