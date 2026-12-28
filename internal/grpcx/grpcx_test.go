package grpcx

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

type echoFunc func(ctx context.Context, req *wrapperspb.StringValue) (*wrapperspb.StringValue, error)

func (f echoFunc) Echo(ctx context.Context, req *wrapperspb.StringValue) (*wrapperspb.StringValue, error) {
	return f(ctx, req)
}

type echoService interface {
	Echo(ctx context.Context, req *wrapperspb.StringValue) (*wrapperspb.StringValue, error)
}

var echoDesc = grpc.ServiceDesc{
	ServiceName: "grpcx.test.Echo",
	HandlerType: (*echoService)(nil),
	Methods: []grpc.MethodDesc{{
		MethodName: "Echo",
		Handler: func(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
			in := new(wrapperspb.StringValue)
			if err := dec(in); err != nil {
				return nil, err
			}
			h := srv.(echoService)
			if interceptor == nil {
				return h.Echo(ctx, in)
			}
			info := &grpc.UnaryServerInfo{Server: srv, FullMethod: "/grpcx.test.Echo/Echo"}
			return interceptor(ctx, in, info, func(ctx context.Context, req any) (any, error) {
				return h.Echo(ctx, req.(*wrapperspb.StringValue))
			})
		},
	}},
}

func startEchoServer(t *testing.T, h echoFunc) (string, *atomic.Int64, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	var calls atomic.Int64
	srv := NewServer()
	srv.RegisterService(&echoDesc, echoFunc(func(ctx context.Context, req *wrapperspb.StringValue) (*wrapperspb.StringValue, error) {
		calls.Add(1)
		return h(ctx, req)
	}))
	go func() { _ = srv.Serve(ln) }()
	return ln.Addr().String(), &calls, func() {
		srv.Stop()
		_ = ln.Close()
	}
}

