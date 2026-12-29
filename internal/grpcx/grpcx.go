// Package grpcx 提供微服务间 gRPC 通信的统一下载/服务端基线能力：
//   - 服务发现：dns:///（Kubernetes Headless Service / DNS SRV）或静态 Endpoints 列表
//   - 负载均衡：round_robin（默认）/ pick_first
//   - 超时：每个 RPC 默认超时；若调用方已设置更短 deadline 则尊重调用方
//   - 重试：仅对显式标记幂等的调用生效（WithRetryable），避免非幂等写被重复执行
//   - 健康检查：标准 grpc.health.v1 服务注册
//   - 服务端 panic 恢复：避免单个请求 panic 拖垮进程
//
// 该包不依赖任何业务 proto，可被 BFF 与各领域服务共同使用。
package grpcx

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/resolver"
	"google.golang.org/grpc/status"
)

const (
	defaultTimeout        = 3 * time.Second
	defaultMaxAttempts    = 3
	defaultInitialBackoff = 100 * time.Millisecond
	defaultMaxBackoff     = time.Second
	defaultBackoffMult    = 2.0
	staticScheme          = "mcp-static"
)

// RetryConfig 重试策略。MaxAttempts 含首次调用；<=1 关闭重试。
type RetryConfig struct {
	MaxAttempts       int
	InitialBackoff    time.Duration
	MaxBackoff        time.Duration
	BackoffMultiplier float64
	RetryableCodes    []codes.Code // 默认 Unavailable / ResourceExhausted
}

// DefaultRetryConfig 返回仅针对瞬时故障的保守重试配置。
func DefaultRetryConfig() RetryConfig {
	return RetryConfig{
		MaxAttempts:       defaultMaxAttempts,
		InitialBackoff:    defaultInitialBackoff,
		MaxBackoff:        defaultMaxBackoff,
		BackoffMultiplier: defaultBackoffMult,
		RetryableCodes:    []codes.Code{codes.Unavailable, codes.ResourceExhausted},
	}
}

func (r RetryConfig) normalized() RetryConfig {
	d := DefaultRetryConfig()
	if r.MaxAttempts <= 0 {
		r.MaxAttempts = d.MaxAttempts
	}
	if r.InitialBackoff <= 0 {
		r.InitialBackoff = d.InitialBackoff
	}
	if r.MaxBackoff <= 0 {
		r.MaxBackoff = d.MaxBackoff
	}
	if r.BackoffMultiplier <= 0 {
		r.BackoffMultiplier = d.BackoffMultiplier
	}
	if len(r.RetryableCodes) == 0 {
		r.RetryableCodes = d.RetryableCodes
	}
	return r
}

// KeepaliveConfig 客户端 keepalive（Time 为 0 表示不启用）。
type KeepaliveConfig struct {
	Time                time.Duration
	Timeout             time.Duration
	PermitWithoutStream bool
}

// ClientConfig 单个下游服务的 gRPC 客户端配置。
type ClientConfig struct {
	ServiceName string   // 下游服务名，用于日志/错误信息，如 "task-service"
	Target      string   // gRPC target，如 "dns:///task-service.default.svc.cluster.local:9090"
	Endpoints   []string // 静态地址列表（本地开发/测试/多地址直连），非空时优先于 Target
	Timeout     time.Duration
	// StreamTimeout 流式 RPC 超时；<=0 表示不额外施加超时（长连接流如日志/下载由调用方 ctx 控制）。
	StreamTimeout time.Duration
	Balancer      string // round_robin（默认） | pick_first
	Insecure      bool   // 仅开发/测试使用；生产必须配置 TLS 或 mTLS
	TLS           *tls.Config
	Retry         RetryConfig
	Keepalive     KeepaliveConfig
}

type retryMarkerKey struct{}

// WithRetryable 标记本次调用可安全重试（只读查询或带幂等键的写操作）。
// 未标记的调用即使失败也不会被重试，避免重复扣费/重复提交。
func WithRetryable(ctx context.Context) context.Context {
	return context.WithValue(ctx, retryMarkerKey{}, true)
}

func isRetryable(ctx context.Context) bool {
	v, _ := ctx.Value(retryMarkerKey{}).(bool)
	return v
}

