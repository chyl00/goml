package bootstrap

import (
	"context"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"base/internal/auth"
	"base/internal/grpcx"
	"base/internal/routing"
)

func TestAuthenticateGRPCInternalToken(t *testing.T) {
	authSvc := auth.New("test-secret", time.Hour)
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs(InternalTokenHeader, "test-secret"))
	authed, err := authenticateGRPC(ctx, authSvc, "test-secret")
	if err != nil {
		t.Fatalf("expected internal token accepted, got %v", err)
	}
	claims := auth.FromContext(authed)
	if claims == nil || !claims.Internal {
		t.Fatalf("internal token call should inject explicit internal principal, got %+v", claims)
	}

	bad := metadata.NewIncomingContext(context.Background(), metadata.Pairs(InternalTokenHeader, "wrong"))
	if _, err := authenticateGRPC(bad, authSvc, "test-secret"); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("expected Unauthenticated for wrong internal token, got %v", err)
	}
	if _, err := authenticateGRPC(context.Background(), authSvc, "test-secret"); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("expected Unauthenticated without metadata, got %v", err)
	}
}

func TestAuthenticateGRPCJWT(t *testing.T) {
	authSvc := auth.New("jwt-secret", time.Hour)
	token, err := authSvc.IssueWithVersion("alice", []string{"viewer"}, 1)
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer "+token))
	authed, err := authenticateGRPC(ctx, authSvc, "jwt-secret")
	if err != nil {
		t.Fatalf("expected bearer jwt accepted, got %v", err)
	}
	claims := auth.FromContext(authed)
	if claims == nil || claims.Subject != "alice" {
		t.Fatalf("expected claims subject alice, got %+v", claims)
	}
}

func TestGRPCUnaryAuthRBAC(t *testing.T) {
	authSvc := auth.New("jwt-secret", time.Hour)
	viewerToken, err := authSvc.IssueWithVersion("viewer1", []string{"viewer"}, 0)
	if err != nil {
		t.Fatalf("issue viewer token: %v", err)
	}
	adminToken, err := authSvc.IssueWithVersion("admin1", []string{"admin"}, 0)
	if err != nil {
		t.Fatalf("issue admin token: %v", err)
	}
	interceptor := grpcUnaryAuth(authSvc, "internal-secret")
	info := &grpc.UnaryServerInfo{FullMethod: "/task.v1.TaskService/CreateCluster"}
	okHandler := func(ctx context.Context, req any) (any, error) { return "ok", nil }

	viewerCtx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer "+viewerToken))
	if _, err := interceptor(viewerCtx, nil, info, okHandler); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("viewer direct CreateCluster: want PermissionDenied, got %v", err)
	}
	adminCtx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer "+adminToken))
	if _, err := interceptor(adminCtx, nil, info, okHandler); err != nil {
		t.Fatalf("admin CreateCluster should pass RBAC, got %v", err)
	}
	internalCtx := metadata.NewIncomingContext(context.Background(), metadata.Pairs(InternalTokenHeader, "internal-secret"))
	if _, err := interceptor(internalCtx, nil, info, okHandler); err != nil {
		t.Fatalf("internal token should bypass RBAC, got %v", err)
	}
	// 未登记 gRPC 方法默认拒绝，防止新方法绕过权限表。
	unknown := &grpc.UnaryServerInfo{FullMethod: "/task.v1.TaskService/UnregisteredMethod"}
	if _, err := interceptor(adminCtx, nil, unknown, okHandler); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("unregistered method should fail closed, got %v", err)
	}
}

func TestGRPCUnaryAuthSkipsHealthCheck(t *testing.T) {
	interceptor := grpcUnaryAuth(auth.New("secret", time.Hour), "secret")
	called := false
	_, err := interceptor(context.Background(), nil, &grpc.UnaryServerInfo{FullMethod: "/grpc.health.v1.Health/Check"},
		func(ctx context.Context, req any) (any, error) {
			called = true
			return "ok", nil
		})
	if err != nil || !called {
		t.Fatalf("health check should bypass auth, err=%v called=%v", err, called)
	}
}

func TestCheckGRPCHealth(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := grpc.NewServer()
	hs := grpcx.RegisterHealth(srv, "")
	go func() { _ = srv.Serve(lis) }()
	defer func() {
		hs.Shutdown()
		srv.Stop()
	}()

	if err := checkGRPCHealth(context.Background(), "test", lis.Addr().String()); err != nil {
		t.Fatalf("expected health check ok, got %v", err)
	}
}

func TestRegisterRoleGRPCServiceMatrix(t *testing.T) {
	cases := map[string][]string{
		routing.RoleBFF:        nil,
		routing.RoleWorker:     nil,
		routing.RoleIdentity:   {"identity.v1.IdentityService"},
		routing.RoleTask:       {"task.v1.TaskService"},
		routing.RoleTraining:   {"training.v1.TrainingService"},
		routing.RoleModelAsset: {"modelasset.v1.ModelAssetService"},
		routing.RoleInference:  {"inference.v1.InferenceService", "inference.v1.GatewayService"},
		routing.RoleIDE:        {"ide.v1.IdeService"},
		routing.RoleGovernance: {"governance.v1.GovernanceService"},
		routing.RoleGateway:    {"inference.v1.GatewayService"},
		routing.RoleAll: {
			"identity.v1.IdentityService", "task.v1.TaskService", "training.v1.TrainingService",
			"modelasset.v1.ModelAssetService", "inference.v1.InferenceService", "inference.v1.GatewayService",
			"ide.v1.IdeService", "governance.v1.GovernanceService",
		},
	}
	for role, want := range cases {
		srv := grpc.NewServer()
		registerRoleGRPC(srv, role, nil, nil)
		info := srv.GetServiceInfo()
		if len(info) != len(want) {
			t.Errorf("role %s registered %d services, want %d: %v", role, len(info), len(want), info)
		}
		for _, name := range want {
			if _, ok := info[name]; !ok {
				t.Errorf("role %s missing service %s", role, name)
			}
		}
	}
}
