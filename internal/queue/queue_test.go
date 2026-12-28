package queue

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

// TestPushPopFIFO 回归：入队-出队 FIFO 语义（LPUSH 头插 + BRPOP 尾取）。
func TestPushPopFIFO(t *testing.T) {
	mr := miniredis.RunT(t)
	q := New(redis.NewClient(&redis.Options{Addr: mr.Addr()}))
	ctx := context.Background()

	for _, id := range []string{"t1", "t2", "t3"} {
		if err := q.Push(ctx, id); err != nil {
			t.Fatalf("push %s: %v", id, err)
		}
	}
	if n, _ := q.Len(ctx); n != 3 {
		t.Fatalf("queue depth = %d, want 3", n)
	}
	// BRPOP 尾取 → 先进先出
	for _, want := range []string{"t1", "t2", "t3"} {
		got, err := q.Pop(ctx, 100*time.Millisecond)
		if err != nil {
			t.Fatalf("pop: %v", err)
		}
		if got != want {
			t.Fatalf("pop = %q, want %q (FIFO)", got, want)
		}
	}
	if n, _ := q.Len(ctx); n != 0 {
		t.Fatalf("queue depth after drain = %d, want 0", n)
	}
}

// TestPushDedup 回归：同一 taskID 未消费前重复入队被去重（P2-04 重复消息防护）。
func TestPushDedup(t *testing.T) {
	mr := miniredis.RunT(t)
	q := New(redis.NewClient(&redis.Options{Addr: mr.Addr()}))
	ctx := context.Background()

	if err := q.Push(ctx, "t1"); err != nil {
		t.Fatalf("first push: %v", err)
	}
	if err := q.Push(ctx, "t1"); err != nil {
		t.Fatalf("second push: %v", err)
	}
	if n, _ := q.Len(ctx); n != 1 {
		t.Fatalf("dedup failed: depth = %d, want 1", n)
	}
	// 出队后去重标记移除，允许失败重试再次入队
	if got, _ := q.Pop(ctx, 100*time.Millisecond); got != "t1" {
		t.Fatalf("pop = %q, want t1", got)
	}
	if err := q.Push(ctx, "t1"); err != nil {
		t.Fatalf("re-push after pop: %v", err)
	}
	if n, _ := q.Len(ctx); n != 1 {
		t.Fatalf("re-push after pop should enqueue again: depth = %d", n)
	}
}

// TestPopTimeoutEmpty 回归：空队列 BRPOP 超时返回空串非错误。
func TestPopTimeoutEmpty(t *testing.T) {
	mr := miniredis.RunT(t)
	q := New(redis.NewClient(&redis.Options{Addr: mr.Addr()}))
	got, err := q.Pop(context.Background(), 50*time.Millisecond)
	if err != nil {
		t.Fatalf("timeout pop should not error: %v", err)
	}
	if got != "" {
		t.Fatalf("timeout pop = %q, want empty", got)
	}
}

// TestNilClientDegrade 回归：nil 客户端 Push/Pop 报错由上层降级（本地开发无 Redis 形态）。
func TestNilClientDegrade(t *testing.T) {
	q := New(nil)
	if err := q.Push(context.Background(), "t1"); err == nil {
		t.Fatal("push with nil client should error")
	}
	if _, err := q.Len(context.Background()); err == nil {
		t.Fatal("len with nil client should error")
	}
	if _, err := q.Pop(context.Background(), time.Millisecond); err == nil {
		t.Fatal("pop with nil client should error")
	}
}
