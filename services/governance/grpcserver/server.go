// Package grpcserver 实现 governance-service 的 gRPC 服务端（注册到 base/gen/governance/v1）。
package grpcserver

import (
	"context"

	"google.golang.org/grpc"

	governancev1 "base/gen/governance/v1"
	"base/internal/auth"
	"base/internal/logic"
	"base/internal/model"
	"base/internal/svc"
	"base/services/internal/rpcutil"
)

type Server struct {
	governancev1.UnimplementedGovernanceServiceServer
	svcCtx *svc.ServiceContext
}

func New(svcCtx *svc.ServiceContext) *Server { return &Server{svcCtx: svcCtx} }

func Register(s *grpc.Server, svcCtx *svc.ServiceContext, _ *auth.Service) {
	governancev1.RegisterGovernanceServiceServer(s, New(svcCtx))
}

func projectToProto(p *model.Project) *governancev1.Project {
	if p == nil {
		return nil
	}
	return &governancev1.Project{
		Id: p.ID, Name: p.Name, Namespace: p.Namespace, Owner: p.Owner,
		TokenBudgetDaily: p.TokenBudget, TpmLimit: int32(p.TPMLimit),
		CpuRequest: p.CPURequest, GpuRequest: p.GPURequest, Enabled: p.Enabled,
		CreatedAt: rpcutil.Timestamp(p.CreatedAt), UpdatedAt: rpcutil.Timestamp(p.UpdatedAt),
	}
}

func (s *Server) GetProject(ctx context.Context, req *governancev1.GetProjectRequest) (*governancev1.Project, error) {
	out, err := logic.NewProjectLogic(ctx, s.svcCtx).Get(req.GetId())
	if err != nil {
		return nil, rpcutil.StatusError(err)
	}
	return projectToProto(out), nil
}

func (s *Server) ListProjects(ctx context.Context, req *governancev1.ListProjectsRequest) (*governancev1.ListProjectsResponse, error) {
	limit, offset := 50, 0
	if req.GetPage() != nil {
		limit = int(req.GetPage().GetLimit())
		offset = int(req.GetPage().GetOffset())
	}
	items, err := logic.NewProjectLogic(ctx, s.svcCtx).List(limit, offset)
	if err != nil {
		return nil, rpcutil.StatusError(err)
	}
	resp := &governancev1.ListProjectsResponse{Items: make([]*governancev1.Project, 0, len(items))}
	for _, item := range items {
		resp.Items = append(resp.Items, projectToProto(item))
	}
	return resp, nil
}

func (s *Server) GetQuickStart(ctx context.Context, req *governancev1.GetQuickStartRequest) (*governancev1.QuickStartResponse, error) {
	out, err := logic.NewInferenceLogic(ctx, s.svcCtx).QuickStart(req.GetAction())
	if err != nil {
		return nil, rpcutil.StatusError(err)
	}
	resp := &governancev1.QuickStartResponse{}
	if out != nil {
		for _, step := range out.Steps {
			resp.Steps = append(resp.Steps, &governancev1.QuickStartStep{
				Action: step.Action, Title: step.Title, Message: step.Message, ExampleSpec: rpcutil.Struct(step.ExampleSpec),
			})
		}
	}
	return resp, nil
}
