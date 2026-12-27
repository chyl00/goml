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

// acquireScript 原子信号量：GET 当前计数，< limit 才 INCR 并返回 1，否则返回 0。
// 动机：旧实现 INCR → 判断 → 超限 DECR 回滚，三步非原子——两个并发超限请求都 INCR
// （计数到 limit+2）后各自 DECR，计数回到 limit，但期间可能短暂越过 limit 放行
// （A 的 INCR 与 B 的 DECR 交错）。Lua 单脚本原子执行，杜绝该窗口。
var acquireScript = redis.NewScript(`
local n = tonumber(redis.call("GET", KEYS[1]) or "0")
if n >= tonumber(ARGV[1]) then return 0 end
redis.call("INCR", KEYS[1])
return 1
`)

// Acquire 尝试占用一个并发名额：原子检查+占用（脚本内 GET→判断→INCR）。
// 返回 true = 占用成功（调用方必须在收尾时配对调用 Release）。
func (l *Limiter) Acquire(ctx context.Context, group string, limit int) (bool, error) {
	if l.cli == nil {
		return true, nil // nil 客户端：降级为不限流（学习项目可接受）
	}
	if group == "" {
		return true, nil // 无分组：不受限
	}
	res, err := acquireScript.Run(ctx, l.cli, []string{keyFor(group)}, limit).Int64()
	if err != nil {
		return false, fmt.Errorf("acquire %s: %w", group, err)
	}
	return res == 1, nil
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
