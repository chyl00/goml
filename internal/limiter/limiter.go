// Package limiter 实现并发分组限流：同一 concurrency_group 同时运行的任务数有上限。
// 阶段 3 用 Redis INCR/DECR 做分布式信号量（多实例 server 也一致），
// 阶段 A 之前 concurrency_counter 表是 PG 版真相源，Redis 版上线后以它为准。
package limiter // limiter 层：并发闸门，worker 下发前 Acquire，收尾后 Release

import (
	"context" // 操作上下文
	"errors"  // errors.Is：区分 redis.Nil（key 不存在）与真故障
	"fmt"     // 错误包装

	"github.com/redis/go-redis/v9" // go-redis
)

// Limiter 封装 Redis 信号量操作（客户端注入，便于测试）
type Limiter struct {
	cli *redis.Client
}

// New 创建限流器（cli 为 nil 时 Acquire 直接放行——降级：无 Redis = 不限流）
func New(cli *redis.Client) *Limiter {
	return &Limiter{cli: cli}
}

// keyFor 拼接并发分组 key（各分组互不干扰）
func keyFor(group string) string {
	return "compute:concurrency:" + group
}

// Acquire 尝试占用一个并发名额：INCR 后检查是否超限，超限则回滚。
// 返回 true = 占用成功（调用方必须在收尾时配对调用 Release）。
func (l *Limiter) Acquire(ctx context.Context, group string, limit int) (bool, error) {
	if l.cli == nil {
		return true, nil // nil 客户端：降级为不限流（学习项目可接受）
	}
	if group == "" {
		return true, nil // 无分组：不受限
	}
	n, err := l.cli.Incr(ctx, keyFor(group)).Result() // 原子 +1（多实例一致）
	if err != nil {
		return false, fmt.Errorf("incr %s: %w", group, err)
	}
	if n <= int64(limit) {
		return true, nil // 首次 INCR 即占用：返回值就是当前计数
	}
	// 超限：回滚刚才多加的 1（否则名额被永久泄漏）
	if _, err := l.cli.Decr(ctx, keyFor(group)).Result(); err != nil {
		return false, fmt.Errorf("decr rollback %s: %w", group, err)
	}
	return false, nil // 名额已满：调用方稍后重试
}

// Release 释放一个名额：DECR 并防止减成负数（防重复释放把计数打穿）。
// key 不存在时 DECR 会创建 -1，用 Lua 保证原子"不存在则忽略"。
var releaseScript = redis.NewScript(`
local n = tonumber(redis.call("GET", KEYS[1]) or "-1")
if n <= 0 then return 0 end
return redis.call("DECR", KEYS[1])
`)

func (l *Limiter) Release(ctx context.Context, group string) error {
	if l.cli == nil || group == "" {
		return nil // 降级或无分组：无需释放
	}
	return releaseScript.Run(ctx, l.cli, []string{keyFor(group)}).Err()
}

// Running 返回当前分组计数（调试/监控用）
func (l *Limiter) Running(ctx context.Context, group string) (int, error) {
	if l.cli == nil {
		return 0, nil
	}
	n, err := l.cli.Get(ctx, keyFor(group)).Int64()
	if errors.Is(err, redis.Nil) {
		return 0, nil // key 不存在 = 当前 0 在跑
	}
	return int(n), err
}
