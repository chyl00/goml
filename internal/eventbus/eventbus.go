// Package eventbus 实现事件发布：任务状态变更时发布事件到 Redis Pub/Sub。
// 对标：阿里云 EventBridge / AWS EventBridge 事件总线。
// 下游可订阅 compute:events:{taskID} 频道获取实时状态变更。
package eventbus // eventbus 层：事件发布，不感知业务逻辑

import (
	"context"       // 请求上下文
	"encoding/json" // 事件序列化
	"fmt"           // 错误包装

	"github.com/redis/go-redis/v9" // Redis Pub/Sub
)

// Event 是发布的事件结构
type Event struct {
	TaskID    string `json:"taskId"`    // 任务 ID
	FromPhase string `json:"fromPhase"` // 前状态
	ToPhase   string `json:"toPhase"`   // 后状态
	Reason    string `json:"reason"`    // 变更原因
	Timestamp string `json:"timestamp"` // ISO8601 时间戳
}

// Publisher 发布事件到 Redis Pub/Sub
type Publisher struct {
	cli *redis.Client // Redis 客户端（nil = 降级模式，不发布）
}

// New 创建事件发布器（cli 为 nil 时降级为不发布）
func New(cli *redis.Client) *Publisher {
	return &Publisher{cli: cli}
}

// Publish 发布状态变更事件到 compute:events:{taskID} 频道。
// 降级：Redis 不可用时静默跳过（best-effort，不阻断状态转移）。
func (p *Publisher) Publish(ctx context.Context, taskID, fromPhase, toPhase, reason string) {
	if p.cli == nil {
		return // 降级：不发布
	}
	evt := Event{
		TaskID:    taskID,
		FromPhase: fromPhase,
		ToPhase:   toPhase,
		Reason:    reason,
	}
	data, err := json.Marshal(evt)
	if err != nil {
		return // 序列化失败：静默跳过
	}
	// PUBLISH 到频道（订阅者通过 SUBSCRIBE compute:events:{taskID} 接收）
	channel := fmt.Sprintf("compute:events:%s", taskID)
	if err := p.cli.Publish(ctx, channel, data).Err(); err != nil {
		// 发布失败：静默跳过（best-effort）
	}
}
