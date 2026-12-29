package gateway

import (
	"context"
	"time"

	"base/internal/gateway/stats"

	"github.com/redis/go-redis/v9"
)

// TrafficSnapshot 是聚合后的单模型流量快照（gateway 对外暴露给 bootstrap 的独立类型，
// 避免组合根直接依赖内部 ports 契约包）。
type TrafficSnapshot struct {
	Requests      int64
	Errors        int64
	ErrorRate     float64
	QPS           float64
	Inflight      int
	QueueDepth    int
	P95LatencyMs  float64
	P95TTFTMs     float64
	P95TPOTMs     float64
	AvgTTFTMs     float64
	AvgTPOTMs     float64
	LastRequestAt time.Time
}

// ReadAggregatedTraffic 从 Redis 汇总所有活跃 gateway 副本的模型流量快照。
// 无活跃副本时返回空 map，由调用方决定回退到单副本 gRPC 查询或不做扩缩容。
func ReadAggregatedTraffic(ctx context.Context, cli *redis.Client) (map[string]TrafficSnapshot, error) {
	snaps, err := stats.ReadAggregatedSnapshots(ctx, cli)
	if err != nil {
		return nil, err
	}
	out := make(map[string]TrafficSnapshot, len(snaps))
	for name, s := range snaps {
		out[name] = TrafficSnapshot{
			Requests:      s.Requests,
			Errors:        s.Errors,
			ErrorRate:     s.ErrorRate,
			QPS:           s.QPS,
			Inflight:      s.Inflight,
			QueueDepth:    s.QueueDepth,
			P95LatencyMs:  s.P95LatencyMs,
			P95TTFTMs:     s.P95TTFTMs,
			P95TPOTMs:     s.P95TPOTMs,
			AvgTTFTMs:     s.AvgTTFTMs,
			AvgTPOTMs:     s.AvgTPOTMs,
			LastRequestAt: s.LastRequestAt,
		}
	}
	return out, nil
}
