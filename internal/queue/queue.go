// Package queue 实现任务队列：submit 入队，worker 消费后向 K8s 下发。
// 阶段 3 的核心变化：dispatch 从 handler 同步路径挪到异步 worker——
// handler 只管"落 PG + 入队"，K8s 下发交给消费循环，HTTP 不再被集群故障拖住。
package queue // queue 层：Redis List 实现的轻量任务队列

import (
	"context" // 操作上下文（超时透传）
	"errors"  // errors.Is：区分 redis.Nil 超时与真故障
	"fmt"     // 错误包装
	"time"    // BRPOP 阻塞时长

	"github.com/redis/go-redis/v9" // go-redis

	"base/internal/constants" // QueueKeyPrefix 等集中常量
)

// QueueName 是任务队列的 Redis key（所有 compute 任务共用一个队列）
const QueueName = constants.QueueKeyPrefix + ":pending"

// Queue 封装 Redis List 操作（客户端注入，便于测试）
type Queue struct {
	cli *redis.Client
}

// New 创建队列（cli 为 nil 时 Push/Pop 返回错误，由上层降级）
func New(cli *redis.Client) *Queue {
	return &Queue{cli: cli}
}

// Push 入队：LPUSH 头插（生产者侧，handler 调用）
func (q *Queue) Push(ctx context.Context, taskID string) error {
	if q.cli == nil {
		return fmt.Errorf("queue unavailable") // nil 客户端：上层走降级
	}
	// 消息体 = taskID（消费端按 id 回读 PG 拿全量 spec）
	return q.cli.LPush(ctx, QueueName, taskID).Err()
}

// Len 返回队列积压深度（监控层采样 queue_depth 指标）
func (q *Queue) Len(ctx context.Context) (int64, error) {
	if q.cli == nil {
		return 0, fmt.Errorf("queue unavailable")
	}
	return q.cli.LLen(ctx, QueueName).Result()
}

// Pop 阻塞出队：BRPOP 尾取（FIFO），超时返回。
// worker 循环里调用：一次阻塞到超时，空转时才返回。
func (q *Queue) Pop(ctx context.Context, timeout time.Duration) (string, error) {
	if q.cli == nil {
		return "", fmt.Errorf("queue unavailable")
	}
	// BRPOP 阻塞式：超时前队列有消息立即返回 [key, value]
	res, err := q.cli.BRPop(ctx, timeout, QueueName).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return "", nil // 超时无消息：正常返回空串，不是错误
		}
		return "", fmt.Errorf("brpop: %w", err)
	}
	if len(res) < 2 {
		return "", nil // 防御：正常不会发生
	}
	return res[1], nil // res[0]=key, res[1]=value
}
