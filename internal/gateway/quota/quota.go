// Package quota 实现配额管理：RPM/TPM/Token 预算与项目日预算。
// 双后端：Redis 可用时走原子 Lua 脚本（多副本共享计数，上线多副本前的一致性基线），
// Redis 不可用时降级回进程内存（单副本语义，fail-open 保可用性）。
package quota

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"base/internal/config"
	"base/internal/gateway/auth"

	"github.com/redis/go-redis/v9"
)

// key 前缀：配额键与限流键命名空间隔离，便于运维排查与批量清理
const (
	rpmPrefix       = "quota:rpm:"        // API Key RPM 分钟桶
	tpmPrefix       = "quota:tpm:"        // API Key TPM 分钟桶
	tokenPrefix     = "quota:tokens:"     // API Key 累计 token（生命周期预算）
	dayPrefix       = "quota:day:"        // 项目日 token 预算（按天分桶）
	monthPrefix     = "quota:month:"      // 项目月 token 预算（按月分桶）
	costDayPrefix   = "quota:cost:day:"   // 项目日成本预算
	costMonthPrefix = "quota:cost:month:" // 项目月成本预算
	modelRPMPrefix  = "quota:modelrpm:"   // 模型级 RPM 分钟桶（多副本共享）
	keyTTL          = 120 * time.Second   // 分钟桶 TTL（窗口 60s + 60s 余量）
	dayTTLBuffer    = 60 * time.Second    // 日桶过期余量（跨秒边界保护）
)

type tokenEvent struct {
	at     time.Time
	tokens int
}

type quotaState struct {
	rpmEvents   []time.Time
	tpmEvents   []tokenEvent
	tokensUsed  int64
	costUsed    float64
	lastSeen    time.Time
	project     string // 项目级配额聚合用
	rpmLimit    int    // identity 限额缓存（Redis 模式下 Record 结算 TPM/预算用）
	tpmLimit    int
	tokenBudget int64
}

// projectQuotaState 项目级配额状态（日/月 token 预算 + 日/月成本预算 + TPM 窗口）
type projectQuotaState struct {
	day       string
	month     string
	tokens    int64
	monthToks int64
	costDay   float64
	costMonth float64
	tpmEvents []tokenEvent
}

// reserveScript 原子预留：GET 当前计数，n < limit 才 INCR 并刷新 TTL，返回 1 表示预留成功。
// 用于 RPM 请求位与项目日预算预留位（防并发突破）。
var reserveScript = redis.NewScript(`
local n = tonumber(redis.call("GET", KEYS[1]) or "0")
if n >= tonumber(ARGV[1]) then return 0 end
redis.call("INCR", KEYS[1])
redis.call("PEXPIRE", KEYS[1], ARGV[2])
return 1
`)

// chargeScript 结算：INCRBY 实际用量并刷新 TTL（0 = 不设置过期，生命周期预算）。
var chargeScript = redis.NewScript(`
redis.call("INCRBY", KEYS[1], ARGV[1])
if tonumber(ARGV[2]) > 0 then redis.call("PEXPIRE", KEYS[1], ARGV[2]) end
return redis.call("GET", KEYS[1])
`)

// chargeFloatScript 成本预算结算：INCRBYFLOAT 累加成本并刷新 TTL（0 = 不设置过期）。
var chargeFloatScript = redis.NewScript(`
redis.call("INCRBYFLOAT", KEYS[1], ARGV[1])
if tonumber(ARGV[2]) > 0 then redis.call("PEXPIRE", KEYS[1], ARGV[2]) end
return redis.call("GET", KEYS[1])
`)

// settleDayScript 项目日预算结算：撤销 Check 时预留的 1，加回实际用量。
var settleDayScript = redis.NewScript(`
redis.call("DECRBY", KEYS[1], 1)
redis.call("INCRBY", KEYS[1], ARGV[1])
redis.call("PEXPIRE", KEYS[1], ARGV[2])
return redis.call("GET", KEYS[1])
`)

