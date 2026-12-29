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

// TestRedisCheckRollsBackProjectReservationsOnLaterReject 回归：checkRedis 在后续 Key 级检查拒绝时，
// 必须回滚已经预留的项目日/月 token 位，避免失败请求泄漏项目预算。
func TestRedisCheckRollsBackProjectReservationsOnLaterReject(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	ident := gwauth.Identity{APIKeyID: "k-leak", Project: "proj", RPMLimit: 1}
	q, mr := newRedisQuota(t, map[string]config.ProjectQuotaConfig{
		"proj": {TokenBudgetDaily: 10, TokenBudgetMonthly: 100},
	})
	if code, msg := q.AllowRequest("k-leak", ident, now); code != 0 {
		t.Fatalf("first request should pass: %d %s", code, msg)
	}
	// 第二次：项目日/月预算已先 +1，随后 Key RPM=1 拒绝，必须回滚两个预留位。
	if code, _ := q.AllowRequest("k-leak", ident, now); code != http.StatusTooManyRequests {
		t.Fatalf("second request should be rejected by key rpm, got %d", code)
	}
	dayVal, err := mr.Get(dayKey("proj", now.Format("2006-01-02")))
	if err != nil || dayVal != "1" {
		t.Fatalf("daily reservation leaked: value=%q err=%v, want 1", dayVal, err)
	}
	monthVal, err := mr.Get(monthKey("proj", now.Format("2006-01")))
	if err != nil || monthVal != "1" {
		t.Fatalf("monthly reservation leaked: value=%q err=%v, want 1", monthVal, err)
	}
	// 构造 Key TokenBudget 拒绝分支：同样不得泄漏后续预留位。
	ident2 := gwauth.Identity{APIKeyID: "k-budget", Project: "proj", TokenBudget: 1}
	if code, msg := q.Check("k-budget", ident2, now); code != 0 {
		t.Fatalf("initial k-budget check should pass: %d %s", code, msg)
	}
	q.Record("k-budget", 1, 0, 0, now)
	before, _ := mr.Get(dayKey("proj", now.Format("2006-01-02")))
	if code, msg := q.Check("k-budget", ident2, now); code != http.StatusTooManyRequests || msg == "" {
		t.Fatalf("token budget check should reject, got %d %q", code, msg)
	}
	after, _ := mr.Get(dayKey("proj", now.Format("2006-01-02")))
	if before != after {
		t.Fatalf("token-budget rejection leaked daily reservation: before=%q after=%q", before, after)
	}
}

// TestRedisModelRPMMultiReplicaConsistency 回归：模型级 RPM 必须跨副本共享 Redis 原子桶。
func TestRedisModelRPMMultiReplicaConsistency(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	mr := miniredis.RunT(t)
	cli := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	ra, rb := New(nil, cli), New(nil, cli)
	if !ra.AllowModelRequest("qwen-plus", 2, now) {
		t.Fatal("first model request should pass")
	}
	if !rb.AllowModelRequest("qwen-plus", 2, now) {
		t.Fatal("second model request should pass across replica")
	}
	if ra.AllowModelRequest("qwen-plus", 2, now) {
		t.Fatal("third model request must be rejected across replicas")
	}
	// 下一分钟桶自动恢复
	if !ra.AllowModelRequest("qwen-plus", 2, now.Add(time.Minute)) {
		t.Fatal("next minute bucket should allow model request")
	}
}

