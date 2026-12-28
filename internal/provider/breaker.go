package provider

import (
	"strings"
	"sync"
	"time"
)

// BreakerState 熔断状态
type BreakerState string

const (
	BreakerClosed   BreakerState = "closed"
	BreakerOpen     BreakerState = "open"
	BreakerHalfOpen BreakerState = "half_open"
)

type breakerEntry struct {
	state         BreakerState
	failures      int
	rateLimited   int
	ejections     int
	openedUntil   time.Time
	probeInFlight bool
	// 统计型异常检测：最近一个窗口内的总请求与失败数
	windowStart    time.Time
	windowTotal    int
	windowFailures int
}

// BreakerOptions 熔断/异常检测参数（零值使用默认值）。
type BreakerOptions struct {
	FailureThreshold         int
	OpenSeconds              int
	MaxOpenSeconds           int
	WindowSeconds            int
	MinWindowRequests        int
	ErrorRateThreshold       float64
	MaxEjectionPercent       int
	RateLimitCooldownSeconds int
	ExponentialBackoff       bool
}

// Breaker 按 provider+model 维度统计失败并熔断，打开超时后半开探测。
// 支持：连续失败阈值、滑窗错误率异常检测、429 短冷却、指数退避与最大驱逐比例保护。
type Breaker struct {
	mu               sync.Mutex
	entries          map[string]*breakerEntry
	failureThreshold int
	openDuration     time.Duration
	maxOpenDuration  time.Duration
	window           time.Duration
	minWindowReqs    int
	errorRate        float64
	maxEjectionPct   int
	rateLimitCool    time.Duration
	expBackoff       bool
	now              func() time.Time
}

// NewBreaker 创建熔断器（threshold<=0 默认 3，openSeconds<=0 默认 15）。
// 保持旧行为：仅连续失败触发，无错误率/驱逐比例/指数退避。
func NewBreaker(threshold, openSeconds int) *Breaker {
	b := NewBreakerWithOptions(BreakerOptions{
		FailureThreshold:   threshold,
		OpenSeconds:        openSeconds,
		MaxEjectionPercent: 100,
	})
	// 旧构造器禁用滑窗错误率触发，避免改变历史调用方语义
	b.errorRate = 1.1
	b.expBackoff = false
	return b
}

// NewBreakerWithOptions 创建带异常检测能力的熔断器。
func NewBreakerWithOptions(opts BreakerOptions) *Breaker {
	threshold := opts.FailureThreshold
	if threshold <= 0 {
		threshold = 3
	}
	openSeconds := opts.OpenSeconds
	if openSeconds <= 0 {
		openSeconds = 15
	}
	maxOpenSeconds := opts.MaxOpenSeconds
	if maxOpenSeconds <= 0 {
		maxOpenSeconds = 300
	}
	windowSeconds := opts.WindowSeconds
	if windowSeconds <= 0 {
		windowSeconds = 30
	}
	minWindow := opts.MinWindowRequests
	if minWindow <= 0 {
		minWindow = 10
	}
	errRate := opts.ErrorRateThreshold
	if errRate <= 0 {
		errRate = 0.2
	}
	maxEject := opts.MaxEjectionPercent
	if maxEject <= 0 || maxEject > 100 {
		maxEject = 50
	}
	rateLimitCooldown := opts.RateLimitCooldownSeconds
	if rateLimitCooldown <= 0 {
		rateLimitCooldown = 5
	}
	if rateLimitCooldown > openSeconds {
		rateLimitCooldown = openSeconds
	}
	return &Breaker{
		entries:          map[string]*breakerEntry{},
		failureThreshold: threshold,
		openDuration:     time.Duration(openSeconds) * time.Second,
		maxOpenDuration:  time.Duration(maxOpenSeconds) * time.Second,
		window:           time.Duration(windowSeconds) * time.Second,
		minWindowReqs:    minWindow,
		errorRate:        errRate,
		maxEjectionPct:   maxEject,
		rateLimitCool:    time.Duration(rateLimitCooldown) * time.Second,
		expBackoff:       opts.ExponentialBackoff,
		now:              time.Now,
	}
}

func breakerKey(provider, model string) string { return provider + "|" + model }

func (b *Breaker) entry(key string) *breakerEntry {
	e := b.entries[key]
	if e == nil {
		e = &breakerEntry{state: BreakerClosed}
		b.entries[key] = e
	}
	return e
}

// countModelEntriesLocked 统计同一模型的已登记 provider 数与当前 open 数（用于最大驱逐比例保护）。
func (b *Breaker) countModelEntriesLocked(model string) (total, open int) {
	suffix := "|" + model
	for k, e := range b.entries {
		if !strings.HasSuffix(k, suffix) {
			continue
		}
		total++
		if e.state == BreakerOpen {
			open++
		}
	}
	return total, open
}

// canEjectLocked 判断是否允许再驱逐该 provider（多上游时保留至少 (1-maxEjectionPct) 的可用上游）。
func (b *Breaker) canEjectLocked(key, model string) bool {
	if b.maxEjectionPct >= 100 {
		return true
	}
	total, open := b.countModelEntriesLocked(model)
	if total <= 1 {
		return true
	}
	limit := total * b.maxEjectionPct / 100
	if limit < 1 {
		limit = 1
	}
	return open < limit
}

