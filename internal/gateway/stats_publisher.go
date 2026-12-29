package gateway

import (
	"context"
	"log"
	"time"

	"base/internal/gateway/stats"

	"github.com/redis/go-redis/v9"
)

const (
	gatewayStatsPublishInterval = 3 * time.Second
	gatewayStatsReplicaTTL      = 15 * time.Second
)

// startStatsPublisher 启动多副本流量快照上报：每个 gateway 副本定时把自己的模型快照写入 Redis（带 TTL），
// worker 侧汇总所有活跃副本流量，避免负载均衡只命中单个副本导致 HPA 读到局部指标。
func (g *Gateway) startStatsPublisher(cli *redis.Client) {
	if cli == nil {
		return
	}
	g.statsPubOnce.Do(func() {
		ctx := g.subscriberContext()
		replicaID := stats.NewReplicaID("gateway")
		go func() {
			publish := func() {
				pubCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
				defer cancel()
				if err := stats.PublishReplicaSnapshot(pubCtx, cli, replicaID, g.stats.SnapshotAll(), gatewayStatsReplicaTTL); err != nil && ctx.Err() == nil {
					log.Printf("gateway stats publisher: %v", err)
				}
			}
			publish()
			ticker := time.NewTicker(gatewayStatsPublishInterval)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					cleanCtx, cancel := context.WithTimeout(context.Background(), time.Second)
					stats.RemoveReplicaSnapshot(cleanCtx, cli, replicaID)
					cancel()
					return
				case <-ticker.C:
					publish()
				}
			}
		}()
	})
}