// DialOptions 构建 gRPC 客户端选项；与 grpc.NewClient 搭配使用。
func DialOptions(cfg ClientConfig) ([]grpc.DialOption, error) {
	cfg = normalizeClientConfig(cfg)
	if cfg.Target == "" && len(cfg.Endpoints) == 0 {
		return nil, errors.New("grpcx: target or endpoints is required")
	}
	if cfg.TLS == nil && !cfg.Insecure {
		return nil, errors.New("grpcx: either TLS config or Insecure=true must be set")
	}

	sc, err := marshalServiceConfig(cfg.Balancer)
	if err != nil {
		return nil, err
	}
	opts := []grpc.DialOption{
		grpc.WithDefaultServiceConfig(sc),
		grpc.WithChainUnaryInterceptor(ClientTraceUnaryInterceptor(), UnaryClientInterceptor(cfg.Timeout, cfg.Retry)),
		grpc.WithChainStreamInterceptor(ClientTraceStreamInterceptor(), StreamClientInterceptor(cfg.StreamTimeout)),
	}
	if cfg.TLS != nil {
		opts = append(opts, grpc.WithTransportCredentials(credentials.NewTLS(ensureClientServerName(cfg))))
	} else {
		opts = append(opts, grpc.WithTransportCredentials(insecure.NewCredentials()))
	}
	if len(cfg.Endpoints) > 0 {
		opts = append(opts, grpc.WithResolvers(newStaticBuilder(cfg.Endpoints)))
	}
	if cfg.Keepalive.Time > 0 {
		opts = append(opts, grpc.WithKeepaliveParams(keepalive.ClientParameters{
			Time:                cfg.Keepalive.Time,
			Timeout:             cfg.Keepalive.Timeout,
			PermitWithoutStream: cfg.Keepalive.PermitWithoutStream,
		}))
	}
	return opts, nil
}

// NewClient 创建到下游服务的 gRPC ClientConn（懒连接，首次 RPC 时建连）。
func NewClient(cfg ClientConfig) (*grpc.ClientConn, error) {
	cfg = normalizeClientConfig(cfg)
	opts, err := DialOptions(cfg)
	if err != nil {
		return nil, err
	}
	target := cfg.Target
	if len(cfg.Endpoints) > 0 {
		target = staticScheme + ":///configured"
	}
	conn, err := grpc.NewClient(target, opts...)
	if err != nil {
		return nil, fmt.Errorf("grpcx: new client %s: %w", cfg.ServiceName, err)
	}
	return conn, nil
}

func normalizeClientConfig(cfg ClientConfig) ClientConfig {
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultTimeout
	}
	if cfg.Balancer == "" {
		cfg.Balancer = "round_robin"
	}
	cfg.Retry = cfg.Retry.normalized()
	clean := make([]string, 0, len(cfg.Endpoints))
	for _, ep := range cfg.Endpoints {
		if ep = strings.TrimSpace(ep); ep != "" {
			clean = append(clean, ep)
		}
	}
	cfg.Endpoints = clean
	return cfg
}

func marshalServiceConfig(balancer string) (string, error) {
	if balancer != "round_robin" && balancer != "pick_first" {
		return "", fmt.Errorf("grpcx: unsupported balancer %q (want round_robin or pick_first)", balancer)
	}
	sc := map[string]any{
		"loadBalancingConfig": []map[string]any{{balancer: map[string]any{}}},
	}
	b, err := json.Marshal(sc)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// UnaryClientInterceptor 实现单次 RPC 超时与可选重试。
func UnaryClientInterceptor(timeout time.Duration, retry RetryConfig) grpc.UnaryClientInterceptor {
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	retry = retry.normalized()
	return func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		attempts := 1
		if isRetryable(ctx) {
			attempts = retry.MaxAttempts
		}
		backoff := retry.InitialBackoff
		var lastErr error
		for attempt := 1; attempt <= attempts; attempt++ {
			attemptCtx, cancel := withAttemptTimeout(ctx, timeout)
			lastErr = invoker(attemptCtx, method, req, reply, cc, opts...)
			cancel()
			if lastErr == nil {
				return nil
			}
			if attempt == attempts || ctx.Err() != nil || !retryCodeAllowed(status.Code(lastErr), retry.RetryableCodes) {
				return lastErr
			}
			// Full jitter：在 [0, backoff] 内随机退避，避免多客户端同时重试形成惊群。
			jittered := time.Duration(rand.Int64N(int64(backoff) + 1))
			timer := time.NewTimer(jittered)
			select {
			case <-ctx.Done():
				timer.Stop()
				return lastErr
			case <-timer.C:
			}
			backoff = time.Duration(float64(backoff) * retry.BackoffMultiplier)
			if backoff > retry.MaxBackoff {
				backoff = retry.MaxBackoff
			}
		}
		return lastErr
	}
}