// TestRedisCostAndMonthlyBudgetsWithSoftHook 回归：成本日/月预算、月 token 预算与软限回调。
func TestRedisCostAndMonthlyBudgetsWithSoftHook(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	ident := gwauth.Identity{APIKeyID: "k-cost", Project: "proj"}
	q, _ := newRedisQuota(t, map[string]config.ProjectQuotaConfig{
		"proj": {CostBudgetDaily: 1.0, CostBudgetMonthly: 2.0, TokenBudgetMonthly: 100, SoftLimitRatio: 0.5},
	})
	softCh := make(chan string, 4)
	q.SetSoftLimitHook(func(project, kind string, used, limit, ratio float64) {
		softCh <- kind
	})
	if code, msg := q.Check("k-cost", ident, now); code != 0 {
		t.Fatalf("initial check should pass: %d %s", code, msg)
	}
	q.Record("k-cost", 0, 0, 0.6, now)
	if code, msg := q.Check("k-cost", ident, now); code != 0 {
		t.Fatalf("under daily cost budget should pass: %d %s", code, msg)
	}
	select {
	case kind := <-softCh:
		if kind != "daily_cost" {
			t.Fatalf("want daily_cost soft alert, got %q", kind)
		}
	case <-time.After(time.Second):
		t.Fatal("expected daily_cost soft limit hook")
	}
	q.Record("k-cost", 0, 0, 0.5, now)
	if code, _ := q.Check("k-cost", ident, now); code != http.StatusTooManyRequests {
		t.Fatalf("daily cost budget should reject after exceeding, got %d", code)
	}
	nextDay := now.Add(24 * time.Hour)
	if code, msg := q.Check("k-cost", ident, nextDay); code != 0 {
		t.Fatalf("next day should pass daily budget but monthly remains: %d %s", code, msg)
	}
	q.Record("k-cost", 0, 0, 0.95, nextDay)
	if code, _ := q.Check("k-cost", ident, nextDay); code != http.StatusTooManyRequests {
		t.Fatalf("monthly cost budget should reject, got %d", code)
	}
	// 月 token 预算：新项目仅启用 TokenBudgetMonthly，按预留-结算语义生效。
	identTok := gwauth.Identity{APIKeyID: "k-mtok", Project: "p-mtok"}
	q2, mr2 := newRedisQuota(t, map[string]config.ProjectQuotaConfig{"p-mtok": {TokenBudgetMonthly: 5}})
	for i := 0; i < 4; i++ {
		if code, msg := q2.Check("k-mtok", identTok, now); code != 0 {
			t.Fatalf("month check %d should pass: %d %s", i, code, msg)
		}
		q2.Record("k-mtok", 1, 0, 0, now)
	}
	if code, _ := q2.Check("k-mtok", identTok, now); code != http.StatusTooManyRequests {
		t.Fatalf("monthly token budget should reject, got %d", code)
	}
	if v, err := mr2.Get(monthKey("p-mtok", now.Format("2006-01"))); err != nil || v != "4" {
		t.Fatalf("monthly token counter = %q err=%v, want 4", v, err)
	}
}

// TestRedisCheckRollsBackRPMReservationOnLaterReject 回归：Key RPM 预留成功后，
// 若后续 TokenBudget / TPMLimit 检查拒绝，必须回滚已占用的 RPM 分钟桶名额。
func TestRedisCheckRollsBackRPMReservationOnLaterReject(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	ident := gwauth.Identity{APIKeyID: "k-rpm-rb", Project: "proj", RPMLimit: 2, TokenBudget: 1}
	q, mr := newRedisQuota(t, nil)
	if err := mr.Set(tokenPrefix+ident.APIKeyID, "1"); err != nil {
		t.Fatalf("seed token budget: %v", err)
	}
	rpmKey := minuteBucket(rpmPrefix, ident.APIKeyID, now)
	if code, _ := q.Check(ident.APIKeyID, ident, now); code != http.StatusTooManyRequests {
		t.Fatalf("exhausted token budget must reject after RPM reservation, got %d", code)
	}
	if v, err := mr.Get(rpmKey); err != nil || v != "0" {
		t.Fatalf("rejected request leaked RPM reservation: value=%q err=%v, want 0", v, err)
	}
	// 清除失效的 TokenBudget 计数后，两次 RPM 名额应全部可用，第三次才 429。
	mr.Del(tokenPrefix + ident.APIKeyID)
	for i := 0; i < 2; i++ {
		if code, msg := q.Check(ident.APIKeyID, ident, now); code != 0 {
			t.Fatalf("request %d should pass after rollback: code=%d msg=%q", i+1, code, msg)
		}
	}
	if code, _ := q.Check(ident.APIKeyID, ident, now); code != http.StatusTooManyRequests {
		t.Fatalf("third request should hit rpm limit, got %d", code)
	}
}