// Manager 配额管理器：Redis 原子后端 + 内存降级后端（同一 API）。
type Manager struct {
	mu       sync.Mutex
	states   map[string]*quotaState // 内存降级后端（Redis 不可用时生效）
	projects map[string]*projectQuotaState
	limits   map[string]config.ProjectQuotaConfig
	cli      *redis.Client // nil = 内存模式
	degraded bool          // Redis 调用失败后置位：持续降级内存路径，直到重新注入客户端

	// 模型级 RPM 内存降级窗口（Redis 不可用时生效）
	modelRPM map[string][]time.Time

	softMu       sync.Mutex
	softNotified map[string]bool
	softHook     func(project, kind string, used, limit, ratio float64)
}

// New 创建配额管理器（limits 为 project → 配额配置；cli 为 nil 时退化为单副本内存计数）。
func New(limits map[string]config.ProjectQuotaConfig, cli *redis.Client) *Manager {
	return &Manager{
		states:       map[string]*quotaState{},
		projects:     map[string]*projectQuotaState{},
		limits:       limits,
		cli:          cli,
		modelRPM:     map[string][]time.Time{},
		softNotified: map[string]bool{},
	}
}

// SetSoftLimitHook 注册预算软限告警回调（达到 SoftLimitRatio 时按项目/类型/周期去重触发一次）。
func (q *Manager) SetSoftLimitHook(fn func(project, kind string, used, limit, ratio float64)) {
	q.softMu.Lock()
	q.softHook = fn
	q.softMu.Unlock()
}

// maybeNotifySoft 触发一次软限回调（按项目+类型+周期去重，回调异步执行避免阻塞请求路径）。
func (q *Manager) maybeNotifySoft(project, kind string, used, limit, ratio float64, period string) {
	if limit <= 0 || ratio <= 0 || used < limit*ratio {
		return
	}
	key := project + "|" + kind + "|" + period
	q.softMu.Lock()
	if q.softNotified == nil {
		q.softNotified = map[string]bool{}
	}
	if q.softNotified[key] {
		q.softMu.Unlock()
		return
	}
	q.softNotified[key] = true
	hook := q.softHook
	q.softMu.Unlock()
	if hook != nil {
		go hook(project, kind, used, limit, used/limit)
	}
}

// SetRedis 运行时注入 Redis 客户端（bootstrap 在 redisx.New 成功后调用；重新注入即恢复 Redis 路径）
func (q *Manager) SetRedis(cli *redis.Client) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.cli = cli
	q.degraded = false
}

func (q *Manager) state(id string) *quotaState {
	st := q.states[id]
	if st == nil {
		st = &quotaState{}
		q.states[id] = st
	}
	return st
}

// markDegraded 标记 Redis 故障：后续请求持续走内存降级（fail-open 保可用性）
func (q *Manager) markDegraded() {
	q.mu.Lock()
	q.degraded = true
	q.mu.Unlock()
}

// redisOK 报告 Redis 后端是否可用（不可用或已降级时走内存路径，fail-open 保可用性）
func (q *Manager) redisOK() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.cli != nil && !q.degraded
}

// minuteBucket 计算分钟桶 key（固定窗口：窗口起点 unix 分钟数）。
func minuteBucket(prefix, id string, now time.Time) string {
	return prefix + id + ":" + strconv.FormatInt(now.Unix()/60, 10)
}

// dayKey 计算项目日预算 key（按天分桶，跨天自动重置）。
func dayKey(project, day string) string {
	return dayPrefix + project + ":" + day
}

// monthKey 计算项目月预算 key（按月分桶，跨月自动重置）。
func monthKey(project, month string) string {
	return monthPrefix + project + ":" + month
}

// dayTTL 返回日 key 应设置的过期时长（距次日 0 点 + 余量）。
func dayTTL(now time.Time) time.Duration {
	next := time.Date(now.Year(), now.Month(), now.Day(), 24, 0, 0, 0, now.Location())
	return next.Sub(now) + dayTTLBuffer
}

// monthTTL 返回月 key 应设置的过期时长（距下月 1 日 0 点 + 余量）。
func monthTTL(now time.Time) time.Duration {
	next := time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, now.Location())
	return next.Sub(now) + dayTTLBuffer
}