// StreamClientInterceptor 为流式 RPC 设置超时；流式调用不做自动重试（由客户端按游标续传）。
func StreamClientInterceptor(timeout time.Duration) grpc.StreamClientInterceptor {
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	return func(ctx context.Context, desc *grpc.StreamDesc, cc *grpc.ClientConn, method string, streamer grpc.Streamer, opts ...grpc.CallOption) (grpc.ClientStream, error) {
		attemptCtx, cancel := withAttemptTimeout(ctx, timeout)
		stream, err := streamer(attemptCtx, desc, cc, method, opts...)
		if err != nil {
			cancel()
			return nil, err
		}
		return &cancelStream{ClientStream: stream, cancel: cancel}, nil
	}
}

type cancelStream struct {
	grpc.ClientStream
	cancel context.CancelFunc
}

func (s *cancelStream) CloseSend() error {
	err := s.ClientStream.CloseSend()
	if err != nil {
		s.cancel()
	}
	return err
}

func (s *cancelStream) RecvMsg(m any) error {
	err := s.ClientStream.RecvMsg(m)
	if err != nil {
		s.cancel()
	}
	return err
}

func withAttemptTimeout(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= timeout {
		return ctx, func() {} // 调用方 deadline 更短，直接尊重
	}
	return context.WithTimeout(ctx, timeout)
}

func retryCodeAllowed(code codes.Code, allowed []codes.Code) bool {
	for _, c := range allowed {
		if c == code {
			return true
		}
	}
	return false
}

// ---- 静态服务发现 resolver ----

type staticBuilder struct {
	addrs []resolver.Address
}

func newStaticBuilder(endpoints []string) *staticBuilder {
	addrs := make([]resolver.Address, 0, len(endpoints))
	for _, ep := range endpoints {
		addrs = append(addrs, resolver.Address{Addr: ep})
	}
	return &staticBuilder{addrs: addrs}
}

func (b *staticBuilder) Scheme() string { return staticScheme }

func (b *staticBuilder) Build(_ resolver.Target, cc resolver.ClientConn, _ resolver.BuildOptions) (resolver.Resolver, error) {
	if err := cc.UpdateState(resolver.State{Addresses: b.addrs}); err != nil {
		return nil, err
	}
	return nopResolver{}, nil
}

type nopResolver struct{}

func (nopResolver) ResolveNow(resolver.ResolveNowOptions) {}
func (nopResolver) Close()                                {}

// ---- 服务端基线 ----

// NewServer 创建统一 gRPC 服务端：带 panic 恢复拦截器与链式选项。
func NewServer(opts ...grpc.ServerOption) *grpc.Server {
	base := []grpc.ServerOption{
		grpc.ChainUnaryInterceptor(RecoveryUnaryInterceptor()),
		grpc.ChainStreamInterceptor(RecoveryStreamInterceptor()),
	}
	base = append(base, opts...)
	return grpc.NewServer(base...)
}

// RecoveryUnaryInterceptor 捕获业务 handler panic 并转换为 codes.Internal，防止进程退出。
func RecoveryUnaryInterceptor() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (resp any, err error) {
		defer func() {
			if r := recover(); r != nil {
				err = status.Errorf(codes.Internal, "grpc server panic in %s", info.FullMethod)
			}
		}()
		return handler(ctx, req)
	}
}

