package gateway

import (
	"context"
	"time"

	"base/internal/metrics"
)

func (g *Gateway) acquire(ctx context.Context, modelName string, limit int) (func(), bool) {
	if limit <= 0 {
		limit = g.cfg.DefaultMaxConcurrency
	}
	if limit <= 0 {
		limit = 8
	}
	g.limMu.Lock()
	if g.limiter == nil {
		g.limiter = map[string]chan struct{}{}
	}
	ch := g.limiter[modelName]
	if ch == nil || (cap(ch) != limit && len(ch) == 0) {
		ch = make(chan struct{}, limit)
		g.limiter[modelName] = ch
	}
	g.limMu.Unlock()

	// 快速路径：有空位直接获取
	select {
	case ch <- struct{}{}:
		return func() { <-ch }, true
	default:
	}
	qd := g.stats.QueueInc(modelName)
	metrics.SetInferenceQueueDepth(modelName, qd)
	defer func() {
		qd := g.stats.QueueDec(modelName)
		metrics.SetInferenceQueueDepth(modelName, qd)
	}()
	wait := time.Duration(g.cfg.QueueTimeoutMs) * time.Millisecond
	if wait <= 0 {
		wait = 2 * time.Second
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case ch <- struct{}{}:
		return func() { <-ch }, true
	case <-timer.C:
		return nil, false
	case <-ctx.Done():
		// 客户端断开/超时后立即放弃排队，避免占住等待名额（审计 P2）
		return nil, false
	}
}

// allowModelRPM 模型级 RPM 限流（优先 Redis 原子分钟桶，多副本一致；Redis 不可用时降级内存滑动窗口）。
// 模型目录中的 rateLimitRpm 是可执行上限，而非仅展示字段；0 表示未配置、跳过。
func (g *Gateway) allowModelRPM(modelName string, rpm int, now time.Time) bool {
	return g.quota.AllowModelRequest(modelName, rpm, now)
}
