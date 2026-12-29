package stats

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"time"

	"github.com/redis/go-redis/v9"
)

// Redis 多副本流量聚合键：
//   - gateway:stats:replica:<id> 保存单个 gateway 副本的全部模型快照（带 TTL，副本退出后自动过期）；
//   - gateway:stats:replicas 维护活跃副本 ID 集合，读取端发现过期 key 时顺手清理集合成员。
const (
	RedisReplicaKeyPrefix = "gateway:stats:replica:"
	RedisReplicaSetKey    = "gateway:stats:replicas"
)

// NewReplicaID 生成 gateway 副本标识（容器 hostname 通常唯一；同机多进程用 pid 区分）。
func NewReplicaID(prefix string) string {
	if prefix == "" {
		prefix = "gateway"
	}
	host, _ := os.Hostname()
	if host == "" {
		host = "unknown"
	}
	return fmt.Sprintf("%s-%s-%d", prefix, host, os.Getpid())
}

// PublishReplicaSnapshot 将本副本的模型流量快照写入 Redis 并刷新 TTL。
// 写入使用 pipeline 保证快照与副本集合成员同时更新，避免读取端读到半更新状态。
func PublishReplicaSnapshot(ctx context.Context, cli *redis.Client, replicaID string, snapshots map[string]Snapshot, ttl time.Duration) error {
	if cli == nil || replicaID == "" {
		return nil
	}
	if ttl <= 0 {
		ttl = 15 * time.Second
	}
	if snapshots == nil {
		snapshots = map[string]Snapshot{}
	}
	payload, err := json.Marshal(snapshots)
	if err != nil {
		return fmt.Errorf("marshal gateway stats: %w", err)
	}
	key := RedisReplicaKeyPrefix + replicaID
	pipe := cli.TxPipeline()
	pipe.Set(ctx, key, payload, ttl)
	pipe.SAdd(ctx, RedisReplicaSetKey, replicaID)
	_, err = pipe.Exec(ctx)
	return err
}

// RemoveReplicaSnapshot 在副本优雅退出时尽力清理自己的快照与集合成员。
func RemoveReplicaSnapshot(ctx context.Context, cli *redis.Client, replicaID string) {
	if cli == nil || replicaID == "" {
		return
	}
	pipe := cli.TxPipeline()
	pipe.Del(ctx, RedisReplicaKeyPrefix+replicaID)
	pipe.SRem(ctx, RedisReplicaSetKey, replicaID)
	_, _ = pipe.Exec(ctx)
}

// ReadAggregatedSnapshots 读取所有活跃 gateway 副本快照并按模型聚合：
//
//	-Requests/Errors/Tokens/QPS/Inflight/QueueDepth 求和；
//	- P50/P95/P99 与 TTFT/TPOT 分位取各副本最大值（对扩容判断保持保守，避免多副本稀释尾延迟）；
//	- 平均延迟/错误率按请求数加权/重新计算；LastRequestAt 取最新一次请求时间。
func ReadAggregatedSnapshots(ctx context.Context, cli *redis.Client) (map[string]Snapshot, error) {
	out := map[string]Snapshot{}
	if cli == nil {
		return out, nil
	}
	ids, err := cli.SMembers(ctx, RedisReplicaSetKey).Result()
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return out, nil
	}
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = RedisReplicaKeyPrefix + id
	}
	vals, err := cli.MGet(ctx, keys...).Result()
	if err != nil {
		return nil, err
	}
	var stale []any
	for i, raw := range vals {
		if raw == nil {
			stale = append(stale, ids[i])
			continue
		}
		text, ok := raw.(string)
		if !ok {
			stale = append(stale, ids[i])
			continue
		}
		var snapshots map[string]Snapshot
		if err := json.Unmarshal([]byte(text), &snapshots); err != nil {
			stale = append(stale, ids[i])
			continue
		}
		for model, snap := range snapshots {
			mergeSnapshot(out, model, snap)
		}
	}
	if len(stale) > 0 {
		_ = cli.SRem(ctx, RedisReplicaSetKey, stale...).Err()
	}
	return out, nil
}

func mergeSnapshot(out map[string]Snapshot, model string, s Snapshot) {
	cur, exists := out[model]
	if !exists {
		s.Model = model
		out[model] = s
		return
	}
	prevReqs := cur.Requests
	cur.Model = model
	cur.Inflight += s.Inflight
	cur.QueueDepth += s.QueueDepth
	cur.Requests += s.Requests
	cur.Errors += s.Errors
	cur.Tokens += s.Tokens
	cur.QPS += s.QPS
	cur.P50LatencyMs = math.Max(cur.P50LatencyMs, s.P50LatencyMs)
	cur.P95LatencyMs = math.Max(cur.P95LatencyMs, s.P95LatencyMs)
	cur.P99LatencyMs = math.Max(cur.P99LatencyMs, s.P99LatencyMs)
	cur.P95TTFTMs = math.Max(cur.P95TTFTMs, s.P95TTFTMs)
	cur.P95TPOTMs = math.Max(cur.P95TPOTMs, s.P95TPOTMs)
	cur.AvgTTFTMs = weightedAvg(cur.AvgTTFTMs, prevReqs, s.AvgTTFTMs, s.Requests)
	cur.AvgTPOTMs = weightedAvg(cur.AvgTPOTMs, prevReqs, s.AvgTPOTMs, s.Requests)
	if cur.Requests > 0 {
		cur.ErrorRate = float64(cur.Errors) / float64(cur.Requests)
	}
	if s.LastRequestAt.After(cur.LastRequestAt) {
		cur.LastRequestAt = s.LastRequestAt
	}
	out[model] = cur
}

func weightedAvg(prevAvg float64, prevN int64, newAvg float64, newN int64) float64 {
	if newN <= 0 {
		return prevAvg
	}
	if prevN <= 0 {
		return newAvg
	}
	return (prevAvg*float64(prevN) + newAvg*float64(newN)) / float64(prevN+newN)
}