func (b *Breaker) advanceWindowLocked(e *breakerEntry, now time.Time) {
	if e.windowStart.IsZero() || now.Sub(e.windowStart) > b.window {
		e.windowStart = now
		e.windowTotal = 0
		e.windowFailures = 0
	}
}

// Allow 请求前检查是否允许调用（open 且未到半开时间则拒绝）
func (b *Breaker) Allow(provider, model string) (bool, BreakerState) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.entry(breakerKey(provider, model))
	now := b.now()
	switch e.state {
	case BreakerOpen:
		if now.Before(e.openedUntil) {
			return false, BreakerOpen
		}
		e.state = BreakerHalfOpen
		e.probeInFlight = false
		fallthrough
	case BreakerHalfOpen:
		if e.probeInFlight {
			return false, BreakerHalfOpen // 只放行一个探测请求
		}
		e.probeInFlight = true
		return true, BreakerHalfOpen
	default:
		return true, BreakerClosed
	}
}

// RecordSuccess 成功：关闭熔断并清零失败计数与退避次数。
func (b *Breaker) RecordSuccess(provider, model string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.entry(breakerKey(provider, model))
	now := b.now()
	b.advanceWindowLocked(e, now)
	e.windowTotal++
	e.state = BreakerClosed
	e.failures = 0
	e.rateLimited = 0
	e.ejections = 0
	e.probeInFlight = false
}

// RecordFailure 失败（网络错误/5xx）：连续失败达阈值、滑窗错误率超阈值或半开探测失败时打开熔断。
func (b *Breaker) RecordFailure(provider, model string) BreakerState {
	b.mu.Lock()
	defer b.mu.Unlock()
	key := breakerKey(provider, model)
	e := b.entry(key)
	now := b.now()
	b.advanceWindowLocked(e, now)
	e.failures++
	e.windowTotal++
	e.windowFailures++
	e.probeInFlight = false
	shouldOpen := e.state == BreakerHalfOpen || e.failures >= b.failureThreshold ||
		(e.windowTotal >= b.minWindowReqs && float64(e.windowFailures)/float64(e.windowTotal) >= b.errorRate)
	if shouldOpen {
		b.openLocked(key, model, e, now, false)
	}
	return e.state
}

// RecordFailureStatus 按上游状态码记录失败：429 走短冷却限流熔断，其余沿用 5xx/网络失败路径。
func (b *Breaker) RecordFailureStatus(provider, model string, status int) BreakerState {
	if status != 429 {
		return b.RecordFailure(provider, model)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	key := breakerKey(provider, model)
	e := b.entry(key)
	now := b.now()
	e.probeInFlight = false
	e.rateLimited++
	if e.rateLimited < b.failureThreshold && e.state != BreakerHalfOpen {
		return e.state
	}
	b.openLocked(key, model, e, now, true)
	return e.state
}

func (b *Breaker) openLocked(key, model string, e *breakerEntry, now time.Time, rateLimited bool) {
	if !b.canEjectLocked(key, model) {
		// 达到最大驱逐比例：保持 closed，避免把全部上游同时剔除；清零连续失败允许下一轮重试。
		if !rateLimited {
			e.failures = 0
		}
		return
	}
	cooldown := b.openDuration
	if rateLimited {
		cooldown = b.rateLimitCool
	} else if b.expBackoff && e.ejections > 0 {
		shift := e.ejections
		if shift > 5 {
			shift = 5
		}
		cooldown = b.openDuration * time.Duration(1<<shift)
		if cooldown > b.maxOpenDuration {
			cooldown = b.maxOpenDuration
		}
	}
	if !rateLimited {
		e.ejections++
	}
	e.state = BreakerOpen
	e.openedUntil = now.Add(cooldown)
}

// RecordAbort 客户端断连等"请求未真正完成"场景：复位半开探测标记但不计失败。
// 若不调用，probeInFlight 永远为 true，Allow 恒拒绝，该 provider+model 被永久熔断
// 直到进程重启（janitor 只清理 closed 条目）。
func (b *Breaker) RecordAbort(provider, model string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.entry(breakerKey(provider, model))
	e.probeInFlight = false
}

// State 查询当前状态（用于指标观测）
func (b *Breaker) State(provider, model string) BreakerState {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.entries[breakerKey(provider, model)]
	if e == nil {
		return BreakerClosed
	}
	if e.state == BreakerOpen && !b.now().Before(e.openedUntil) {
		return BreakerHalfOpen
	}
	return e.state
}

// StartJanitor 启动后台清理 goroutine：每 5 分钟清理 idle（closed 且无探测在途）的条目
func (b *Breaker) StartJanitor() {
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			b.janitor()
		}
	}()
}

// janitor 清理 idle 条目：closed 状态且无探测在途的熔断记录可安全删除
func (b *Breaker) janitor() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for k, e := range b.entries {
		if e.state == BreakerClosed && !e.probeInFlight {
			delete(b.entries, k)
		}
	}
}
