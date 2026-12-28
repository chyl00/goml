package integration

import (
	"testing"

	"base/internal/model"
)

// TestSubmitAndGet 验证提交 → 查询链路
func TestSubmitAndGet(t *testing.T) {
	if integrationStore == nil {
		t.Skip("integration store not initialized (no TEST_PG_DSN)")
	}

	spec := &model.Task{ID: "integ-test-001", Image: "test-image:latest"}
	if _, err := integrationStore.Submit(integrationCtx, spec); err != nil {
		t.Fatalf("submit: %v", err)
	}

	got, err := integrationStore.Get(integrationCtx, "integ-test-001")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.ID != "integ-test-001" {
		t.Errorf("id = %s, want integ-test-001", got.ID)
	}
	if got.Phase != model.PhaseQueued {
		t.Errorf("phase = %s, want %s", got.Phase, model.PhaseQueued)
	}
}

// TestTransition 验证状态机迁移
func TestTransition(t *testing.T) {
	if integrationStore == nil {
		t.Skip("integration store not initialized")
	}

	spec := &model.Task{ID: "integ-test-002", Image: "test:latest"}
	if _, err := integrationStore.Submit(integrationCtx, spec); err != nil {
		t.Fatalf("submit: %v", err)
	}
	if err := integrationStore.Transition(integrationCtx, "integ-test-002", model.PhaseQueued, model.PhaseRunning, "started"); err != nil {
		t.Fatalf("transition queued→running: %v", err)
	}
	if err := integrationStore.Transition(integrationCtx, "integ-test-002", model.PhaseRunning, model.PhaseSucceeded, "done"); err != nil {
		t.Fatalf("transition running→succeeded: %v", err)
	}
}

// TestSubmitIdempotent 验证提交幂等（ON CONFLICT DO NOTHING）
func TestSubmitIdempotent(t *testing.T) {
	if integrationStore == nil {
		t.Skip("integration store not initialized")
	}

	spec := &model.Task{ID: "integ-idem-001", Image: "idem:latest"}
	if _, err := integrationStore.Submit(integrationCtx, spec); err != nil {
		t.Fatalf("first submit: %v", err)
	}
	if _, err := integrationStore.Submit(integrationCtx, spec); err != nil {
		t.Errorf("idempotent submit failed: %v", err)
	}
}

// TestCancelledTerminal 验证终态不可迁移
func TestCancelledTerminal(t *testing.T) {
	if integrationStore == nil {
		t.Skip("integration store not initialized")
	}

	spec := &model.Task{ID: "integ-term-001", Image: "term:latest"}
	if _, err := integrationStore.Submit(integrationCtx, spec); err != nil {
		t.Fatalf("submit: %v", err)
	}
	if err := integrationStore.Transition(integrationCtx, "integ-term-001", model.PhaseQueued, model.PhaseCancelled, "cancelled"); err != nil {
		t.Fatalf("transition to cancelled: %v", err)
	}
	if err := integrationStore.Transition(integrationCtx, "integ-term-001", model.PhaseCancelled, model.PhaseRunning, "should fail"); err == nil {
		t.Error("terminal → running should fail")
	}
}
