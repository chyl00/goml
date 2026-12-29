package stats

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestRedisAggregatedSnapshots(t *testing.T) {
	mr := miniredis.RunT(t)
	cli := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = cli.Close() })
	ctx := context.Background()
	t1 := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(5 * time.Second)

	if err := PublishReplicaSnapshot(ctx, cli, "gw-a", map[string]Snapshot{
		"m1": {Inflight: 2, QueueDepth: 1, Requests: 10, Errors: 1, QPS: 1.5, P95LatencyMs: 120, AvgTTFTMs: 100, LastRequestAt: t1},
	}, 5*time.Second); err != nil {
		t.Fatalf("publish a: %v", err)
	}
	if err := PublishReplicaSnapshot(ctx, cli, "gw-b", map[string]Snapshot{
		"m1": {Inflight: 1, Requests: 5, QPS: 0.5, P95LatencyMs: 300, AvgTTFTMs: 40, LastRequestAt: t2},
		"m2": {Inflight: 3, Requests: 2, QPS: 0.2, P95LatencyMs: 50},
	}, 60*time.Second); err != nil {
		t.Fatalf("publish b: %v", err)
	}

	got, err := ReadAggregatedSnapshots(ctx, cli)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	m1, ok := got["m1"]
	if !ok {
		t.Fatal("missing aggregated m1")
	}
	if m1.Inflight != 3 || m1.QueueDepth != 1 || m1.Requests != 15 || m1.Errors != 1 || math.Abs(m1.QPS-2.0) > 1e-9 {
		t.Fatalf("unexpected m1 sum fields: %+v", m1)
	}
	if math.Abs(m1.ErrorRate-1.0/15.0) > 1e-9 || m1.P95LatencyMs != 300 || !m1.LastRequestAt.Equal(t2) {
		t.Fatalf("unexpected m1 derived fields: %+v", m1)
	}
	if want := (100*10 + 40*5) / 15.0; math.Abs(m1.AvgTTFTMs-want) > 1e-9 {
		t.Fatalf("AvgTTFTMs=%v want %v", m1.AvgTTFTMs, want)
	}
	if m2, ok := got["m2"]; !ok || m2.Inflight != 3 || m2.Requests != 2 {
		t.Fatalf("unexpected m2: %+v ok=%v", m2, ok)
	}

	// gw-a 快照 TTL(5s) 过期后，读取端只聚合 gw-b 并清理副本集合中的过期成员。
	mr.FastForward(10 * time.Second)
	got, err = ReadAggregatedSnapshots(ctx, cli)
	if err != nil {
		t.Fatalf("read after expiry: %v", err)
	}
	if m1 = got["m1"]; m1.Requests != 5 || m1.Inflight != 1 {
		t.Fatalf("stale replica must be excluded, got %+v", m1)
	}
	if member, err := mr.SIsMember(RedisReplicaSetKey, "gw-a"); err != nil || member {
		t.Fatalf("stale replica member should be pruned, member=%v err=%v", member, err)
	}

	RemoveReplicaSnapshot(ctx, cli, "gw-b")
	got, err = ReadAggregatedSnapshots(ctx, cli)
	if err != nil || len(got) != 0 {
		t.Fatalf("after remove got=%v err=%v", got, err)
	}
}
