package gateway

import (
	"time"

	"github.com/redis/go-redis/v9"

	"base/internal/gateway/semcache"
)

// SemanticCache 语义缓存类型别名（实现位于子包 gateway/semcache）。
type SemanticCache = semcache.SemanticCache

// NewSemanticCache 兼容旧入口：委托子包创建语义缓存。
func NewSemanticCache(rdb *redis.Client, ttl time.Duration) *SemanticCache {
	return semcache.NewSemanticCache(rdb, ttl)
}
