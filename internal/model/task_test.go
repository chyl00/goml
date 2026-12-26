package model

import "testing"

// IsValidTransition 表驱动测试：覆盖全部合法迁移与非法迁移（重构 store 时的行为守护基线）。
func TestIsValidTransition(t *testing.T) {
	cases := []struct {
		from, to Phase
		want     bool
	}{
		// Pending 合法迁移
		{PhasePending, PhaseRunning, true},
		{PhasePending, PhaseCancelled, true},
		{PhasePending, PhaseFailed, true},
		{PhasePending, PhaseTimedOut, true},
		// Pending 非法迁移
		{PhasePending, PhaseQueued, false},
		{PhasePending, PhaseBlocked, false},
		{PhasePending, PhaseSucceeded, false},
		// Queued 合法迁移
		{PhaseQueued, PhaseRunning, true},
		{PhaseQueued, PhaseCancelled, true},
		{PhaseQueued, PhaseFailed, true},
		{PhaseQueued, PhaseTimedOut, true},
		// Queued 非法迁移
		{PhaseQueued, PhasePending, false},
		{PhaseQueued, PhaseBlocked, false},
		{PhaseQueued, PhaseSucceeded, false},
		// Blocked 合法迁移
		{PhaseBlocked, PhaseQueued, true},
		{PhaseBlocked, PhaseRunning, true},
		{PhaseBlocked, PhaseCancelled, true},
		// Blocked 非法迁移
		{PhaseBlocked, PhaseSucceeded, false},
		{PhaseBlocked, PhaseFailed, false},
		{PhaseBlocked, PhaseTimedOut, false},
		// Running 合法迁移（终态）
		{PhaseRunning, PhaseSucceeded, true},
		{PhaseRunning, PhaseFailed, true},
		{PhaseRunning, PhaseTimedOut, true},
		{PhaseRunning, PhaseCancelled, true},
		// Running 非法迁移（终态不可逆）
		{PhaseRunning, PhasePending, false},
		{PhaseRunning, PhaseQueued, false},
		{PhaseRunning, PhaseBlocked, false},
		// 终态出发一律非法
		{PhaseSucceeded, PhaseRunning, false},
		{PhaseFailed, PhasePending, false},
		{PhaseCancelled, PhaseRunning, false},
		{PhaseTimedOut, PhaseRunning, false},
	}
	for _, c := range cases {
		if got := IsValidTransition(c.from, c.to); got != c.want {
			t.Errorf("IsValidTransition(%s→%s) = %v, want %v", c.from, c.to, got, c.want)
		}
	}
}

// IsTerminal 终态判定
func TestIsTerminal(t *testing.T) {
	for _, p := range []Phase{PhaseSucceeded, PhaseFailed, PhaseCancelled, PhaseTimedOut} {
		if !p.IsTerminal() {
			t.Errorf("Phase(%s).IsTerminal() = false, want true", p)
		}
	}
	for _, p := range []Phase{PhasePending, PhaseQueued, PhaseBlocked, PhaseRunning} {
		if p.IsTerminal() {
			t.Errorf("Phase(%s).IsTerminal() = true, want false", p)
		}
	}
}
