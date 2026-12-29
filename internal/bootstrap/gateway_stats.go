package bootstrap

import (
	"context"
	"log"
	"sync"
	"time"

	"google.golang.org/grpc/metadata"

	inferencev1 "base/gen/inference/v1"
	"base/internal/config"
	"base/internal/grpcx"
	"base/internal/k8s"
)

type gatewayStatsClient struct {
	mu      sync.Mutex
	client  inferencev1.GatewayServiceClient
	token   string
	ttl     time.Duration
	expires time.Time
	models  map[string]*inferencev1.ModelSnapshot
	lastLog time.Time
}

// newGatewayStatsProvider 构造 worker 侧流量统计提供器：按 gRPC 调用 gateway-service 的
// GetGatewayStats（复用长连接 + 1.5s 短超时 + 2s 进程内缓存），替代拆分前读取本地空 gateway 的做法。
func newGatewayStatsProvider(role string, cfg *config.Config) (func(string) (k8s.ModelTrafficStats, bool), func()) {
	addr := gatewayGRPCAddr(role)
	clientTLS, tlsErr := grpcClientTLSConfig(cfg)
	if tlsErr != nil {
		log.Printf("gateway stats grpc client tls init failed (%s): %v (autoscaling traffic stats disabled)", addr, tlsErr)
		return func(string) (k8s.ModelTrafficStats, bool) { return k8s.ModelTrafficStats{}, false }, func() {}
	}
	conn, err := grpcx.NewClient(grpcx.ClientConfig{
		ServiceName: "gateway-service",
		Endpoints:   []string{addr},
		Insecure:    clientTLS == nil,
		TLS:         clientTLS,
		Timeout:     2 * time.Second,
		Retry:       grpcx.RetryConfig{MaxAttempts: 1},
	})
	if err != nil {
		log.Printf("gateway stats grpc client init failed (%s): %v (autoscaling traffic stats disabled)", addr, err)
		return func(string) (k8s.ModelTrafficStats, bool) { return k8s.ModelTrafficStats{}, false }, func() {}
	}
	c := &gatewayStatsClient{
		client: inferencev1.NewGatewayServiceClient(conn),
		token:  cfg.InternalRPCSecret(),
		ttl:    2 * time.Second,
	}
	provider := func(modelName string) (k8s.ModelTrafficStats, bool) {
		snap, ok := c.snapshot(modelName)
		if !ok || snap == nil {
			return k8s.ModelTrafficStats{}, false
		}
		out := k8s.ModelTrafficStats{
			Inflight:     int(snap.GetInflight()),
			P95LatencyMs: snap.GetP95LatencyMs(),
			Requests:     snap.GetRequests(),
		}
		if ts := snap.GetLastRequestAt(); ts != nil {
			out.LastRequestAt = ts.AsTime()
		}
		return out, true
	}
	return provider, func() { _ = conn.Close() }
}

func (c *gatewayStatsClient) snapshot(modelName string) (*inferencev1.ModelSnapshot, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if now.Before(c.expires) {
		snap, ok := c.models[modelName]
		return snap, ok
	}
	callCtx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	callCtx = metadata.AppendToOutgoingContext(callCtx, InternalTokenHeader, c.token)
	resp, err := c.client.GetGatewayStats(callCtx, &inferencev1.GetGatewayStatsRequest{})
	if err != nil {
		if now.Sub(c.lastLog) >= 30*time.Second {
			log.Printf("gateway stats grpc unavailable: %v", err)
			c.lastLog = now
		}
		c.expires = now.Add(time.Second)
		return nil, false
	}
	c.models = resp.GetModels()
	c.expires = now.Add(c.ttl)
	snap, ok := c.models[modelName]
	return snap, ok
}
