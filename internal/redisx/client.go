// Package redisx 封装 Redis 客户端初始化：阶段 3 的队列/限流/幂等缓存都基于它。
// 与 k8s.New 同样的容错哲学：连不上不阻塞启动，本地开发可跳过。
package redisx // redisx 层：Redis 交互的唯一入口，上层不直接碰 go-redis

import (
	"context" // Ping 探活
	"fmt"     // 错误包装
	"time"    // 连接超时

	"base/internal/config" // 复用 config.RedisConfig，避免类型重复定义

	"github.com/redis/go-redis/v9" // go-redis：Redis 客户端
)

// New 创建 Redis 客户端：ping 失败返回 error，由 main 决定是否降级。
// 学习项目策略：Redis 不可用 = 队列功能停用，submit 退化为直发 K8s。
func New(cfg config.RedisConfig) (*redis.Client, error) {
	cli := redis.NewClient(&redis.Options{
		Addr:     cfg.Addr,
		Password: cfg.Password,
		DB:       cfg.DB,
	}) // NewClient 不真正建连，只组装配置

	// 5 秒探活：连不上就把错误交给 main（降级而非崩溃）
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := cli.Ping(ctx).Err(); err != nil {
		return nil, fmt.Errorf("ping redis: %w", err)
	}
	return cli, nil
}
