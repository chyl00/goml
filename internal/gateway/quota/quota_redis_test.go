package quota

import (
	"net/http"
	"testing"
	"time"

	"base/internal/config"
	gwauth "base/internal/gateway/auth"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

// newRedisQuota 启动 miniredis 并创建挂载其上的配额管理器（真实 Lua 执行）
func newRedisQuota(t *testing.T, limits map[string]config.ProjectQuotaConfig) (*Manager, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	cli := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	return New(limits, cli), mr
}

// TestRedisRPMMultiReplicaConsistency 回归：两个 Manager 实例（模拟多副本）共享 Redis 时
// RPM 计数必须一致——内存降级下每副本独立计数，配额会被放大 N 倍。
func TestRedisRPMMultiReplicaConsistency(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	ident := gwauth.Identity{APIKeyID: "k1", Project: "p1", RPMLimit: 2}

	// 同一 Redis 上的两个 Manager 实例（多副本形态）
	mr := miniredis.RunT(t)
	cli := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	ra, rb := New(nil, cli), New(nil, cli)

	// 两个副本交替请求：全局 RPM=2，无论请求来自哪个副本总共只放行 2 次
	// （内存降级下每副本独立计数会放行 4 次——这正是本测试要防的配额放大）
	passed, rejected := 0, 0
	for _, m := range []*Manager{ra, rb} {
		for i := 0; i < 2; i++ {
			if code, _ := m.AllowRequest("k1", ident, now); code == 0 {
				passed++
			} else {
				rejected++
			}
		}
	}
	if passed != 2 || rejected != 2 {
		t.Fatalf("global RPM quota must cap at 2 across replicas: passed=%d rejected=%d", passed, rejected)
	}
	// 第 3 次请求（无论来自哪个副本）必须 429：全局 RPM=2 已用尽
	if code, _ := ra.AllowRequest("k1", ident, now); code != http.StatusTooManyRequests {
		t.Fatalf("third request from either replica must be 429, got %d", code)
	}
}

// TestRedisTokenBudgetAndRecord 回归：Token 预算跨副本共享，Record 原子累加。
func TestRedisTokenBudgetAndRecord(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	ident := gwauth.Identity{APIKeyID: "k2", Project: "p1", TokenBudget: 100}

	q, mr := newRedisQuota(t, nil)
	if code, _ := q.Check("k2", ident, now); code != 0 {
		t.Fatalf("check should pass, got %d", code)
	}
	q.Record("k2", 40, 10, 0.5, now)
	// 另一副本视角：预算已消耗 50/100
	other := New(nil, redis.NewClient(&redis.Options{Addr: mr.Addr()}))
	if code, msg := other.Check("k2", ident, now); code != 0 {
		t.Fatalf("second replica check should pass, got %d %q", code, msg)
	}
	q.Record("k2", 40, 10, 0.5, now)
	if code, _ := other.Check("k2", ident, now); code != http.StatusTooManyRequests {
		t.Fatalf("budget exhausted across replicas must 429, got %d", code)
	}
	if tokens, _ := other.UsageSnapshot("k2"); tokens != 100 {
		t.Fatalf("cross-replica usage snapshot = %d, want 100", tokens)
	}
}

// TestRedisProjectDailyBudget 回归：项目日预算按天分桶，预留-结算语义与 TTL 自动重置。
func TestRedisProjectDailyBudget(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	ident := gwauth.Identity{APIKeyID: "k3", Project: "proj"}
	limits := map[string]config.ProjectQuotaConfig{
		"proj": {TokenBudgetDaily: 10},
	}

	q, mr := newRedisQuota(t, limits)
	// 预留-结算语义：每请求实际消耗 4 token，预算 10 → 放行 3 次（累计预留 12 ≥ 阈值 9 后拒绝）
	for i := 0; i < 3; i++ {
		if code, _ := q.Check("k3", ident, now); code != 0 {
			t.Fatalf("check %d should pass, got %d", i, code)
		}
		q.Record("k3", 4, 0, 0, now)
	}
	if code, _ := q.Check("k3", ident, now); code != http.StatusTooManyRequests {
		t.Fatalf("daily budget exhausted must 429, got %d", code)
	}
	// 跨天：日 key 换新，预算恢复
	nextDay := now.Add(24 * time.Hour)
	if code, _ := q.Check("k3", ident, nextDay); code != 0 {
		t.Fatalf("next-day budget should reset, got %d", code)
	}
	// TTL 已设置（日桶自动过期，运维无需手动清理）
	dayKey := dayKey("proj", now.Format("2006-01-02"))
	if ttl := mr.TTL(dayKey); ttl <= 0 {
		t.Fatalf("day key should have positive TTL, got %v", ttl)
	}
}

// TestRedisFallbackToMemory 回归：Redis 中途故障时降级内存路径（fail-open 保可用性）。
func TestRedisFallbackToMemory(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	ident := gwauth.Identity{APIKeyID: "k4", Project: "p", RPMLimit: 1}

	q, mr := newRedisQuota(t, nil)
	mr.Close() // 关闭底层 Redis，模拟故障
	if code, _ := q.Check("k4", ident, now); code != 0 {
		t.Fatalf("degraded check should pass (fail-open), got %d", code)
	}
	// 内存降级模式下 RPM 计数由 AllowRequest 记账（与旧版语义一致）
	if code, _ := q.AllowRequest("k4", ident, now); code != 0 {
		t.Fatalf("first degraded request should pass, got %d", code)
	}
	if code, _ := q.AllowRequest("k4", ident, now); code != http.StatusTooManyRequests {
		t.Fatalf("memory fallback RPM limit must still apply, got %d", code)
	}
}
