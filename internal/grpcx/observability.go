package grpcx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"runtime/debug"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	oteltrace "go.opentelemetry.io/otel/trace"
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

// TraceparentForContext 优先使用当前 ctx 的 OTel SpanContext（保证下游 span 以当前
// 服务端/客户端 span 为父节点），无有效 span 时对 fallback 执行 W3C 合法性校验/补全。
func TraceparentForContext(ctx context.Context, fallback string) string {
	if tp := activeTraceparent(ctx); tp != "" {
		return tp
	}
	if tp := Traceparent(ctx); tp != "" {
		return EnsureTraceparent(tp)
	}
	return EnsureTraceparent(fallback)
}

func activeTraceparent(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	sc := oteltrace.SpanContextFromContext(ctx)
	if !sc.IsValid() {
		return ""
	}
	return fmt.Sprintf("00-%s-%s-%02x", sc.TraceID().String(), sc.SpanID().String(), byte(sc.TraceFlags()))
}

type metadataCarrier metadata.MD

func (c metadataCarrier) Get(key string) string {
	if vals := metadata.MD(c).Get(key); len(vals) > 0 {
		return vals[0]
	}
	return ""
}

func (c metadataCarrier) Set(key, val string) {
	metadata.MD(c).Set(key, val)
}

func (c metadataCarrier) Keys() []string {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	return keys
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
	// 当 OTel provider 启用时，以当前服务端 span 的 trace/span id 为准，避免日志与 span 不一致。
	tp = EnsureTraceparent(tp)
	if active := activeTraceparent(ctx); active != "" {
		tp = active
	}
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
	if active := activeTraceparent(ctx); active != "" {
		tp = active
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
		if md, ok := metadata.FromIncomingContext(ctx); ok {
			ctx = otel.GetTextMapPropagator().Extract(ctx, metadataCarrier(md.Copy()))
		}
		ctx, span := otel.Tracer("base/grpcx").Start(ctx, info.FullMethod,
			oteltrace.WithSpanKind(oteltrace.SpanKindServer),
			oteltrace.WithAttributes(attribute.String("rpc.system", "grpc"), attribute.String("rpc.method", info.FullMethod)))
		defer span.End()
		ctx, reqID, tp := prepareServerTraceContext(ctx)
		start := time.Now()
		resp, err := handler(ctx, req)
		code := status.Code(err)
		if err != nil {
			span.RecordError(err)
			span.SetStatus(otelcodes.Error, code.String())
		} else {
			span.SetStatus(otelcodes.Ok, "")
		}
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
		ctx := ss.Context()
		if md, ok := metadata.FromIncomingContext(ctx); ok {
			ctx = otel.GetTextMapPropagator().Extract(ctx, metadataCarrier(md.Copy()))
		}
		ctx, span := otel.Tracer("base/grpcx").Start(ctx, info.FullMethod,
			oteltrace.WithSpanKind(oteltrace.SpanKindServer),
			oteltrace.WithAttributes(attribute.String("rpc.system", "grpc"), attribute.String("rpc.method", info.FullMethod)))
		defer span.End()
		ctx, reqID, tp := prepareServerTraceContext(ctx)
		wrapped := &traceServerStream{ServerStream: ss, ctx: ctx}
		start := time.Now()
		err := handler(srv, wrapped)
		code := status.Code(err)
		if err != nil {
			span.RecordError(err)
			span.SetStatus(otelcodes.Error, code.String())
		} else {
			span.SetStatus(otelcodes.Ok, "")
		}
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
		ctx, span := otel.Tracer("base/grpcx").Start(ctx, method,
			oteltrace.WithSpanKind(oteltrace.SpanKindClient),
			oteltrace.WithAttributes(attribute.String("rpc.system", "grpc"), attribute.String("rpc.method", method)))
		defer span.End()
		err := invoker(injectClientTraceContext(ctx), method, req, reply, cc, opts...)
		if err != nil {
			span.RecordError(err)
			span.SetStatus(otelcodes.Error, status.Code(err).String())
		} else {
			span.SetStatus(otelcodes.Ok, "")
		}
		return err
	}
}

// ClientTraceStreamInterceptor 为流式调用透传 request-id / traceparent。
func ClientTraceStreamInterceptor() grpc.StreamClientInterceptor {
	return func(ctx context.Context, desc *grpc.StreamDesc, cc *grpc.ClientConn, method string, streamer grpc.Streamer, opts ...grpc.CallOption) (grpc.ClientStream, error) {
		ctx, span := otel.Tracer("base/grpcx").Start(ctx, method,
			oteltrace.WithSpanKind(oteltrace.SpanKindClient),
			oteltrace.WithAttributes(attribute.String("rpc.system", "grpc"), attribute.String("rpc.method", method)))
		cs, err := streamer(injectClientTraceContext(ctx), desc, cc, method, opts...)
		if err != nil {
			span.RecordError(err)
			span.SetStatus(otelcodes.Error, status.Code(err).String())
			span.End()
		} else {
			span.SetStatus(otelcodes.Ok, "")
			// stream 生命周期可能长于本次调用，由包装器在 RecvMsg 结束/Close 时结束 span 更精确；
			// 这里保持轻量，立即结束 span 以避免泄漏。
			span.End()
		}
		return cs, err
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
