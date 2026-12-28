package store

import (
	"context"
	"testing"

	"base/internal/model"
)

// TestSubmitComputesInitialPhaseAtomically 验证初始 phase 在 INSERT 事务内一次算好：
// 依赖未满足 → Blocked；依赖已满足且有并发组 → Queued；无依赖无并发组 → Pending。
// 回归：此前 Submit 先写 Pending，再由 logic 二次 UPDATE，期间可能被 dispatch 兜底扫描提前下发。
func TestSubmitComputesInitialPhaseAtomically(t *testing.T) {
	st := setupTestDB(t)
	ctx := context.Background()

	base := func(id string) *model.Task {
		return &model.Task{
			ID:             id,
			Image:          "ubuntu:22.04",
			TimeoutSeconds: 600,
			BackoffLimit:   2,
			Submitter:      "test-phase",
		}
	}

	// 1) 依赖未满足（上游仍在 Pending）→ 直接以 Blocked 落库
	upstream := base("phase-test-upstream-pending")
	if _, err := st.Submit(ctx, upstream); err != nil {
		t.Fatalf("submit upstream: %v", err)
	}
	blocked := base("phase-test-blocked")
	blocked.DependsOn = []string{upstream.ID}
	if _, err := st.Submit(ctx, blocked); err != nil {
		t.Fatalf("submit blocked child: %v", err)
	}
	got, err := st.Get(ctx, blocked.ID)
	if err != nil {
		t.Fatalf("get blocked child: %v", err)
	}
	if got.Phase != model.PhaseBlocked {
		t.Fatalf("dependency-unmet phase = %q, want Blocked", got.Phase)
	}

	// 2) 无依赖 + 有并发组 → 直接以 Queued 落库
	queued := base("phase-test-queued")
	queued.ConcurrencyGroup = "gpu"
	if _, err := st.Submit(ctx, queued); err != nil {
		t.Fatalf("submit queued: %v", err)
	}
	got, err = st.Get(ctx, queued.ID)
	if err != nil {
		t.Fatalf("get queued task: %v", err)
	}
	if got.Phase != model.PhaseQueued {
		t.Fatalf("concurrency-group phase = %q, want Queued", got.Phase)
	}

	// 3) 依赖已 Succeeded + 有并发组 → Queued；无并发组 → Pending
	done := base("phase-test-upstream-done")
	if _, err := st.Submit(ctx, done); err != nil {
		t.Fatalf("submit done upstream: %v", err)
	}
	if err := st.Transition(ctx, done.ID, model.PhasePending, model.PhaseRunning, "test running"); err != nil {
		t.Fatalf("transition upstream running: %v", err)
	}
	if err := st.Transition(ctx, done.ID, model.PhaseRunning, model.PhaseSucceeded, "test done"); err != nil {
		t.Fatalf("transition upstream succeeded: %v", err)
	}

	readyQueued := base("phase-test-ready-queued")
	readyQueued.DependsOn = []string{done.ID}
	readyQueued.ConcurrencyGroup = "gpu"
	if _, err := st.Submit(ctx, readyQueued); err != nil {
		t.Fatalf("submit ready queued: %v", err)
	}
	got, err = st.Get(ctx, readyQueued.ID)
	if err != nil {
		t.Fatalf("get ready queued: %v", err)
	}
	if got.Phase != model.PhaseQueued {
		t.Fatalf("satisfied-dep concurrency phase = %q, want Queued", got.Phase)
	}

	ready := base("phase-test-ready-pending")
	ready.DependsOn = []string{done.ID}
	if _, err := st.Submit(ctx, ready); err != nil {
		t.Fatalf("submit ready pending: %v", err)
	}
	got, err = st.Get(ctx, ready.ID)
	if err != nil {
		t.Fatalf("get ready pending: %v", err)
	}
	if got.Phase != model.PhasePending {
		t.Fatalf("satisfied-dep no-concurrency phase = %q, want Pending", got.Phase)
	}
}
