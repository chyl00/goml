package store

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"base/internal/model"
)

// TestConcurrentTransition 并发回写测试：10 goroutine 同时 Transition 同一 task，
// 断言只有 1 次成功、9 次 ErrIllegalTransition、task_event 表仅 1 行
func TestConcurrentTransition(t *testing.T) {
	st := setupTestDB(t)
	ctx := context.Background()

	// 提交一个任务
	task := &model.Task{
		ID:             "task-concurrent-test",
		Image:          "ubuntu:22.04",
		TimeoutSeconds: 600,
		BackoffLimit:   2,
		Submitter:      "test",
	}
	if _, err := st.Submit(ctx, task); err != nil {
		t.Fatalf("submit task: %v", err)
	}

	// 验证初始 phase = Pending
	got, err := st.Get(ctx, task.ID)
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if got.Phase != model.PhasePending {
		t.Fatalf("initial phase = %q, want Pending", got.Phase)
	}

	const N = 10
	var success int64
	var illegal int64
	var otherErr int64
	var wg sync.WaitGroup
	wg.Add(N)

	start := make(chan struct{})
	for i := 0; i < N; i++ {
		go func() {
			defer wg.Done()
			<-start // 同步起跑，减少调度延迟导致的串行化
			err := st.Transition(ctx, task.ID, model.PhasePending, model.PhaseRunning,
				fmt.Sprintf("concurrent transition #%d", i))
			switch {
			case err == nil:
				atomic.AddInt64(&success, 1)
			case err == ErrIllegalTransition:
				atomic.AddInt64(&illegal, 1)
			default:
				atomic.AddInt64(&otherErr, 1)
				t.Logf("unexpected error: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()

	if got := atomic.LoadInt64(&success); got != 1 {
		t.Errorf("success count = %d, want 1", got)
	}
	if got := atomic.LoadInt64(&illegal); got != N-1 {
		t.Errorf("illegal transition count = %d, want %d", got, N-1)
	}
	if got := atomic.LoadInt64(&otherErr); got != 0 {
		t.Errorf("unexpected error count = %d, want 0", got)
	}

	// 验证 task_event 表仅 1 行（只有成功的 Transition 写了事件）
	db := st.(*pgStore)
	var eventCount int
	err = db.db.QueryRowContext(ctx,
		`SELECT count(*) FROM task_event WHERE task_id = $1 AND from_phase = 'Pending' AND to_phase = 'Running'`,
		task.ID).Scan(&eventCount)
	if err != nil {
		t.Fatalf("count task_event: %v", err)
	}
	if eventCount != 1 {
		t.Errorf("task_event rows = %d, want 1 (only successful transition writes event)", eventCount)
	}

	// 验证最终 phase = Running
	final, err := st.Get(ctx, task.ID)
	if err != nil {
		t.Fatalf("get final task: %v", err)
	}
	if final.Phase != model.PhaseRunning {
		t.Errorf("final phase = %q, want Running", final.Phase)
	}
}

// TestConcurrentTransitionToTerminal 并发回写到终态：10 goroutine 同时 Transition Running → Succeeded
func TestConcurrentTransitionToTerminal(t *testing.T) {
	st := setupTestDB(t)
	ctx := context.Background()

	task := &model.Task{
		ID:             "task-terminal-test",
		Image:          "ubuntu:22.04",
		TimeoutSeconds: 600,
		BackoffLimit:   2,
		Submitter:      "test",
	}
	if _, err := st.Submit(ctx, task); err != nil {
		t.Fatalf("submit task: %v", err)
	}

	// 先推进到 Running
	if err := st.Transition(ctx, task.ID, model.PhasePending, model.PhaseRunning, "init"); err != nil {
		t.Fatalf("transition to running: %v", err)
	}

	const N = 10
	var success int64
	var illegal int64
	var wg sync.WaitGroup
	wg.Add(N)

	start := make(chan struct{})
	for i := 0; i < N; i++ {
		go func() {
			defer wg.Done()
			<-start
			err := st.Transition(ctx, task.ID, model.PhaseRunning, model.PhaseSucceeded,
				fmt.Sprintf("concurrent terminal #%d", i))
			switch {
			case err == nil:
				atomic.AddInt64(&success, 1)
			case err == ErrIllegalTransition:
				atomic.AddInt64(&illegal, 1)
			}
		}()
	}
	close(start)
	wg.Wait()

	if got := atomic.LoadInt64(&success); got != 1 {
		t.Errorf("success count = %d, want 1", got)
	}
	if got := atomic.LoadInt64(&illegal); got != N-1 {
		t.Errorf("illegal transition count = %d, want %d", got, N-1)
	}

	// 验证终态不可逆：再 Transition Succeeded → Running 应被拒
	if err := st.Transition(ctx, task.ID, model.PhaseSucceeded, model.PhaseRunning, "revive"); err == nil {
		t.Error("terminal phase transition should be rejected, got nil")
	} else if err != ErrIllegalTransition {
		t.Errorf("revive terminal: err = %v, want ErrIllegalTransition", err)
	}
}

// TestRetryTrainingJobAcceptsTerminalStates 验证 RetryTrainingJob 接受 Failed/Cancelled/TimedOut 三种终态。
// 回归：旧实现仅接受 Failed，Cancelled/TimedOut 任务无法手动重试（卡死）。
func TestRetryTrainingJobAcceptsTerminalStates(t *testing.T) {
	st := setupTestDB(t)
	ctx := context.Background()

	for _, fromPhase := range []string{"Failed", "Cancelled", "TimedOut"} {
		job := &model.TrainingJob{
			ID:             "retry-test-" + fromPhase,
			Phase:          model.PhaseFailed,
			ExperimentName: "test",
		}
		if err := st.CreateTrainingJob(ctx, job); err != nil {
			t.Fatalf("create %s: %v", fromPhase, err)
		}
		// 强制到目标终态
		if _, err := st.UpdateTrainingJobStatus(ctx, job.ID, model.Phase(fromPhase), "forced"); err != nil {
			t.Fatalf("force %s: %v", fromPhase, err)
		}
		if err := st.RetryTrainingJob(ctx, job.ID); err != nil {
			t.Errorf("retry %s job: %v, want nil", fromPhase, err)
		}
	}
}
