package gateway // 灰度自动门禁：Canary 窗口错误率/平均延迟超阈值时自动回滚（权重归零 + 冷却期）

import (
	"strconv"
	"sync"
	"time"

	"base/internal/config"
)

type canaryWindow struct {
	requests       int
	errors         int
	totalLatencyMs float64
}

type canaryGuard struct {
	mu              sync.Mutex
	enabled         bool
	minRequests     int
	maxErrorRate    float64
	maxAvgLatencyMs float64
	cooldown        time.Duration
	now             func() time.Time
	windows         map[string]*canaryWindow
	disabledUntil   map[string]time.Time
}

func newCanaryGuard(cfg config.GatewayConfig) *canaryGuard {
	minReq := cfg.CanaryMinRequests
	if minReq <= 0 {
		minReq = 5
	}
	maxErr := cfg.CanaryMaxErrorRate
	if maxErr <= 0 {
		maxErr = 0.5
	}
	cooldownSec := cfg.CanaryCooldownSeconds
	if cooldownSec <= 0 {
		cooldownSec = 60
	}
	return &canaryGuard{
		enabled:         cfg.CanaryAutoRollback,
		minRequests:     minReq,
		maxErrorRate:    maxErr,
		maxAvgLatencyMs: cfg.CanaryMaxAvgLatencyMs,
		cooldown:        time.Duration(cooldownSec) * time.Second,
		now:             time.Now,
		windows:         map[string]*canaryWindow{},
		disabledUntil:   map[string]time.Time{},
	}
}

func canaryKey(model, provider string) string { return model + "|" + provider }

// IsDisabled 查询某 Canary 路由是否处于自动回滚冷却期
func (c *canaryGuard) IsDisabled(model, provider string) bool {
	if c == nil || !c.enabled {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	key := canaryKey(model, provider)
	until, ok := c.disabledUntil[key]
	if !ok {
		return false
	}
	if !c.now().Before(until) {
		delete(c.disabledUntil, key)
		delete(c.windows, key)
		return false
	}
	return true
}

// Record 记录一条 Canary 请求结果；达到最小样本且错误率/延迟超阈值时触发回滚
func (c *canaryGuard) Record(model, provider string, success bool, latencyMs float64) (bool, string) {
	if c == nil || !c.enabled {
		return false, ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	key := canaryKey(model, provider)
	w := c.windows[key]
	if w == nil {
		w = &canaryWindow{}
		c.windows[key] = w
	}
	w.requests++
	if !success {
		w.errors++
	}
	w.totalLatencyMs += latencyMs
	// 窗口过大时重置，防止 requests/errors/totalLatencyMs 无限增长
	if w.requests > c.minRequests*10 {
		w.requests = 0
		w.errors = 0
		w.totalLatencyMs = 0
	}
	if w.requests < c.minRequests {
		return false, ""
	}
	errRate := float64(w.errors) / float64(w.requests)
	avgLat := w.totalLatencyMs / float64(w.requests)
	if errRate > c.maxErrorRate {
		reason := "canary error rate exceeded: " + formatFloat(errRate) + " > " + formatFloat(c.maxErrorRate)
		c.rollbackLocked(key)
		return true, reason
	}
	if c.maxAvgLatencyMs > 0 && avgLat > c.maxAvgLatencyMs {
		reason := "canary avg latency exceeded: " + formatFloat(avgLat) + "ms > " + formatFloat(c.maxAvgLatencyMs) + "ms"
		c.rollbackLocked(key)
		return true, reason
	}
	return false, ""
}

func (c *canaryGuard) rollbackLocked(key string) {
	c.disabledUntil[key] = c.now().Add(c.cooldown)
	delete(c.windows, key)
}

// Reset 手动恢复 Canary 路由（冷却期解除）
func (c *canaryGuard) Reset(model, provider string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	key := canaryKey(model, provider)
	delete(c.disabledUntil, key)
	delete(c.windows, key)
}

// WindowStats 查询某 Canary 路由的当前窗口统计（请求数/错误数/错误率/平均延迟）
func (c *canaryGuard) WindowStats(model, provider string) (requests, errors int, errRate, avgLatencyMs float64) {
	if c == nil {
		return 0, 0, 0, 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	w := c.windows[canaryKey(model, provider)]
	if w == nil {
		return 0, 0, 0, 0
	}
	requests = w.requests
	errors = w.errors
	if requests > 0 {
		errRate = float64(errors) / float64(requests)
		avgLatencyMs = w.totalLatencyMs / float64(requests)
	}
	return requests, errors, errRate, avgLatencyMs
}

func formatFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', 3, 64)
}