func dialTest(t *testing.T, cfg ClientConfig) *grpc.ClientConn {
	t.Helper()
	cfg.Insecure = true
	if cfg.Timeout == 0 {
		cfg.Timeout = time.Second
	}
	if cfg.Retry.MaxAttempts == 0 {
		cfg.Retry = RetryConfig{MaxAttempts: 3, InitialBackoff: 5 * time.Millisecond, MaxBackoff: 20 * time.Millisecond, BackoffMultiplier: 2}
	}
	conn, err := NewClient(cfg)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func invokeEcho(ctx context.Context, conn *grpc.ClientConn, msg string) (*wrapperspb.StringValue, error) {
	out := new(wrapperspb.StringValue)
	err := conn.Invoke(ctx, "/grpcx.test.Echo/Echo", wrapperspb.String(msg), out)
	return out, err
}

func TestNewClientValidation(t *testing.T) {
	if _, err := NewClient(ClientConfig{Insecure: true}); err == nil {
		t.Fatal("expected error when target and endpoints are empty")
	}
	if _, err := NewClient(ClientConfig{Target: "dns:///x:9090"}); err == nil {
		t.Fatal("expected error when neither TLS nor Insecure is set")
	}
	if _, err := NewClient(ClientConfig{Target: "dns:///x:9090", Insecure: true, Balancer: "weighted"}); err == nil {
		t.Fatal("expected error for unsupported balancer")
	}
}

func TestUnaryTimeout(t *testing.T) {
	addr, _, stop := startEchoServer(t, func(ctx context.Context, req *wrapperspb.StringValue) (*wrapperspb.StringValue, error) {
		select {
		case <-time.After(300 * time.Millisecond):
		case <-ctx.Done():
		}
		return req, nil
	})
	defer stop()

	conn := dialTest(t, ClientConfig{Endpoints: []string{addr}, Timeout: 50 * time.Millisecond})
	start := time.Now()
	_, err := invokeEcho(context.Background(), conn, "slow")
	if status.Code(err) != codes.DeadlineExceeded {
		t.Fatalf("want DeadlineExceeded, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 250*time.Millisecond {
		t.Fatalf("timeout not enforced, elapsed=%v", elapsed)
	}
}

func TestRetryOnlyWhenMarkedRetryable(t *testing.T) {
	var failures atomic.Int64
	failures.Store(2)
	addr, calls, stop := startEchoServer(t, func(ctx context.Context, req *wrapperspb.StringValue) (*wrapperspb.StringValue, error) {
		if failures.Add(-1) >= 0 {
			return nil, status.Error(codes.Unavailable, "transient")
		}
		return wrapperspb.String("ok:" + req.GetValue()), nil
	})
	defer stop()

	t.Run("unmarked call is not retried", func(t *testing.T) {
		failures.Store(2)
		calls.Store(0)
		conn := dialTest(t, ClientConfig{Endpoints: []string{addr}})
		_, err := invokeEcho(context.Background(), conn, "x")
		if status.Code(err) != codes.Unavailable {
			t.Fatalf("want Unavailable, got %v", err)
		}
		if got := calls.Load(); got != 1 {
			t.Fatalf("non-idempotent call must not retry, calls=%d", got)
		}
	})

	t.Run("marked call retries and recovers", func(t *testing.T) {
		failures.Store(2)
		calls.Store(0)
		conn := dialTest(t, ClientConfig{Endpoints: []string{addr}})
		out, err := invokeEcho(WithRetryable(context.Background()), conn, "x")
		if err != nil {
			t.Fatalf("expected eventual success, got %v", err)
		}
		if out.GetValue() != "ok:x" {
			t.Fatalf("unexpected reply %q", out.GetValue())
		}
		if got := calls.Load(); got != 3 {
			t.Fatalf("want 3 attempts, got %d", got)
		}
	})

	t.Run("non-retryable code is not retried", func(t *testing.T) {
		badAddr, badCalls, badStop := startEchoServer(t, func(ctx context.Context, req *wrapperspb.StringValue) (*wrapperspb.StringValue, error) {
			return nil, status.Error(codes.InvalidArgument, "bad input")
		})
		defer badStop()
		conn := dialTest(t, ClientConfig{Endpoints: []string{badAddr}})
		_, err := invokeEcho(WithRetryable(context.Background()), conn, "x")
		if status.Code(err) != codes.InvalidArgument {
			t.Fatalf("want InvalidArgument, got %v", err)
		}
		if got := badCalls.Load(); got != 1 {
			t.Fatalf("InvalidArgument must not retry, calls=%d", got)
		}
	})
}

func TestRoundRobinAcrossStaticEndpoints(t *testing.T) {
	addr1, calls1, stop1 := startEchoServer(t, func(ctx context.Context, req *wrapperspb.StringValue) (*wrapperspb.StringValue, error) {
		return wrapperspb.String("s1"), nil
	})
	defer stop1()
	addr2, calls2, stop2 := startEchoServer(t, func(ctx context.Context, req *wrapperspb.StringValue) (*wrapperspb.StringValue, error) {
		return wrapperspb.String("s2"), nil
	})
	defer stop2()

	conn := dialTest(t, ClientConfig{Endpoints: []string{addr1, addr2}, Balancer: "round_robin"})
	conn.Connect()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := invokeEcho(WithRetryable(context.Background()), conn, "rr"); err != nil {
			t.Fatalf("invoke: %v", err)
		}
		if calls1.Load() > 0 && calls2.Load() > 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("round_robin did not distribute traffic: s1=%d s2=%d", calls1.Load(), calls2.Load())
}

func TestHealthServiceAndRecovery(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := NewServer()
	RegisterHealth(srv, "task-service")
	go func() { _ = srv.Serve(ln) }()
	defer func() { srv.Stop(); _ = ln.Close() }()

	conn := dialTest(t, ClientConfig{Endpoints: []string{ln.Addr().String()}})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	resp, err := healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{Service: "task-service"})
	if err != nil {
		t.Fatalf("health check: %v", err)
	}
	if resp.GetStatus() != healthpb.HealthCheckResponse_SERVING {
		t.Fatalf("want SERVING, got %v", resp.GetStatus())
	}

	// panic 恢复：服务端 panic 应转为 codes.Internal 而非进程崩溃
	interceptor := RecoveryUnaryInterceptor()
	_, err = interceptor(context.Background(), nil, &grpc.UnaryServerInfo{FullMethod: "/x/y"}, func(ctx context.Context, req any) (any, error) {
		panic("boom")
	})
	if status.Code(err) != codes.Internal {
		t.Fatalf("want Internal after panic, got %v", err)
	}
}
