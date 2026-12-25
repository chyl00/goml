package gateway // 推理网关：请求/延迟统计（同时供自定义 HPA 读取最近窗口指标）

import (
	"sort"
	"sync"
	"time"
)

// Snapshot 单个模型的网关流量快照
type Snapshot struct {
	Model         string    `json:"model"`
	Inflight      int       `json:"inflight"`
	QueueDepth    int       `json:"queueDepth"`
	P95LatencyMs  float64   `json:"p95LatencyMs"`
	AvgTTFTMs     float64   `json:"avgTtftMs"`
	AvgTPOTMs     float64   `json:"avgTpotMs"`
	Requests      int64     `json:"requests"`
	Errors        int64     `json:"errors"`
	Tokens        int64     `json:"tokens"`
	LastRequestAt time.Time `json:"lastRequestAt,omitempty"`
}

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
}

// Stats 进程内滑动窗口统计（window 大小 200 条延迟样本）
type Stats struct {
	mu     sync.Mutex
	models map[string]*modelStat
}

func NewStats() *Stats {
	s := &Stats{models: map[string]*modelStat{}}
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

// janitor 清理 idle 模型条目：inflight/queueDepth 均为 0 且超过 5 分钟无请求
func (s *Stats) janitor() {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for model, m := range s.models {
		if m.inflight == 0 && m.queueDepth == 0 && m.lastRequestAt.Before(now.Add(-5*time.Minute)) {
			delete(s.models, model)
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
	m.lastRequestAt = time.Now()
	m.latenciesMs = appendBounded(m.latenciesMs, latencyMs, 200)
	if ttftMs > 0 {
		m.ttftsMs = appendBounded(m.ttftsMs, ttftMs, 200)
	}
	if tpotMs > 0 {
		m.tpotsMs = appendBounded(m.tpotsMs, tpotMs, 200)
	}
	return m.inflight
}

func appendBounded(in []float64, v float64, max int) []float64 {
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

func p95(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := append([]float64(nil), vals...)
	sort.Float64s(cp)
	idx := int(float64(len(cp)-1) * 0.95)
	return cp[idx]
}

// Snapshot 返回单模型快照
func (s *Stats) Snapshot(model string) (Snapshot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.models[model]
	if !ok {
		return Snapshot{Model: model}, false
	}
	return Snapshot{
		Model:         model,
		Inflight:      m.inflight,
		QueueDepth:    m.queueDepth,
		P95LatencyMs:  p95(m.latenciesMs),
		AvgTTFTMs:     avg(m.ttftsMs),
		AvgTPOTMs:     avg(m.tpotsMs),
		Requests:      m.requests,
		Errors:        m.errors,
		Tokens:        m.tokens,
		LastRequestAt: m.lastRequestAt,
	}, true
}

// SnapshotAll 返回全部模型快照（API / 监控展示）
func (s *Stats) SnapshotAll() map[string]Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]Snapshot, len(s.models))
	for model, m := range s.models {
		out[model] = Snapshot{
			Model:         model,
			Inflight:      m.inflight,
			QueueDepth:    m.queueDepth,
			P95LatencyMs:  p95(m.latenciesMs),
			AvgTTFTMs:     avg(m.ttftsMs),
			AvgTPOTMs:     avg(m.tpotsMs),
			Requests:      m.requests,
			Errors:        m.errors,
			Tokens:        m.tokens,
			LastRequestAt: m.lastRequestAt,
		}
	}
	return out
}
