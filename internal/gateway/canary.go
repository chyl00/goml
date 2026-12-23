package gateway // 灰度自动门禁：Canary 窗口错误率/平均延迟超阈值时自动回滚（权重归零 + 冷却期）

import (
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

func formatFloat(v float64) string {
	return trimFloat(v)
}

func trimFloat(v float64) string {
	// 简单两/三位小数格式化，避免额外依赖
	neg := v < 0
	if neg {
		v = -v
	}
	scaled := int64(v*1000 + 0.5)
	whole := scaled / 1000
	frac := scaled % 1000
	out := ""
	if whole == 0 {
		out += "0"
	} else {
		for whole > 0 {
			out = string(rune('0'+whole%10)) + out
			whole /= 10
		}
	}
	if frac > 0 {
		out += "."
		digits := ""
		for i := 0; i < 3; i++ {
			digits = string(rune('0'+frac%10)) + digits
			frac /= 10
		}
		out += digits
	}
	if neg {
		out = "-" + out
	}
	return out
}
