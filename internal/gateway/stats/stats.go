package stats

import (
	"math"
	"sort"
	"sync"
	"time"

	"base/internal/ports"
)

// Snapshot 单个模型的网关流量快照（类型别名：定义位于 internal/ports）。
type Snapshot = ports.StatsSnapshot

type modelStat struct {
	inflight      int
	queueDepth    int
	requests      int64
	errors        int64
	tokens        int64
	latenciesMs   []float64
	ttftsMs       []float64
	tpotsMs       []float64
	lastRequestAt time.Time
	requestTimes  []time.Time
}

type providerStat struct {
	ewmaMs    float64
	samples   int
	lastSeen  time.Time
	lastError time.Time
}

// Stats 进程内滑动窗口统计（window 大小 200 条延迟样本；另维护 provider 维度 EWMA 供路由选优）
type Stats struct {
	mu        sync.Mutex
	models    map[string]*modelStat
	providers map[string]*providerStat
}

func NewStats() *Stats {
	s := &Stats{models: map[string]*modelStat{}, providers: map[string]*providerStat{}}
	go s.janitorLoop()
	return s
}

// janitorLoop 定期触发清理（每 5 分钟）
func (s *Stats) janitorLoop() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		s.janitor()
	}
}

// janitor 清理 idle 模型/厂商条目：inflight/queueDepth 均为 0 且超过 5 分钟无请求
func (s *Stats) janitor() {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for model, m := range s.models {
		if m.inflight == 0 && m.queueDepth == 0 && m.lastRequestAt.Before(now.Add(-5*time.Minute)) {
			delete(s.models, model)
		}
	}
	for key, p := range s.providers {
		if p.lastSeen.Before(now.Add(-5 * time.Minute)) {
			delete(s.providers, key)
		}
	}
}

func (s *Stats) get(model string) *modelStat {
	m := s.models[model]
	if m == nil {
		m = &modelStat{}
		s.models[model] = m
	}
	return m
}

func (s *Stats) Begin(model string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.get(model)
	m.inflight++
	return m.inflight
}

func (s *Stats) QueueInc(model string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.get(model)
	m.queueDepth++
	return m.queueDepth
}

func (s *Stats) QueueDec(model string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.get(model)
	if m.queueDepth > 0 {
		m.queueDepth--
	}
	return m.queueDepth
}

// Finish 记录一次请求完成结果并返回当前 inflight
func (s *Stats) Finish(model string, latencyMs, ttftMs, tpotMs float64, status, promptTokens, completionTokens int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.get(model)
	if m.inflight > 0 {
		m.inflight--
	}
	m.requests++
	if status >= 400 || status == 0 {
		m.errors++
	}
	m.tokens += int64(promptTokens + completionTokens)
	now := time.Now()
	m.lastRequestAt = now
	m.requestTimes = appendBoundedTimes(m.requestTimes, now, 1000)
	m.latenciesMs = appendBounded(m.latenciesMs, latencyMs, 200)
	if ttftMs > 0 {
		m.ttftsMs = appendBounded(m.ttftsMs, ttftMs, 200)
	}
	if tpotMs > 0 {
		m.tpotsMs = appendBounded(m.tpotsMs, tpotMs, 200)
	}
	return m.inflight
}

// ObserveProvider 记录 provider+model 维度延迟 EWMA（仅成功请求参与选优，避免故障抖动主导路由）。
func (s *Stats) ObserveProvider(model, provider string, latencyMs float64, success bool) {
	if provider == "" || provider == "cache" || model == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.providers == nil {
		s.providers = map[string]*providerStat{}
	}
	key := model + "|" + provider
	p := s.providers[key]
	if p == nil {
		p = &providerStat{}
		s.providers[key] = p
	}
	now := time.Now()
	p.lastSeen = now
	if !success {
		p.lastError = now
		return
	}
	p.samples++
	if p.ewmaMs <= 0 {
		p.ewmaMs = latencyMs
	} else {
		// α=0.3：兼顾近期变化与稳定性
		p.ewmaMs = 0.7*p.ewmaMs + 0.3*latencyMs
	}
}

// ProviderLatency 返回 provider+model 的近期 EWMA 延迟（毫秒）与是否有样本。
func (s *Stats) ProviderLatency(model, provider string) (float64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.providers[model+"|"+provider]
	if p == nil || p.samples == 0 {
		return 0, false
	}
	return p.ewmaMs, true
}

func appendBounded(in []float64, v float64, max int) []float64 {
	if v < 0 {
		v = 0
	}
	in = append(in, v)
	if len(in) > max {
		in = in[len(in)-max:]
	}
	return in
}

func appendBoundedTimes(in []time.Time, v time.Time, max int) []time.Time {
	in = append(in, v)
	if len(in) > max {
		in = in[len(in)-max:]
	}
	return in
}

func avg(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	sum := 0.0
	for _, v := range vals {
		sum += v
	}
	return sum / float64(len(vals))
}

// percentile 返回升序样本的第 p 分位（p 范围 0-1；线性插值，等价于 NumPy 默认 percentile）。
func percentile(vals []float64, p float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	if p <= 0 {
		p = 0
	}
	if p >= 1 {
		p = 1
	}
	cp := append([]float64(nil), vals...)
	sort.Float64s(cp)
	pos := p * float64(len(cp)-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	frac := pos - float64(lo)
	return cp[lo] + (cp[hi]-cp[lo])*frac
}

func qps(times []time.Time, now time.Time) float64 {
	if len(times) == 0 {
		return 0
	}
	cutoff := now.Add(-10 * time.Second)
	n := 0
	for i := len(times) - 1; i >= 0; i-- {
		if times[i].Before(cutoff) {
			break
		}
		n++
	}
	return float64(n) / 10.0
}

func snapshotFromModel(model string, m *modelStat, now time.Time) Snapshot {
	var errRate float64
	if m.requests > 0 {
		errRate = float64(m.errors) / float64(m.requests)
	}
	return Snapshot{
		Model:         model,
		Inflight:      m.inflight,
		QueueDepth:    m.queueDepth,
		P50LatencyMs:  percentile(m.latenciesMs, 0.50),
		P95LatencyMs:  percentile(m.latenciesMs, 0.95),
		P99LatencyMs:  percentile(m.latenciesMs, 0.99),
		AvgTTFTMs:     avg(m.ttftsMs),
		P95TTFTMs:     percentile(m.ttftsMs, 0.95),
		AvgTPOTMs:     avg(m.tpotsMs),
		P95TPOTMs:     percentile(m.tpotsMs, 0.95),
		ErrorRate:     errRate,
		QPS:           qps(m.requestTimes, now),
		Requests:      m.requests,
		Errors:        m.errors,
		Tokens:        m.tokens,
		LastRequestAt: m.lastRequestAt,
	}
}

// Snapshot 返回单模型快照（P50/P95/P99、TTFT/TPOT 分位、错误率、近 10s QPS）。
func (s *Stats) Snapshot(model string) (Snapshot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.models[model]
	if !ok {
		return Snapshot{Model: model}, false
	}
	return snapshotFromModel(model, m, time.Now()), true
}

// SnapshotAll 返回全部模型快照（API / 监控展示）
func (s *Stats) SnapshotAll() map[string]Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]Snapshot, len(s.models))
	now := time.Now()
	for model, m := range s.models {
		out[model] = snapshotFromModel(model, m, now)
	}
	return out
}
