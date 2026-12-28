package stats

import (
	"math"
	"testing"
)

func TestSnapshotPercentilesErrorRateAndQPS(t *testing.T) {
	s := &Stats{models: map[string]*modelStat{}, providers: map[string]*providerStat{}}
	for i := 0; i < 10; i++ {
		lat := float64((i + 1) * 100)
		status := 200
		if i < 2 {
			status = 502 // 2/10 = 20% 错误率
		}
		s.Finish("m", lat, lat/2, lat/10, status, 1, 1)
	}
	snap, ok := s.Snapshot("m")
	if !ok {
		t.Fatal("snapshot should exist")
	}
	if math.Abs(snap.P50LatencyMs-550) > 1e-6 || math.Abs(snap.P95LatencyMs-955) > 1e-6 || math.Abs(snap.P99LatencyMs-991) > 1e-6 {
		t.Fatalf("unexpected latency percentiles: p50=%v p95=%v p99=%v", snap.P50LatencyMs, snap.P95LatencyMs, snap.P99LatencyMs)
	}
	if math.Abs(snap.ErrorRate-0.2) > 1e-9 {
		t.Fatalf("error rate=%v, want 0.2", snap.ErrorRate)
	}
	if math.Abs(snap.P95TTFTMs-477.5) > 1e-6 || math.Abs(snap.P95TPOTMs-95.5) > 1e-6 {
		t.Fatalf("unexpected ttft/tpot p95: %v / %v", snap.P95TTFTMs, snap.P95TPOTMs)
	}
	if snap.QPS <= 0 {
		t.Fatalf("just-finished requests should produce positive QPS, got %v", snap.QPS)
	}
}

func TestProviderLatencyEWMA(t *testing.T) {
	s := &Stats{models: map[string]*modelStat{}, providers: map[string]*providerStat{}}
	s.ObserveProvider("m", "p1", 100, true)
	s.ObserveProvider("m", "p1", 200, true)
	got, ok := s.ProviderLatency("m", "p1")
	if !ok || math.Abs(got-130) > 1e-9 { // 0.7*100 + 0.3*200 = 130
		t.Fatalf("ewma latency = %v ok=%v, want 130", got, ok)
	}
	if _, ok := s.ProviderLatency("m", "missing"); ok {
		t.Fatal("missing provider should not have latency sample")
	}
}
