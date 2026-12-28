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

// acquireScript 原子信号量：GET 当前计数，n+count <= limit 才 INCRBY count 并返回 1。
// count 用于 Gang 任务一次占用 GangSize 个名额，与 PG concurrency_counter 口径一致。
var acquireScript = redis.NewScript(`
local n = tonumber(redis.call("GET", KEYS[1]) or "0")
local limit = tonumber(ARGV[1])
local count = tonumber(ARGV[2])
if count <= 0 then return 1 end
if n + count > limit then return 0 end
redis.call("INCRBY", KEYS[1], count)
return 1
`)

// Acquire 尝试占用一个并发名额：原子检查+占用（脚本内 GET→判断→INCRBY）。
// 返回 true = 占用成功（调用方必须在收尾时配对调用 Release）。
func (l *Limiter) Acquire(ctx context.Context, group string, limit int) (bool, error) {
	return l.AcquireCount(ctx, group, limit, 1)
}

// AcquireCount 一次占用 count 个并发名额（Gang 任务按 GangSize 占位，全有或全无）。
func (l *Limiter) AcquireCount(ctx context.Context, group string, limit, count int) (bool, error) {
	if count <= 0 {
		count = 1
	}
	if l.cli == nil {
		return true, nil // nil 客户端：降级为不限流
	}
	if group == "" {
		return true, nil // 无分组：不受限
	}
	res, err := acquireScript.Run(ctx, l.cli, []string{keyFor(group)}, limit, count).Int64()
	if err != nil {
		return false, fmt.Errorf("acquire %s: %w", group, err)
	}
	return res == 1, nil
}

// Release 释放一个名额：DECR 并防止减成负数（防重复释放把计数打穿）。
// key 不存在时 DECR 会创建 -1，用 Lua 保证原子"不存在则忽略"。
var releaseScript = redis.NewScript(`
local n = tonumber(redis.call("GET", KEYS[1]) or "-1")
local count = tonumber(ARGV[1])
if n <= 0 then return 0 end
local dec = math.min(n, count)
return redis.call("DECRBY", KEYS[1], dec)
`)

func (l *Limiter) Release(ctx context.Context, group string) error {
	return l.ReleaseCount(ctx, group, 1)
}

// ReleaseCount 释放 count 个名额（与 AcquireCount 配对，防止减成负数）。
func (l *Limiter) ReleaseCount(ctx context.Context, group string, count int) error {
	if l.cli == nil || group == "" || count <= 0 {
		return nil
	}
	return releaseScript.Run(ctx, l.cli, []string{keyFor(group)}, count).Err()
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