func effectiveSoftRatio(limit config.ProjectQuotaConfig) float64 {
	if limit.SoftLimitRatio > 0 && limit.SoftLimitRatio < 1 {
		return limit.SoftLimitRatio
	}
	return 0.8
}

// Check 请求前检查 RPM / TPM / Token / 成本预算；返回状态码（0=通过，429=限流）与错误信息
// 项目级日/月预算：Redis 模式 Check 时原子预留 1 token（防并发突破），Record 时结算实际值
func (q *Manager) Check(id string, ident auth.Identity, now time.Time) (int, string) {
	if id == "" {
		return 0, ""
	}
	if !q.redisOK() {
		return q.checkMemory(id, ident, now)
	}
	if status, msg := q.checkRedis(id, ident, now); status != 0 || q.redisOK() {
		return status, msg
	}
	// Redis 调用中途故障：降级内存路径（fail-open，已预留的 Redis 位随 TTL 过期自动消失）
	return q.checkMemory(id, ident, now)
}

// checkRedis Redis 原子后端检查：项目成本/月预算/日预算预留 → TPM → Key RPM/预算/TPM。
// 任一后续检查拒绝时通过 defer 统一回滚已预留的日/月 token 位与 Key RPM 请求位，避免失败请求泄漏配额。
func (q *Manager) checkRedis(id string, ident auth.Identity, now time.Time) (status int, msg string) {
	limit, hasProjectLimit := q.limits[ident.Project]
	day := now.Format("2006-01-02")
	month := now.Format("2006-01")
	var reservedDay, reservedMonth, reservedRPM bool
	success := false
	defer func() {
		if success {
			return
		}
		if reservedDay {
			q.rollbackKey(dayKey(ident.Project, day), dayTTL(now))
		}
		if reservedMonth {
			q.rollbackKey(monthKey(ident.Project, month), monthTTL(now))
		}
		if reservedRPM {
			q.rollbackKey(minuteBucket(rpmPrefix, id, now), keyTTL)
		}
	}()
	if hasProjectLimit {
		soft := effectiveSoftRatio(limit)
		// 成本预算先读后判（成本在 Record 结算时累加，不在 Check 预留）
		if limit.CostBudgetDaily > 0 {
			used, err := q.cli.Get(context.Background(), costDayPrefix+ident.Project+":"+day).Float64()
			if err != nil && !errors.Is(err, redis.Nil) {
				q.markDegraded()
				return 0, ""
			}
			if used >= limit.CostBudgetDaily {
				return http.StatusTooManyRequests, "project " + ident.Project + " daily cost budget exhausted"
			}
			q.maybeNotifySoft(ident.Project, "daily_cost", used, limit.CostBudgetDaily, soft, day)
		}
		if limit.CostBudgetMonthly > 0 {
			used, err := q.cli.Get(context.Background(), costMonthPrefix+ident.Project+":"+month).Float64()
			if err != nil && !errors.Is(err, redis.Nil) {
				q.markDegraded()
				return 0, ""
			}
			if used >= limit.CostBudgetMonthly {
				return http.StatusTooManyRequests, "project " + ident.Project + " monthly cost budget exhausted"
			}
			q.maybeNotifySoft(ident.Project, "monthly_cost", used, limit.CostBudgetMonthly, soft, month)
		}
		if limit.TokenBudgetDaily > 0 {
			// 预留语义：tokens+1 >= budget 等价 tokens >= budget-1，用 budget-1 作为预留阈值
			threshold := limit.TokenBudgetDaily - 1
			ok, err := reserveScript.Run(context.Background(), q.cli,
				[]string{dayKey(ident.Project, day)}, threshold, dayTTL(now).Milliseconds()).Int64()
			if err != nil {
				q.markDegraded()
				return 0, "" // 触发上层降级
			}
			if ok == 0 {
				return http.StatusTooManyRequests, "project " + ident.Project + " daily token budget exhausted"
			}
			reservedDay = true
			if used, err := q.cli.Get(context.Background(), dayKey(ident.Project, day)).Int64(); err == nil {
				q.maybeNotifySoft(ident.Project, "daily_token", float64(used), float64(limit.TokenBudgetDaily), soft, day)
			}
		}
		if limit.TokenBudgetMonthly > 0 {
			threshold := limit.TokenBudgetMonthly - 1
			ok, err := reserveScript.Run(context.Background(), q.cli,
				[]string{monthKey(ident.Project, month)}, threshold, monthTTL(now).Milliseconds()).Int64()
			if err != nil {
				q.markDegraded()
				return 0, ""
			}
			if ok == 0 {
				return http.StatusTooManyRequests, "project " + ident.Project + " monthly token budget exhausted"
			}
			reservedMonth = true
			if used, err := q.cli.Get(context.Background(), monthKey(ident.Project, month)).Int64(); err == nil {
				q.maybeNotifySoft(ident.Project, "monthly_token", float64(used), float64(limit.TokenBudgetMonthly), soft, month)
			}
		}
		if limit.TPMLimit > 0 {
			used, err := q.cli.Get(context.Background(), minuteBucket(tpmPrefix, ident.Project, now)).Int64()
			if err != nil && !errors.Is(err, redis.Nil) {
				q.markDegraded()
				return 0, "" // 触发上层降级
			}
			if int(used) >= limit.TPMLimit {
				return http.StatusTooManyRequests, "project " + ident.Project + " tpm limit exceeded"
			}
		}
	}
	if ident.RPMLimit > 0 {
		ok, err := reserveScript.Run(context.Background(), q.cli,
			[]string{minuteBucket(rpmPrefix, id, now)}, ident.RPMLimit, keyTTL.Milliseconds()).Int64()
		if err != nil {
			q.markDegraded()
			return 0, "" // 触发上层降级
		}
		if ok == 0 {
			return http.StatusTooManyRequests, "api key rpm limit exceeded"
		}
		reservedRPM = true
	}
	if ident.TokenBudget > 0 {
		used, err := q.cli.Get(context.Background(), tokenPrefix+id).Int64()
		if err != nil && !errors.Is(err, redis.Nil) {
			q.markDegraded()
			return 0, "" // 触发上层降级
		}
		if used >= ident.TokenBudget {
			return http.StatusTooManyRequests, "api key token budget exhausted"
		}
	}
	if ident.TPMLimit > 0 {
		used, err := q.cli.Get(context.Background(), minuteBucket(tpmPrefix, id, now)).Int64()
		if err != nil && !errors.Is(err, redis.Nil) {
			q.markDegraded()
			return 0, "" // 触发上层降级
		}
		if int(used) >= ident.TPMLimit {
			return http.StatusTooManyRequests, "api key tpm limit exceeded"
		}
	}
	success = true
	q.cacheIdentityLimits(id, ident) // 缓存限额供 Record 结算
	return 0, ""
}

