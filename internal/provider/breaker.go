package provider

import (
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
	openedUntil   time.Time
	probeInFlight bool
}

// Breaker 按 provider+model 维度统计连续失败并熔断，打开超时后半开探测
type Breaker struct {
	mu               sync.Mutex
	entries          map[string]*breakerEntry
	failureThreshold int
	openDuration     time.Duration
	now              func() time.Time
}

// NewBreaker 创建熔断器（threshold<=0 默认 3，openSeconds<=0 默认 15）
func NewBreaker(threshold, openSeconds int) *Breaker {
	if threshold <= 0 {
		threshold = 3
	}
	if openSeconds <= 0 {
		openSeconds = 15
	}
	return &Breaker{
		entries:          map[string]*breakerEntry{},
		failureThreshold: threshold,
		openDuration:     time.Duration(openSeconds) * time.Second,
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

// RecordSuccess 成功：关闭熔断并清零失败计数
func (b *Breaker) RecordSuccess(provider, model string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.entry(breakerKey(provider, model))
	e.state = BreakerClosed
	e.failures = 0
	e.probeInFlight = false
}

// RecordFailure 失败：连续失败达阈值打开熔断；半开探测失败立即重新打开
func (b *Breaker) RecordFailure(provider, model string) BreakerState {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.entry(breakerKey(provider, model))
	e.failures++
	e.probeInFlight = false
	if e.state == BreakerHalfOpen || e.failures >= b.failureThreshold {
		e.state = BreakerOpen
		e.openedUntil = b.now().Add(b.openDuration)
	}
	return e.state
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
