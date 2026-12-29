package bootstrap

import (
	"context"
	"crypto/subtle"
	"fmt"
	"log"
	"net"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	modelassetv1 "base/gen/modelasset/v1"
	"base/internal/auth"
	"base/internal/config"
	"base/internal/grpcx"
	"base/internal/routing"
	"base/internal/svc"
	workpkg "base/internal/worker"
	governancegrpc "base/services/governance/grpcserver"
	idegrpc "base/services/ide/grpcserver"
	identitygrpc "base/services/identity/grpcserver"
	inferencegrpc "base/services/inference/grpcserver"
	modelassetgrpc "base/services/modelasset/grpcserver"
	taskgrpc "base/services/task/grpcserver"
	traininggrpc "base/services/training/grpcserver"
)

const (
	// InternalTokenHeader 服务间调用的共享令牌 metadata（独立 INTERNAL_RPC_TOKEN，不得复用 AUTH_SECRET）。
	InternalTokenHeader = "x-internal-token"
)

// startGRPCServer 按角色装配并启动 gRPC 监听（BFF/worker 不暴露 gRPC 业务服务）。
func startGRPCServer(ctx context.Context, role string, cfg *config.Config, svcCtx *svc.ServiceContext, authSvc *auth.Service) error {
	addr := strings.TrimSpace(cfg.GRPCAddr)
	if addr == "" || strings.EqualFold(addr, "off") || role == routing.RoleBFF || role == routing.RoleWorker {
		return nil
	}
	internalToken := cfg.InternalRPCSecret()
	srvOpts := []grpc.ServerOption{
		grpc.ChainUnaryInterceptor(
			grpcx.UnaryServerObservabilityInterceptor(),
			grpcx.RecoveryUnaryInterceptor(),
			grpcUnaryAuth(authSvc, internalToken),
		),
		grpc.ChainStreamInterceptor(
			grpcx.StreamServerObservabilityInterceptor(),
			grpcx.RecoveryStreamInterceptor(),
			grpcStreamAuth(authSvc, internalToken),
		),
	}
	serverTLS, err := grpcServerTLSConfig(cfg)
	if err != nil {
		return fmt.Errorf("grpc server tls: %w", err)
	}
	if serverTLS != nil {
		srvOpts = append(srvOpts, grpc.Creds(credentials.NewTLS(serverTLS)))
	}
	srv := grpc.NewServer(srvOpts...)
	registerRoleGRPC(srv, role, svcCtx, authSvc)
	healthSrv := grpcx.RegisterHealth(srv, "")

	lis, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	log.Printf("grpc role=%s listening on %s", role, addr)
	go func() {
		if err := srv.Serve(lis); err != nil {
			log.Printf("grpc role=%s serve stopped: %v", role, err)
		}
	}()
	go func() {
		<-ctx.Done()
		log.Printf("shutting down grpc role=%s: marking NOT_SERVING and draining in-flight RPCs ...", role)
		// 先摘掉健康状态，避免负载均衡继续把新流量路由到正在排空的实例。
		healthSrv.Shutdown()
		done := make(chan struct{})
		go func() {
			srv.GracefulStop()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			srv.Stop()
		}
	}()
	return nil
}

func registerRoleGRPC(s *grpc.Server, role string, svcCtx *svc.ServiceContext, authSvc *auth.Service) {
	switch role {
	case routing.RoleIdentity:
		identitygrpc.Register(s, svcCtx, authSvc)
	case routing.RoleTask:
		taskgrpc.Register(s, svcCtx, authSvc)
	case routing.RoleTraining:
		traininggrpc.Register(s, svcCtx, authSvc)
	case routing.RoleModelAsset:
		modelassetgrpc.Register(s, svcCtx, authSvc)
	case routing.RoleInference:
		inferencegrpc.Register(s, svcCtx, authSvc)
	case routing.RoleIDE:
		idegrpc.Register(s, svcCtx, authSvc)
	case routing.RoleGovernance:
		governancegrpc.Register(s, svcCtx, authSvc)
	case routing.RoleGateway:
		inferencegrpc.RegisterGateway(s, svcCtx)
	case routing.RoleAll:
		identitygrpc.Register(s, svcCtx, authSvc)
		taskgrpc.Register(s, svcCtx, authSvc)
		traininggrpc.Register(s, svcCtx, authSvc)
		modelassetgrpc.Register(s, svcCtx, authSvc)
		inferencegrpc.Register(s, svcCtx, authSvc) // 同时注册 InferenceService 与 GatewayService
		idegrpc.Register(s, svcCtx, authSvc)
		governancegrpc.Register(s, svcCtx, authSvc)
	}
}

