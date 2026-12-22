// Package cache 实现幂等缓存：终态任务标记 SETNX，GET 详情时先查缓存再回源 PG。
// 学习项目里它的价值：演示"缓存层"的标准形态——
//   - 写路径：终态回写（MarkDone）
//   - 读路径：未命中回源（IsDone miss → 查 PG）
//   - TTL：终态标记带过期，避免缓存无限膨胀
package cache // cache 层：Redis 键值缓存，只缓存"终态"这种强一致可重建的数据

import (
	"context" // 操作上下文
	"time"    // TTL

	"github.com/redis/go-redis/v9" // go-redis

	"base/internal/constants" // DoneKeyPrefix 等集中常量
)

// DoneTTL 是终态标记的存活时间（过期后回源 PG，数据不丢）
const DoneTTL = 24 * time.Hour

// Cache 封装 Redis 缓存操作（客户端注入，便于测试）
type Cache struct {
	cli *redis.Client
}

// New 创建缓存（cli 为 nil 时所有方法返回 miss——降级为永远回源）
func New(cli *redis.Client) *Cache {
	return &Cache{cli: cli}
}

// keyFor 拼接终态标记 key
func keyFor(id string) string {
	return constants.DoneKeyPrefix + ":" + id
}

// MarkDone 终态回写：任务进入终态时打标（幂等：重复写无害）
func (c *Cache) MarkDone(ctx context.Context, id string) error {
	if c.cli == nil {
		return nil // 降级：无 Redis 不打标，读路径自然回源
	}
	return c.cli.Set(ctx, keyFor(id), "1", DoneTTL).Err() // SET key val EX ttl
}

// IsDone 读路径探测：缓存命中返回 true；miss/降级返回 false（回源 PG）
func (c *Cache) IsDone(ctx context.Context, id string) bool {
	if c.cli == nil {
		return false // 降级
	}
	n, err := c.cli.Exists(ctx, keyFor(id)).Result() // EXISTS：O(1) 探测
	if err != nil {
		return false // 缓存故障不应阻断读：fail-open 回源
	}
	return n > 0
}
