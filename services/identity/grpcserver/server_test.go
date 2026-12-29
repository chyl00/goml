package grpcserver

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc"

	identityv1 "base/gen/identity/v1"
	"base/internal/auth"
	"base/internal/svc"
	"base/services/internal/rpctest"
)

func TestRegisterIdentityService(t *testing.T) {
	srv := grpc.NewServer()
	Register(srv, nil, auth.New("test-secret", time.Hour))
	rpctest.HasService(t, srv.GetServiceInfo(), identityv1.IdentityService_ServiceDesc.ServiceName,
		"ValidateToken", "Login", "CreateUser", "ListUsers")
}

func TestValidateTokenContract(t *testing.T) {
	authSvc := auth.New("grpc-identity-test-secret", time.Hour)
	conn, _ := rpctest.Serve(t, func(s *grpc.Server) {
		Register(s, &svc.ServiceContext{}, authSvc)
	})
	client := identityv1.NewIdentityServiceClient(conn)

	token, err := authSvc.IssueWithVersion("alice", []string{"admin"}, 0)
	if err != nil {
		t.Fatalf("issue test token: %v", err)
	}
	resp, err := client.ValidateToken(context.Background(), &identityv1.ValidateTokenRequest{Token: token})
	if err != nil {
		t.Fatalf("ValidateToken valid: %v", err)
	}
	if !resp.GetValid() || resp.GetUser().GetUsername() != "alice" || len(resp.GetUser().GetRoles()) != 1 {
		t.Fatalf("ValidateToken valid response mismatch: %+v", resp)
	}

	bad, err := client.ValidateToken(context.Background(), &identityv1.ValidateTokenRequest{Token: "not-a-token"})
	if err != nil {
		t.Fatalf("ValidateToken invalid should return response, got err=%v", err)
	}
	if bad.GetValid() || bad.GetReason() == "" {
		t.Fatalf("ValidateToken invalid response mismatch: %+v", bad)
	}
}
