package bootstrap

import (
	"context"
	"log"
	"sync"
	"time"

	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/timestamppb"

	inferencev1 "base/gen/inference/v1"
	"base/internal/config"
	"base/internal/gateway"
	"base/internal/grpcx"
	"base/internal/k8s"

	"github.com/redis/go-redis/v9"
)

type gatewayStatsClient struct {
	// mu 只保护进程内缓存字段，网络 RPC 绝不能在持有 mu 时执行（避免阻塞并发读取）。
	mu      sync.RWMutex
	fetchMu sync.Mutex // singleflight：合并并发缓存刷新
	client  inferencev1.GatewayServiceClient
	rdb     *redis.Client
	token   string
	ttl     time.Duration
	expires time.Time
	models  map[string]*inferencev1.ModelSnapshot
	lastLog time.Time
}

func emptyTrafficStatsProvider() func(context.Context, string) (k8s.ModelTrafficStats, bool) {
	return func(context.Context, string) (k8s.ModelTrafficStats, bool) {
		return k8s.ModelTrafficStats{}, false
	}
}

// newGatewayStatsProvider 构造 worker 侧流量统计提供器：
//   - Redis 可用时优先读取各 gateway 副本定时上报的聚合快照（多副本求和，避免负载均衡只命中单副本）；
//   - Redis 无活跃副本时回退到 gRPC GetGatewayStats（复用长连接 + 1.5s 短超时 + 2s 进程内缓存）；
//   - 缓存刷新使用 singleflight + double-check，网络请求不持有缓存读写锁，并绑定调用方 ctx。
func newGatewayStatsProvider(role string, cfg *config.Config, rdb *redis.Client) (func(context.Context, string) (k8s.ModelTrafficStats, bool), func()) {
	addr := gatewayGRPCAddr(role)
	clientTLS, tlsErr := grpcClientTLSConfig(cfg)
	if tlsErr != nil {
		log.Printf("gateway stats grpc client tls init failed (%s): %v (autoscaling traffic stats disabled)", addr, tlsErr)
		return emptyTrafficStatsProvider(), func() {}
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
		return emptyTrafficStatsProvider(), func() {}
	}
	c := &gatewayStatsClient{
		client: inferencev1.NewGatewayServiceClient(conn),
		rdb:    rdb,
		token:  cfg.InternalRPCSecret(),
		ttl:    2 * time.Second,
	}
	provider := func(ctx context.Context, modelName string) (k8s.ModelTrafficStats, bool) {
		snap, ok := c.snapshot(ctx, modelName)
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

func (c *gatewayStatsClient) cachedLocked(modelName string, now time.Time) (*inferencev1.ModelSnapshot, bool, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if now.Before(c.expires) {
		snap, ok := c.models[modelName]
		return snap, ok, true
	}
	return nil, false, false
}

func (c *gatewayStatsClient) store(models map[string]*inferencev1.ModelSnapshot, expires time.Time) {
	c.mu.Lock()
	c.models = models
	c.expires = expires
	c.mu.Unlock()
}

func (c *gatewayStatsClient) snapshot(ctx context.Context, modelName string) (*inferencev1.ModelSnapshot, bool) {
	if snap, ok, cached := c.cachedLocked(modelName, time.Now()); cached {
		return snap, ok
	}
	c.fetchMu.Lock()
	defer c.fetchMu.Unlock()
	// double-check：等待 singleflight 期间其他 goroutine 可能已刷新缓存。
	if snap, ok, cached := c.cachedLocked(modelName, time.Now()); cached {
		return snap, ok
	}
	if ctx == nil {
		ctx = context.Background()
	}
	callCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()

	// 多副本优先：读取所有活跃 gateway 副本写入 Redis 的快照并聚合。
	if c.rdb != nil {
		if aggregated, err := gateway.ReadAggregatedTraffic(callCtx, c.rdb); err == nil && len(aggregated) > 0 {
			models := make(map[string]*inferencev1.ModelSnapshot, len(aggregated))
			for name, snap := range aggregated {
				models[name] = statsSnapshotToProto(name, snap)
			}
			c.store(models, time.Now().Add(c.ttl))
			snap, ok := models[modelName]
			return snap, ok
		}
	}

	callCtx = metadata.AppendToOutgoingContext(callCtx, InternalTokenHeader, c.token)
	resp, err := c.client.GetGatewayStats(callCtx, &inferencev1.GetGatewayStatsRequest{})
	if err != nil {
		now := time.Now()
		if now.Sub(c.lastLog) >= 30*time.Second {
			log.Printf("gateway stats unavailable: %v", err)
			c.lastLog = now
		}
		c.store(nil, now.Add(time.Second))
		return nil, false
	}
	models := resp.GetModels()
	c.store(models, time.Now().Add(c.ttl))
	snap, ok := models[modelName]
	return snap, ok
}

func statsSnapshotToProto(name string, snap gateway.TrafficSnapshot) *inferencev1.ModelSnapshot {
	return &inferencev1.ModelSnapshot{
		Model:         name,
		Requests:      snap.Requests,
		Errors:        snap.Errors,
		ErrorRate:     snap.ErrorRate,
		AvgLatencyMs:  snap.P95LatencyMs,
		Inflight:      int32(snap.Inflight),
		P95LatencyMs:  snap.P95LatencyMs,
		LastRequestAt: snapshotTimestamp(snap.LastRequestAt),
	}
}

func snapshotTimestamp(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}
