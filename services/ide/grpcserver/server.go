// Package grpcserver 实现 ide-service 的 gRPC 服务端（注册到 base/gen/ide/v1）。
package grpcserver

import (
	"context"

	"google.golang.org/grpc"

	commonv1 "base/gen/common/v1"
	idev1 "base/gen/ide/v1"
	"base/internal/auth"
	"base/internal/logic"
	"base/internal/model"
	"base/internal/svc"
	"base/services/internal/rpcutil"
)

type Server struct {
	idev1.UnimplementedIdeServiceServer
	svcCtx *svc.ServiceContext
}

func New(svcCtx *svc.ServiceContext) *Server { return &Server{svcCtx: svcCtx} }

func Register(s *grpc.Server, svcCtx *svc.ServiceContext, _ *auth.Service) {
	idev1.RegisterIdeServiceServer(s, New(svcCtx))
}

func workspaceToProto(w *model.Workspace) *idev1.Workspace {
	if w == nil {
		return nil
	}
	return &idev1.Workspace{
		Id: w.ID, UserId: w.UserID, Name: w.Name, Description: w.Description,
		Config: rpcutil.Struct(w.Config), CreatedAt: rpcutil.Timestamp(w.CreatedAt), UpdatedAt: rpcutil.Timestamp(w.UpdatedAt),
	}
}

func (s *Server) GetWorkspace(ctx context.Context, req *idev1.GetWorkspaceRequest) (*idev1.Workspace, error) {
	out, err := logic.NewIDEWorkspaceLogic(ctx, s.svcCtx).Get(req.GetId())
	if err != nil {
		return nil, rpcutil.StatusError(err)
	}
	return workspaceToProto(out), nil
}

func (s *Server) ListWorkspaces(ctx context.Context, req *idev1.ListWorkspacesRequest) (*idev1.ListWorkspacesResponse, error) {
	limit, offset := 50, 0
	if req.GetPage() != nil {
		limit = int(req.GetPage().GetLimit())
		offset = int(req.GetPage().GetOffset())
	}
	userID := ""
	if claims := auth.FromContext(ctx); claims != nil && claims.Subject != "internal" {
		userID = claims.Subject
	}
	items, err := logic.NewIDEWorkspaceLogic(ctx, s.svcCtx).List(userID, limit, offset)
	if err != nil {
		return nil, rpcutil.StatusError(err)
	}
	resp := &idev1.ListWorkspacesResponse{Items: make([]*idev1.Workspace, 0, len(items)), Page: &commonv1.PageResponse{Total: int32(len(items))}}
	for _, item := range items {
		resp.Items = append(resp.Items, workspaceToProto(item))
	}
	return resp, nil
}
