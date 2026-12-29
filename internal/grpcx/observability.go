package grpcx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log"
	"runtime/debug"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const (
	requestIDHeader   = "x-request-id"
	traceparentHeader = "traceparent"
)

var (
	grpcServerRequestsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "grpc_server_requests_total",
			Help: "Total gRPC server requests by full method and status code.",
		},
		[]string{"method", "code"},
	)
	grpcServerRequestDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "grpc_server_request_duration_seconds",
			Help:    "gRPC server request latency in seconds by full method and status code.",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"method", "code"},
	)
)

func init() {
	prometheus.MustRegister(grpcServerRequestsTotal, grpcServerRequestDuration)
}

type observabilityContextKey string

const (
	requestIDContextKey   observabilityContextKey = "grpcx.request_id"
	traceparentContextKey observabilityContextKey = "grpcx.traceparent"
)

// RequestID 返回当前上下文携带的请求 ID（无则空串）。
func RequestID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(requestIDContextKey).(string)
	return v
}

// Traceparent 返回当前上下文携带的 W3C traceparent（无则空串）。
func Traceparent(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(traceparentContextKey).(string)
	return v
}

// NewRequestID 生成新的十六进制请求 ID。
func NewRequestID() string {
	return randomHex(12)
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return strings.Repeat("0", n*2)
	}
	return hex.EncodeToString(b)
}

// EnsureTraceparent 校验并返回合法 W3C traceparent；缺失或非法时生成新的采样标记。
func EnsureTraceparent(raw string) string {
	raw = strings.TrimSpace(raw)
	parts := strings.Split(raw, "-")
	if len(parts) == 4 && len(parts[0]) == 2 && len(parts[1]) == 32 && len(parts[2]) == 16 && len(parts[3]) == 2 &&
		isLowerHex(parts[0]) && isLowerHex(parts[1]) && isLowerHex(parts[2]) && isLowerHex(parts[3]) &&
		parts[0] != "ff" && parts[1] != strings.Repeat("0", 32) && parts[2] != strings.Repeat("0", 16) {
		return raw
	}
	return "00-" + randomHex(16) + "-" + randomHex(8) + "-01"
}

func isLowerHex(s string) bool {
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func traceIDOf(traceparent string) string {
	parts := strings.Split(traceparent, "-")
	if len(parts) >= 2 {
		return parts[1]
	}
	return ""
}

func firstMetadata(md metadata.MD, key string) string {
	if vals := md.Get(key); len(vals) > 0 {
		return strings.TrimSpace(vals[0])
	}
	return ""
}

func prepareServerTraceContext(ctx context.Context) (context.Context, string, string) {
	md, _ := metadata.FromIncomingContext(ctx)
	reqID := firstMetadata(md, requestIDHeader)
	if reqID == "" {
		reqID = RequestID(ctx)
	}
	if reqID == "" {
		reqID = NewRequestID()
	}
	tp := firstMetadata(md, traceparentHeader)
	if tp == "" {
		tp = Traceparent(ctx)
	}
	tp = EnsureTraceparent(tp)
	ctx = context.WithValue(ctx, requestIDContextKey, reqID)
	ctx = context.WithValue(ctx, traceparentContextKey, tp)
	return ctx, reqID, tp
}

func injectClientTraceContext(ctx context.Context) context.Context {
	md, _ := metadata.FromOutgoingContext(ctx)
	reqID := firstMetadata(md, requestIDHeader)
	if reqID == "" {
		reqID = RequestID(ctx)
	}
	if reqID == "" {
		reqID = NewRequestID()
	}
	tp := firstMetadata(md, traceparentHeader)
	if tp == "" {
		tp = Traceparent(ctx)
	}
	tp = EnsureTraceparent(tp)
	cp := md.Copy()
	if cp == nil {
		cp = metadata.New(nil)
	}
	cp.Set(requestIDHeader, reqID)
	cp.Set(traceparentHeader, tp)
	return metadata.NewOutgoingContext(ctx, cp)
}

// UnaryServerObservabilityInterceptor 注入/透传 request-id 与 traceparent，统一记录日志和 Prometheus 指标。
func UnaryServerObservabilityInterceptor() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		ctx, reqID, tp := prepareServerTraceContext(ctx)
		start := time.Now()
		resp, err := handler(ctx, req)
		code := status.Code(err)
		duration := time.Since(start)
		grpcServerRequestsTotal.WithLabelValues(info.FullMethod, code.String()).Inc()
		grpcServerRequestDuration.WithLabelValues(info.FullMethod, code.String()).Observe(duration.Seconds())
		log.Printf("grpc method=%s code=%s duration_ms=%d request_id=%s trace_id=%s",
			info.FullMethod, code.String(), duration.Milliseconds(), reqID, traceIDOf(tp))
		return resp, err
	}
}

// StreamServerObservabilityInterceptor 为流式 RPC 提供与 Unary 一致的追踪、日志和指标。
func StreamServerObservabilityInterceptor() grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		ctx, reqID, tp := prepareServerTraceContext(ss.Context())
		wrapped := &traceServerStream{ServerStream: ss, ctx: ctx}
		start := time.Now()
		err := handler(srv, wrapped)
		code := status.Code(err)
		duration := time.Since(start)
		grpcServerRequestsTotal.WithLabelValues(info.FullMethod, code.String()).Inc()
		grpcServerRequestDuration.WithLabelValues(info.FullMethod, code.String()).Observe(duration.Seconds())
		log.Printf("grpc stream method=%s code=%s duration_ms=%d request_id=%s trace_id=%s",
			info.FullMethod, code.String(), duration.Milliseconds(), reqID, traceIDOf(tp))
		return err
	}
}

type traceServerStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s *traceServerStream) Context() context.Context { return s.ctx }

// ClientTraceUnaryInterceptor 将 request-id / traceparent 注入下游 gRPC metadata。
func ClientTraceUnaryInterceptor() grpc.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		return invoker(injectClientTraceContext(ctx), method, req, reply, cc, opts...)
	}
}

// ClientTraceStreamInterceptor 为流式调用透传 request-id / traceparent。
func ClientTraceStreamInterceptor() grpc.StreamClientInterceptor {
	return func(ctx context.Context, desc *grpc.StreamDesc, cc *grpc.ClientConn, method string, streamer grpc.Streamer, opts ...grpc.CallOption) (grpc.ClientStream, error) {
		return streamer(injectClientTraceContext(ctx), desc, cc, method, opts...)
	}
}

// RecoveryStreamInterceptor 捕获流式 handler panic，防止单个流式 RPC 拖垮进程。
func RecoveryStreamInterceptor() grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) (err error) {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("grpc stream panic method=%s panic=%v\n%s", info.FullMethod, r, debug.Stack())
				err = status.Errorf(codes.Internal, "grpc server panic in %s", info.FullMethod)
			}
		}()
		return handler(srv, ss)
	}
}