// rollbackKey 撤销一次 1 token 预留（检查后续项失败时回滚，公平计费）。
func (q *Manager) rollbackKey(key string, ttl time.Duration) {
	_ = settleDayScript.Run(context.Background(), q.cli, []string{key}, 0, ttl.Milliseconds()).Err()
}

// AllowModelRequest 模型级 RPM 限流（Redis 原子分钟桶；Redis 不可用时降级内存滑动窗口）。
func (q *Manager) AllowModelRequest(modelName string, rpm int, now time.Time) bool {
	if rpm <= 0 {
		return true
	}
	if q.redisOK() {
		ok, err := reserveScript.Run(context.Background(), q.cli,
			[]string{minuteBucket(modelRPMPrefix, modelName, now)}, rpm, keyTTL.Milliseconds()).Int64()
		if err == nil {
			return ok == 1
		}
		q.markDegraded()
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.modelRPM == nil {
		q.modelRPM = map[string][]time.Time{}
	}
	cutoff := now.Add(-time.Minute)
	events := q.modelRPM[modelName]
	kept := events[:0]
	for _, t := range events {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= rpm {
		q.modelRPM[modelName] = kept
		return false
	}
	q.modelRPM[modelName] = append(kept, now)
	return true
}

// Record 记录一次请求的 token/成本占用，并记入 RPM/TPM 窗口与项目级日/月预算
// Redis 模式：token 预算/TPM/项目预算全部原子结算；RPM 已在 Check 时预留
func (q *Manager) Record(id string, promptTokens, completionTokens int, cost float64, now time.Time) {
	if id == "" {
		return
	}
	total := promptTokens + completionTokens
	if !q.redisOK() {
		q.recordMemory(id, total, cost, now)
		return
	}
	ident, cached := q.lookupIdentity(id)
	if total > 0 {
		if cached && ident.TokenBudget > 0 {
			_, _ = chargeScript.Run(context.Background(), q.cli,
				[]string{tokenPrefix + id}, total, 0).Int64()
		}
		if cached && ident.TPMLimit > 0 {
			_, _ = chargeScript.Run(context.Background(), q.cli,
				[]string{minuteBucket(tpmPrefix, id, now)}, total, keyTTL.Milliseconds()).Int64()
		}
	}
	if cached && ident.Project != "" {
		if limit, ok := q.limits[ident.Project]; ok {
			day := now.Format("2006-01-02")
			month := now.Format("2006-01")
			if limit.TokenBudgetDaily > 0 {
				_, _ = settleDayScript.Run(context.Background(), q.cli,
					[]string{dayKey(ident.Project, day)}, total, dayTTL(now).Milliseconds()).Int64()
			}
			if limit.TokenBudgetMonthly > 0 {
				_, _ = settleDayScript.Run(context.Background(), q.cli,
					[]string{monthKey(ident.Project, month)}, total, monthTTL(now).Milliseconds()).Int64()
			}
			if cost > 0 {
				if limit.CostBudgetDaily > 0 {
					_, _ = chargeFloatScript.Run(context.Background(), q.cli,
						[]string{costDayPrefix + ident.Project + ":" + day}, cost, dayTTL(now).Milliseconds()).Float64()
				}
				if limit.CostBudgetMonthly > 0 {
					_, _ = chargeFloatScript.Run(context.Background(), q.cli,
						[]string{costMonthPrefix + ident.Project + ":" + month}, cost, monthTTL(now).Milliseconds()).Float64()
				}
			}
		}
	}
	// 进程内成本观测（Redis 模式仅作本地快照，不参与预算判定）
	q.mu.Lock()
	st := q.state(id)
	st.costUsed += cost
	q.mu.Unlock()
}

// lookupIdentity 从内存缓存取 API Key 的限额（Check 时写入；Redis 模式下 Record 结算用）
func (q *Manager) lookupIdentity(id string) (auth.Identity, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	st := q.states[id]
	if st == nil {
		return auth.Identity{}, false
	}
	return auth.Identity{Project: st.project, RPMLimit: st.rpmLimit, TPMLimit: st.tpmLimit, TokenBudget: st.tokenBudget}, true
}

// cacheIdentityLimits 把 Check 阶段已知的限额写入内存缓存（Redis 模式 Record 结算时读取）
func (q *Manager) cacheIdentityLimits(id string, ident auth.Identity) {
	q.mu.Lock()
	defer q.mu.Unlock()
	st := q.state(id)
	st.project = ident.Project
	st.rpmLimit = ident.RPMLimit
	st.tpmLimit = ident.TPMLimit
	st.tokenBudget = ident.TokenBudget
	st.lastSeen = time.Now()
}

// recordMemory 内存降级路径记账（与旧版语义一致，并计入月 token/日成本/月成本）。
func (q *Manager) recordMemory(id string, total int, cost float64, now time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	st := q.state(id)
	st.tokensUsed += int64(total)
	st.costUsed += cost
	if total > 0 {
		st.tpmEvents = append(st.tpmEvents, tokenEvent{at: now, tokens: total})
	}
	st.lastSeen = now
	if st.project != "" {
		day := now.Format("2006-01-02")
		month := now.Format("2006-01")
		ps := q.projects[st.project]
		if ps == nil {
			ps = &projectQuotaState{day: day, month: month}
			q.projects[st.project] = ps
		}
		if ps.day != day {
			ps.day = day
			ps.tokens = 0
			ps.costDay = 0
			ps.tpmEvents = nil
		}
		if ps.month != month {
			ps.month = month
			ps.monthToks = 0
			ps.costMonth = 0
		}
		ps.tokens += int64(total)
		ps.monthToks += int64(total)
		ps.costDay += cost
		ps.costMonth += cost
		if total > 0 {
			ps.tpmEvents = append(ps.tpmEvents, tokenEvent{at: now, tokens: total})
		}
	}
}

// rollbackProjectMemoryLocked 撤销内存路径下 Check 阶段对项目预算的 1 token 预留。
func (q *Manager) rollbackProjectMemoryLocked(ident auth.Identity, now time.Time) {
	limit, ok := q.limits[ident.Project]
	if !ok {
		return
	}
	ps := q.projects[ident.Project]
	if ps == nil || ps.day != now.Format("2006-01-02") {
		return
	}
	if limit.TokenBudgetDaily > 0 && ps.tokens > 0 {
		ps.tokens--
	}
	if limit.TokenBudgetMonthly > 0 && ps.monthToks > 0 {
		ps.monthToks--
	}
}

// checkMemory 内存降级路径检查（旧版语义：滑动窗口 + 预扣预留）
func (q *Manager) checkMemory(id string, ident auth.Identity, now time.Time) (int, string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	// lazy cleanup：仅删除零用量状态（有累计用量的不删，防止日预算被重置绕过）
	for k, st := range q.states {
		if st.tokensUsed == 0 && st.costUsed == 0 && len(st.tpmEvents) == 0 && now.Sub(st.lastSeen) > 5*time.Minute {
			delete(q.states, k)
		}
	}
	st := q.state(id)
	st.lastSeen = now
	// 内联限额缓存（调用方已持 q.mu，cacheIdentityLimits 会重复加锁导致死锁）
	st.project = ident.Project
	st.rpmLimit = ident.RPMLimit
	st.tpmLimit = ident.TPMLimit
	st.tokenBudget = ident.TokenBudget
	if status, msg := q.checkProjectQuotaMemory(ident, now); status != 0 {
		return status, msg
	}
	passed := false
	defer func() {
		if !passed {
			q.rollbackProjectMemoryLocked(ident, now)
		}
	}()
	cutoff := now.Add(-time.Minute)
	// 清理过期窗口
	rpm := st.rpmEvents[:0]
	for _, t := range st.rpmEvents {
		if t.After(cutoff) {
			rpm = append(rpm, t)
		}
	}
	st.rpmEvents = rpm
	tpm := st.tpmEvents[:0]
	for _, e := range st.tpmEvents {
		if e.at.After(cutoff) {
			tpm = append(tpm, e)
		}
	}
	st.tpmEvents = tpm
	if ident.RPMLimit > 0 && len(st.rpmEvents) >= ident.RPMLimit {
		return http.StatusTooManyRequests, "api key rpm limit exceeded"
	}
	if ident.TokenBudget > 0 && st.tokensUsed >= ident.TokenBudget {
		return http.StatusTooManyRequests, "api key token budget exhausted"
	}
	if ident.TPMLimit > 0 {
		used := 0
		for _, e := range st.tpmEvents {
			used += e.tokens
		}
		if used >= ident.TPMLimit {
			return http.StatusTooManyRequests, "api key tpm limit exceeded"
		}
	}
	passed = true
	return 0, ""
}

// checkProjectQuotaMemory 项目级配额检查（内存降级路径：日/月 token、日/月成本、TPM、软限告警）
func (q *Manager) checkProjectQuotaMemory(ident auth.Identity, now time.Time) (int, string) {
	limit, ok := q.limits[ident.Project]
	if !ok || (limit.TokenBudgetDaily <= 0 && limit.TokenBudgetMonthly <= 0 &&
		limit.CostBudgetDaily <= 0 && limit.CostBudgetMonthly <= 0 && limit.TPMLimit <= 0) {
		return 0, ""
	}
	day := now.Format("2006-01-02")
	month := now.Format("2006-01")
	ps := q.projects[ident.Project]
	if ps == nil {
		ps = &projectQuotaState{day: day, month: month}
		q.projects[ident.Project] = ps
	}
	if ps.day != day {
		ps.day = day
		ps.tokens = 0
		ps.costDay = 0
		ps.tpmEvents = nil
	}
	if ps.month != month {
		ps.month = month
		ps.monthToks = 0
		ps.costMonth = 0
	}
	soft := effectiveSoftRatio(limit)
	if limit.CostBudgetDaily > 0 {
		if ps.costDay >= limit.CostBudgetDaily {
			return http.StatusTooManyRequests, "project " + ident.Project + " daily cost budget exhausted"
		}
		q.maybeNotifySoft(ident.Project, "daily_cost", ps.costDay, limit.CostBudgetDaily, soft, day)
	}
	if limit.CostBudgetMonthly > 0 {
		if ps.costMonth >= limit.CostBudgetMonthly {
			return http.StatusTooManyRequests, "project " + ident.Project + " monthly cost budget exhausted"
		}
		q.maybeNotifySoft(ident.Project, "monthly_cost", ps.costMonth, limit.CostBudgetMonthly, soft, month)
	}
	if limit.TokenBudgetDaily > 0 {
		if ps.tokens+1 >= limit.TokenBudgetDaily {
			return http.StatusTooManyRequests, "project " + ident.Project + " daily token budget exhausted"
		}
		q.maybeNotifySoft(ident.Project, "daily_token", float64(ps.tokens), float64(limit.TokenBudgetDaily), soft, day)
	}
	if limit.TokenBudgetMonthly > 0 {
		if ps.monthToks+1 >= limit.TokenBudgetMonthly {
			return http.StatusTooManyRequests, "project " + ident.Project + " monthly token budget exhausted"
		}
		q.maybeNotifySoft(ident.Project, "monthly_token", float64(ps.monthToks), float64(limit.TokenBudgetMonthly), soft, month)
	}
	if limit.TPMLimit > 0 {
		cutoff := now.Add(-time.Minute)
		tpm := ps.tpmEvents[:0]
		for _, e := range ps.tpmEvents {
			if e.at.After(cutoff) {
				tpm = append(tpm, e)
			}
		}
		ps.tpmEvents = tpm
		used := 0
		for _, e := range ps.tpmEvents {
			used += e.tokens
		}
		if used >= limit.TPMLimit {
			return http.StatusTooManyRequests, "project " + ident.Project + " tpm limit exceeded"
		}
	}
	// 预扣 1 token 预留（防并发突破日/月预算）
	if limit.TokenBudgetDaily > 0 {
		ps.tokens++
	}
	if limit.TokenBudgetMonthly > 0 {
		ps.monthToks++
	}
	return 0, ""
}

// AllowRequest 预留请求配额（Redis 模式 Check 内已原子预留 RPM 位；内存模式追加时间戳）
func (q *Manager) AllowRequest(id string, ident auth.Identity, now time.Time) (int, string) {
	status, msg := q.Check(id, ident, now)
	if status != 0 {
		return status, msg
	}
	if id != "" && !q.redisOK() {
		q.mu.Lock()
		st := q.state(id)
		st.rpmEvents = append(st.rpmEvents, now)
		st.lastSeen = now
		q.mu.Unlock()
	}
	return 0, ""
}

// UsageSnapshot 配额状态观测（Redis 模式读累计 token；内存模式读内存态）
func (q *Manager) UsageSnapshot(id string) (tokens int64, cost float64) {
	if q.redisOK() {
		if n, err := q.cli.Get(context.Background(), tokenPrefix+id).Int64(); err == nil {
			return n, 0
		}
		return 0, 0
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	st := q.states[id]
	if st == nil {
		return 0, 0
	}
	return st.tokensUsed, st.costUsed
}