func firstMD(md metadata.MD, key string) string {
	if vals := md.Get(key); len(vals) > 0 {
		return strings.TrimSpace(vals[0])
	}
	return ""
}

// authenticateGRPC 支持两类凭据：
//  1. x-internal-token=INTERNAL_RPC_TOKEN：可信服务间调用，显式注入 Internal=true 主体；
//  2. Authorization: Bearer <JWT>：外部调用方，校验签名/过期/token_version 后注入用户 claims。
func authenticateGRPC(ctx context.Context, authSvc *auth.Service, internalToken string) (context.Context, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	if tok := firstMD(md, InternalTokenHeader); tok != "" && internalToken != "" &&
		subtle.ConstantTimeCompare([]byte(tok), []byte(internalToken)) == 1 {
		return auth.WithInternal(ctx), nil
	}
	raw := firstMD(md, "authorization")
	if strings.HasPrefix(raw, "Bearer ") {
		if authSvc == nil {
			return nil, status.Error(codes.Unauthenticated, "authentication unavailable")
		}
		claims, err := authSvc.Authenticate(ctx, strings.TrimPrefix(raw, "Bearer "))
		if err != nil {
			return nil, status.Error(codes.Unauthenticated, "invalid or expired token")
		}
		return auth.WithClaims(ctx, claims), nil
	}
	return nil, status.Error(codes.Unauthenticated, "missing grpc credentials")
}

func grpcUnaryAuth(authSvc *auth.Service, internalToken string) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if strings.HasPrefix(info.FullMethod, "/grpc.health.v1.Health/") {
			return handler(ctx, req)
		}
		authed, err := authenticateGRPC(ctx, authSvc, internalToken)
		if err != nil {
			return nil, err
		}
		if err := authorizeGRPC(authed, authSvc, info.FullMethod); err != nil {
			return nil, err
		}
		return handler(authed, req)
	}
}

func grpcStreamAuth(authSvc *auth.Service, internalToken string) grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		if strings.HasPrefix(info.FullMethod, "/grpc.health.v1.Health/") {
			return handler(srv, ss)
		}
		authed, err := authenticateGRPC(ss.Context(), authSvc, internalToken)
		if err != nil {
			return err
		}
		if err := authorizeGRPC(authed, authSvc, info.FullMethod); err != nil {
			return err
		}
		return handler(srv, &authedServerStream{ServerStream: ss, ctx: authed})
	}
}

type authedServerStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s *authedServerStream) Context() context.Context { return s.ctx }

// checkGRPCHealth 用标准 grpc.health.v1 Check 探活下游服务（临时连接，供单测/诊断使用）。
func checkGRPCHealth(ctx context.Context, role, addr string) error {
	conn, err := grpcx.NewClient(grpcx.ClientConfig{
		ServiceName: role,
		Endpoints:   []string{addr},
		Insecure:    true,
		Timeout:     2 * time.Second,
		Retry:       grpcx.RetryConfig{MaxAttempts: 1},
	})
	if err != nil {
		return err
	}
	defer conn.Close()
	return checkGRPCHealthConn(ctx, conn)
}

