// Package tests Redis 集成测试：验证队列消费、并发限流、幂等缓存（阶段 3）。
// 运行：go test ./tests/ -run Redis -v -count=1
// Redis 不可用时自动跳过（与 PG 测试同样的降级策略）。
package tests

import (
	"context" // 操作上下文
	"fmt"     // 测试日志
	"testing" // testing 框架
	"time"    // 阻塞时长

	"base/internal/cache"
	"base/internal/limiter"
	"base/internal/queue"

	"github.com/redis/go-redis/v9" // go-redis
)

// newRedis 连接本地 Redis（不可达时跳过测试）
func newRedis(t *testing.T) *redis.Client {
	t.Helper()
	cli := redis.NewClient(&redis.Options{Addr: "localhost:6379"})
	if err := cli.Ping(context.Background()).Err(); err != nil {
		cli.Close()
		t.Skipf("redis unavailable: %v", err)
	}
	t.Cleanup(func() { cli.Close() })
	return cli
}

// TestQueueRoundTrip 验证入队 -> 阻塞出队的完整往返（FIFO）
func TestQueueRoundTrip(t *testing.T) {
	cli := newRedis(t)
	q := queue.New(cli)
	ctx := context.Background()

	// 清队列与去重集合：防残留消息干扰
	_ = cli.Del(ctx, queue.QueueName, queue.DedupName).Err()

	if err := q.Push(ctx, "task-a"); err != nil {
		t.Fatalf("push: %v", err)
	}
	if err := q.Push(ctx, "task-b"); err != nil {
		t.Fatalf("push: %v", err)
	}

	// BRPOP 尾取：LPUSH 头插 + BRPOP 尾取 = FIFO（先进先出，a 先出）
	id, err := q.Pop(ctx, time.Second)
	if err != nil || id != "task-a" {
		t.Fatalf("pop first: want task-a, got %q err %v", id, err)
	}
	id, err = q.Pop(ctx, time.Second)
	if err != nil || id != "task-b" {
		t.Fatalf("pop second: want task-b, got %q err %v", id, err)
	}
	// 空队列超时：返回空串而非错误
	id, err = q.Pop(ctx, 500*time.Millisecond)
	if err != nil || id != "" {
		t.Fatalf("pop empty: want empty, got %q err %v", id, err)
	}
}

// TestLimiterAcquireRelease 验证并发闸门：限额内放行、超限拒绝、释放后恢复
func TestLimiterAcquireRelease(t *testing.T) {
	cli := newRedis(t)
	lim := limiter.New(cli)
	ctx := context.Background()

	group := fmt.Sprintf("test-group-%d", time.Now().UnixNano())
	_ = cli.Del(ctx, "compute:concurrency:"+group).Err()

	// 限额 2：前两次占用成功
	for i := 0; i < 2; i++ {
		ok, err := lim.Acquire(ctx, group, 2)
		if err != nil || !ok {
			t.Fatalf("acquire %d: want ok, got %v err %v", i, ok, err)
		}
	}
	// 第三次：名额已满，拒绝
	ok, err := lim.Acquire(ctx, group, 2)
	if err != nil || ok {
		t.Fatalf("acquire third: want rejected, got %v err %v", ok, err)
	}
	// 释放一个：名额恢复
	if err := lim.Release(ctx, group); err != nil {
		t.Fatalf("release: %v", err)
	}
	ok, err = lim.Acquire(ctx, group, 2)
	if err != nil || !ok {
		t.Fatalf("acquire after release: want ok, got %v err %v", ok, err)
	}
	// 重复释放不报错（防负数脚本兜底）
	if err := lim.Release(ctx, group); err != nil {
		t.Fatalf("double release: %v", err)
	}
}

// TestCacheMarkDone 验证幂等缓存：打标后命中，未打标 miss
func TestCacheMarkDone(t *testing.T) {
	cli := newRedis(t)
	c := cache.New(cli)
	ctx := context.Background()

	id := fmt.Sprintf("task-%d", time.Now().UnixNano())
	_ = cli.Del(ctx, "compute:done:task:"+id).Err()

	// 未打标：miss（回源 PG 路径）
	if c.IsDone(ctx, "task", id) {
		t.Fatal("is done before mark: want miss")
	}
	// 打标后：命中
	if err := c.MarkDone(ctx, "task", id); err != nil {
		t.Fatalf("mark done: %v", err)
	}
	if !c.IsDone(ctx, "task", id) {
		t.Fatal("is done after mark: want hit")
	}
}
