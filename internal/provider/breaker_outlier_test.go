package provider

import (
	"testing"
	"time"
)

func TestBreakerErrorRateOutlierDetection(t *testing.T) {
	b := NewBreakerWithOptions(BreakerOptions{
		FailureThreshold:   10,
		OpenSeconds:        30,
		MinWindowRequests:  5,
		ErrorRateThreshold: 0.2,
		MaxEjectionPercent: 100,
	})
	now := time.Unix(2000, 0)
	b.now = func() time.Time { return now }
	b.RecordSuccess("p", "m") // window: 1 total, 0 failures
	for i := 0; i < 4; i++ {
		now = now.Add(time.Second)
		st := b.RecordFailure("p", "m")
		if i < 3 && st == BreakerOpen {
			t.Fatalf("consecutive failures below threshold and window not full; unexpected open at %d", i)
		}
	}
	// 5 条样本中 4 条失败（80% >= 20%），即使连续失败未达 10 也应打开
	if st := b.State("p", "m"); st != BreakerOpen {
		t.Fatalf("window error rate should open breaker, got %v", st)
	}
}

func TestBreakerRateLimitShortCooldown(t *testing.T) {
	b := NewBreakerWithOptions(BreakerOptions{
		FailureThreshold:         2,
		OpenSeconds:              60,
		RateLimitCooldownSeconds: 2,
		MaxEjectionPercent:       100,
	})
	now := time.Unix(3000, 0)
	b.now = func() time.Time { return now }
	if st := b.RecordFailureStatus("p", "m", 429); st == BreakerOpen {
		t.Fatal("single 429 should not open breaker before threshold")
	}
	if st := b.RecordFailureStatus("p", "m", 429); st != BreakerOpen {
		t.Fatalf("repeated 429 should open short cooldown, got %v", st)
	}
	now = now.Add(time.Second)
	if ok, _ := b.Allow("p", "m"); ok {
		t.Fatal("429 cooldown 2s should still reject after 1s")
	}
	now = now.Add(2 * time.Second)
	if ok, st := b.Allow("p", "m"); !ok || st != BreakerHalfOpen {
		t.Fatalf("429 short cooldown should expire within 3s, got ok=%v st=%v", ok, st)
	}
}

func TestBreakerExponentialBackoffOnHalfOpenFailure(t *testing.T) {
	b := NewBreakerWithOptions(BreakerOptions{
		FailureThreshold:   2,
		OpenSeconds:        30,
		MaxOpenSeconds:     300,
		MaxEjectionPercent: 100,
		ExponentialBackoff: true,
	})
	now := time.Unix(4000, 0)
	b.now = func() time.Time { return now }
	b.RecordFailure("p", "m")
	b.RecordFailure("p", "m") // open 30s (ejection #1)
	now = now.Add(31 * time.Second)
	if ok, st := b.Allow("p", "m"); !ok || st != BreakerHalfOpen {
		t.Fatalf("expected half-open probe, got ok=%v st=%v", ok, st)
	}
	b.RecordFailure("p", "m") // 半开失败：第二次驱逐退避 60s
	now = now.Add(31 * time.Second)
	if ok, _ := b.Allow("p", "m"); ok {
		t.Fatal("second ejection should back off 60s, still open after 31s")
	}
	now = now.Add(30 * time.Second)
	if ok, _ := b.Allow("p", "m"); !ok {
		t.Fatal("after 61s second ejection cooldown should expire")
	}
}

func TestBreakerMaxEjectionPercentKeepsUpstream(t *testing.T) {
	b := NewBreakerWithOptions(BreakerOptions{
		FailureThreshold:   2,
		OpenSeconds:        30,
		MaxEjectionPercent: 50,
	})
	now := time.Unix(5000, 0)
	b.now = func() time.Time { return now }
	// 两个 provider 属于同一模型：p1 达阈值打开，p2 不允许再被驱逐（最多 1/2=50%）
	if st := b.RecordFailure("p1", "m"); st == BreakerOpen {
		t.Fatal("p1 should stay closed after 1 failure")
	}
	if st := b.RecordFailure("p1", "m"); st != BreakerOpen {
		t.Fatalf("p1 should open after threshold, got %v", st)
	}
	b.RecordFailure("p2", "m")
	if st := b.RecordFailure("p2", "m"); st != BreakerClosed {
		t.Fatalf("p2 must not be ejected beyond 50%% max ejection, got %v", st)
	}
	if ok, st := b.Allow("p2", "m"); !ok || st != BreakerClosed {
		t.Fatalf("p2 must remain callable when ejection cap reached, got ok=%v st=%v", ok, st)
	}
}
