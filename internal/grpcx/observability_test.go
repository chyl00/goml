package grpcx

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type panicStream struct{ grpc.ServerStream }

func (panicStream) Context() context.Context { return context.Background() }

func TestStreamRecoveryInterceptor(t *testing.T) {
	interceptor := RecoveryStreamInterceptor()
	err := interceptor(nil, panicStream{}, &grpc.StreamServerInfo{FullMethod: "/test.Service/Stream"}, func(any, grpc.ServerStream) error {
		panic("boom")
	})
	if status.Code(err) != codes.Internal {
		t.Fatalf("want Internal after stream panic, got %v", err)
	}
	if strings.Contains(err.Error(), "boom") {
		t.Fatalf("panic detail should not leak in status: %v", err)
	}
}

type testServerStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s *testServerStream) Context() context.Context { return s.ctx }

func TestStreamObservabilityPropagatesTraceContext(t *testing.T) {
	tp := "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("x-request-id", "req-123", "traceparent", tp))
	var seenCtx context.Context
	interceptor := StreamServerObservabilityInterceptor()
	err := interceptor(nil, &testServerStream{ctx: ctx}, &grpc.StreamServerInfo{FullMethod: "/test.Service/Stream"}, func(_ any, ss grpc.ServerStream) error {
		seenCtx = ss.Context()
		return nil
	})
	if err != nil {
		t.Fatalf("observability stream interceptor: %v", err)
	}
	if RequestID(seenCtx) != "req-123" || Traceparent(seenCtx) != tp {
		t.Fatalf("trace context not propagated: request_id=%q traceparent=%q", RequestID(seenCtx), Traceparent(seenCtx))
	}
}

func TestEnsureTraceparent(t *testing.T) {
	valid := "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	if got := EnsureTraceparent(valid); got != valid {
		t.Fatalf("valid traceparent changed: %q", got)
	}
	for _, bad := range []string{"", "garbage", "00-00000000000000000000000000000000-00f067aa0ba902b7-01"} {
		got := EnsureTraceparent(bad)
		if !strings.HasPrefix(got, "00-") || got == bad {
			t.Fatalf("invalid traceparent %q not regenerated: %q", bad, got)
		}
	}
}