func checkGRPCHealthConn(ctx context.Context, conn *grpc.ClientConn) error {
	callCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	resp, err := grpc_health_v1.NewHealthClient(conn).Check(callCtx, &grpc_health_v1.HealthCheckRequest{Service: ""})
	if err != nil {
		return err
	}
	if resp.GetStatus() != grpc_health_v1.HealthCheckResponse_SERVING {
		return status.Errorf(codes.Unavailable, "status=%s", resp.GetStatus())
	}
	return nil
}

// bffGRPCTargets 是 BFF /readyz 探活的下游 gRPC 地址（默认 <role>:9090，可用 *_GRPC_ADDR 覆盖）。
func bffGRPCTargets() map[string]string {
	return map[string]string{
		routing.RoleIdentity:   envOr("IDENTITY_GRPC_ADDR", "identity:9090"),
		routing.RoleTask:       envOr("TASK_GRPC_ADDR", "task:9090"),
		routing.RoleTraining:   envOr("TRAINING_GRPC_ADDR", "training:9090"),
		routing.RoleModelAsset: envOr("MODELASSET_GRPC_ADDR", "modelasset:9090"),
		routing.RoleInference:  envOr("INFERENCE_GRPC_ADDR", "inference:9090"),
		routing.RoleIDE:        envOr("IDE_GRPC_ADDR", "ide:9090"),
		routing.RoleGovernance: envOr("GOVERNANCE_GRPC_ADDR", "governance:9090"),
		routing.RoleGateway:    envOr("GATEWAY_GRPC_ADDR", "gateway:9090"),
	}
}

// modelAssetGRPCAddr 返回 worker/调用方访问 modelasset-service gRPC 的地址。
func modelAssetGRPCAddr(role string) string {
	if v := envOr("MODELASSET_GRPC_ADDR", ""); v != "" {
		return v
	}
	if role == routing.RoleAll || role == routing.RoleModelAsset {
		return "127.0.0.1:9090"
	}
	return "modelasset:9090"
}

// gatewayGRPCAddr 返回 worker/调用方访问 gateway-service gRPC 的地址。
func gatewayGRPCAddr(role string) string {
	if v := envOr("GATEWAY_GRPC_ADDR", ""); v != "" {
		return v
	}
	if role == routing.RoleAll || role == routing.RoleGateway {
		return "127.0.0.1:9090"
	}
	return "gateway:9090"
}

// newModelAssetRegistrar 构造 worker 流水线使用的 modelasset-service gRPC 客户端。
// 调用携带 x-internal-token metadata；返回 close 函数在进程退出时关闭连接。
func newModelAssetRegistrar(role string, cfg *config.Config) (workpkg.ModelRegistrar, func()) {
	addr := modelAssetGRPCAddr(role)
	clientTLS, tlsErr := grpcClientTLSConfig(cfg)
	if tlsErr != nil {
		log.Printf("modelasset grpc client tls init failed (%s): %v", addr, tlsErr)
		return nil, func() {}
	}
	conn, err := grpcx.NewClient(grpcx.ClientConfig{
		ServiceName: "modelasset-service",
		Endpoints:   []string{addr},
		Insecure:    clientTLS == nil,
		TLS:         clientTLS,
		Timeout:     10 * time.Second,
	})
	if err != nil {
		log.Printf("modelasset grpc client init failed (%s): %v (worker will fallback to direct MLflow)", addr, err)
		return nil, func() {}
	}
	client := modelassetv1.NewModelAssetServiceClient(conn)
	internalToken := cfg.InternalRPCSecret()
	registrar := func(ctx context.Context, name, runID, source, description string) (string, error) {
		callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		callCtx = metadata.AppendToOutgoingContext(callCtx, InternalTokenHeader, internalToken)
		resp, rerr := client.RegisterModelFromRun(callCtx, &modelassetv1.RegisterModelFromRunRequest{
			Name: name, RunId: runID, Source: source, Description: description,
		})
		if rerr != nil {
			return "", rerr
		}
		return resp.GetVersion(), nil
	}
	return registrar, func() { _ = conn.Close() }
}
