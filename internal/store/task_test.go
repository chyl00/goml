package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // pgx 驱动注册到 database/sql
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"base/internal/model"
)

// setupTestDB 用 testcontainers-go 起 PostgreSQL，跑全部 migrations，返回 store
func setupTestDB(t *testing.T) Store {
	t.Helper()
	ctx := context.Background()

	req := testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "postgres:16-alpine",
			ExposedPorts: []string{"5432/tcp"},
			Env: map[string]string{
				"POSTGRES_USER":     "postgres",
				"POSTGRES_PASSWORD": "postgres",
				"POSTGRES_DB":       "compute",
			},
			WaitingFor: wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(30 * time.Second),
		},
		Started: true,
	}
	container, err := testcontainers.GenericContainer(ctx, req)
	if err != nil {
		t.Fatalf("start postgres container: %v", err)
	}
	t.Cleanup(func() {
		_ = container.Terminate(ctx)
	})

	host, err := container.Host(ctx)
	if err != nil {
		t.Fatalf("container host: %v", err)
	}
	port, err := container.MappedPort(ctx, "5432")
	if err != nil {
		t.Fatalf("mapped port: %v", err)
	}

	dsn := fmt.Sprintf("postgres://postgres:postgres@%s:%s/compute?sslmode=disable", host, port.Port())
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	if err := db.Ping(); err != nil {
		// 容器日志已就绪但 DB 连接可能尚未可用，重试 5 次
		var pingErr error
		for i := 0; i < 5; i++ {
			time.Sleep(2 * time.Second)
			if pingErr = db.Ping(); pingErr == nil {
				break
			}
		}
		if pingErr != nil {
			t.Fatalf("ping db after retries: %v", pingErr)
		}
	}

	// 跑 migrations（按文件名排序执行）
	migrationsDir := "../../migrations"
	entries, err := os.ReadDir(migrationsDir)
	if err != nil {
		t.Fatalf("read migrations dir: %v", err)
	}
	for _, e := range entries {
		if filepath.Ext(e.Name()) != ".sql" {
			continue
		}
		path := filepath.Join(migrationsDir, e.Name())
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read migration %s: %v", e.Name(), err)
		}
		if _, err := db.ExecContext(ctx, string(content)); err != nil {
			t.Fatalf("run migration %s: %v", e.Name(), err)
		}
	}

	return New(db)
}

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
	if err := st.Submit(ctx, task); err != nil {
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
	if err := st.Submit(ctx, task); err != nil {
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