// RegisterHealth 注册标准 grpc.health.v1 服务（Check/List/Watch）并设置 SERVING 状态，
// 返回 health server 以便优雅下线时置 NOT_SERVING/SHUTDOWN。
// 说明：vendor 仅包含 grpc_health_v1 生成码、未包含 grpc/health 服务端包，因此此处实现最小可用 health server。
func RegisterHealth(s *grpc.Server, serviceName string) *HealthServer {
	hs := newHealthServer()
	healthpb.RegisterHealthServer(s, hs)
	hs.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	if serviceName != "" {
		hs.SetServingStatus(serviceName, healthpb.HealthCheckResponse_SERVING)
	}
	return hs
}

// HealthServer 最小化实现标准 grpc.health.v1.Health 服务。
type HealthServer struct {
	healthpb.UnimplementedHealthServer
	mu       sync.RWMutex
	statuses map[string]healthpb.HealthCheckResponse_ServingStatus
	watchers map[string]map[chan healthpb.HealthCheckResponse_ServingStatus]struct{}
	closed   bool
}

func newHealthServer() *HealthServer {
	return &HealthServer{
		statuses: make(map[string]healthpb.HealthCheckResponse_ServingStatus),
		watchers: make(map[string]map[chan healthpb.HealthCheckResponse_ServingStatus]struct{}),
	}
}

// SetServingStatus 更新指定服务的健康状态并通知 Watch 订阅者。
// 注意：非阻塞发送必须在持锁期间完成，避免与 Shutdown 关闭 channel 发生竞态。
func (h *HealthServer) SetServingStatus(service string, st healthpb.HealthCheckResponse_ServingStatus) {
	h.mu.Lock()
	h.statuses[service] = st
	for ch := range h.watchers[service] {
		select {
		case ch <- st:
		default: // 合并未消费的状态更新，保持 Watch 非阻塞
		}
	}
	h.mu.Unlock()
}

// Shutdown 将所有服务置为 NOT_SERVING 并关闭 Watch 订阅者。
func (h *HealthServer) Shutdown() {
	h.mu.Lock()
	for svc := range h.statuses {
		h.statuses[svc] = healthpb.HealthCheckResponse_NOT_SERVING
	}
	h.closed = true
	for svc, subs := range h.watchers {
		for ch := range subs {
			close(ch)
		}
		delete(h.watchers, svc)
	}
	h.mu.Unlock()
}

func (h *HealthServer) Check(ctx context.Context, req *healthpb.HealthCheckRequest) (*healthpb.HealthCheckResponse, error) {
	h.mu.RLock()
	st, ok := h.statuses[req.GetService()]
	h.mu.RUnlock()
	if !ok {
		return nil, status.Errorf(codes.NotFound, "health: service %q not found", req.GetService())
	}
	return &healthpb.HealthCheckResponse{Status: st}, nil
}

func (h *HealthServer) List(ctx context.Context, _ *healthpb.HealthListRequest) (*healthpb.HealthListResponse, error) {
	h.mu.RLock()
	statuses := make(map[string]*healthpb.HealthCheckResponse, len(h.statuses))
	for svc, st := range h.statuses {
		statuses[svc] = &healthpb.HealthCheckResponse{Status: st}
	}
	h.mu.RUnlock()
	return &healthpb.HealthListResponse{Statuses: statuses}, nil
}

func (h *HealthServer) Watch(req *healthpb.HealthCheckRequest, stream grpc.ServerStreamingServer[healthpb.HealthCheckResponse]) error {
	svc := req.GetService()
	ch := make(chan healthpb.HealthCheckResponse_ServingStatus, 1)
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return status.Error(codes.Unavailable, "health: server is shutting down")
	}
	if h.watchers[svc] == nil {
		h.watchers[svc] = make(map[chan healthpb.HealthCheckResponse_ServingStatus]struct{})
	}
	h.watchers[svc][ch] = struct{}{}
	st, ok := h.statuses[svc]
	if !ok {
		st = healthpb.HealthCheckResponse_SERVICE_UNKNOWN
	}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.watchers[svc], ch)
		h.mu.Unlock()
	}()

	if err := stream.Send(&healthpb.HealthCheckResponse{Status: st}); err != nil {
		return err
	}
	for {
		select {
		case <-stream.Context().Done():
			return stream.Context().Err()
		case next, open := <-ch:
			if !open {
				return status.Error(codes.Unavailable, "health: server is shutting down")
			}
			if err := stream.Send(&healthpb.HealthCheckResponse{Status: next}); err != nil {
				return err
			}
		}
	}
}
