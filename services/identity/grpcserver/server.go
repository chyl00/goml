// Package grpcserver 实现 identity-service 的 gRPC 服务端（注册到 base/gen/identity/v1）。
package grpcserver

import (
	"context"

	"google.golang.org/grpc"

	identityv1 "base/gen/identity/v1"
	"base/internal/auth"
	"base/internal/svc"
	"base/services/internal/rpcutil"
)

type Server struct {
	identityv1.UnimplementedIdentityServiceServer
	svcCtx  *svc.ServiceContext
	authSvc *auth.Service
}

func New(svcCtx *svc.ServiceContext, authSvc *auth.Service) *Server {
	return &Server{svcCtx: svcCtx, authSvc: authSvc}
}

func Register(s *grpc.Server, svcCtx *svc.ServiceContext, authSvc *auth.Service) {
	identityv1.RegisterIdentityServiceServer(s, New(svcCtx, authSvc))
}

// ValidateToken 内部 token 自省：校验 JWT 签名、有效期与 token_version。
func (s *Server) ValidateToken(ctx context.Context, req *identityv1.ValidateTokenRequest) (*identityv1.ValidateTokenResponse, error) {
	claims, err := s.authSvc.Authenticate(ctx, req.GetToken())
	if err != nil {
		return &identityv1.ValidateTokenResponse{Valid: false, Reason: err.Error()}, nil
	}
	user := &identityv1.User{Username: claims.Subject, Roles: claims.Roles}
	if s.svcCtx.UserStore != nil {
		if row, uerr := s.svcCtx.UserStore.GetUserByUsername(ctx, claims.Subject); uerr == nil && row != nil {
			user.Id = row.ID
			user.Username = row.Username
			user.Email = row.Email
			user.Roles = claims.Roles
			user.CreatedAt = rpcutil.TimestampString(row.CreatedAt)
		}
	}
	return &identityv1.ValidateTokenResponse{Valid: true, User: user}, nil
}
