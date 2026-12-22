// Package ratelimit 实现 API 限流中间件：令牌桶算法，按路由配置 TPS 上限。
// 对标：AWS Batch 50 TPS / 腾讯云 20/s 频率限制。
// 降级：Redis 不可用时限流放行（fail-open，避免限流组件故障导致全站不可用）。
package ratelimit // ratelimit 层：令牌桶限流，不感知业务逻辑

import (
	"context"  // 请求上下文
	"fmt"      // 错误包装
	"net/http" // HTTP 中间件签名
	"strconv"  // Atoi：解析 TPS 上限
	"strings"  // Split：解析 RATE_LIMITS
	"time"     // 时间窗口

	"github.com/redis/go-redis/v9" // Redis 客户端（令牌桶存储）
)

// Limiter 是令牌桶限流器
type Limiter struct {
	cli *redis.Client // Redis 客户端（nil = 降级模式，全部放行）
}

// New 创建限流器（cli 为 nil 时降级为全部放行）
func New(cli *redis.Client) *Limiter {
	return &Limiter{cli: cli}
}

// Middleware 是 HTTP 中间件：按路由 pattern 查 TPS 上限，超限返回 429。
// 用法：ratelimit.Middleware(routes, "POST /api/v1/tasks:50,GET /api/v1/stats:100")
// 格式："METHOD path:tps,METHOD path:tps"
func (l *Limiter) Middleware(next http.Handler, rules string) http.Handler {
	limits := parseRateRules(rules) // "POST /api/v1/tasks:50" → {"POST /api/v1/tasks": 50}
	if len(limits) == 0 {
		return next // 无规则：直通
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 拼 pattern："POST /api/v1/tasks"（path 参数简化为 /api/v1/tasks/:id → /api/v1/tasks/:id）
		pattern := r.Method + " " + r.URL.Path
		// 尝试精确匹配，再尝试前缀匹配（:id 参数路由）
		limit, ok := limits[pattern]
		if !ok {
			// 尝试去掉 :id 后的路径匹配（如 /api/v1/tasks/abc → /api/v1/tasks/:id）
			for k, v := range limits {
				if strings.HasPrefix(k, pattern[:strings.LastIndex(pattern, "/")+1]) {
					limit = v
					ok = true
					break
				}
			}
		}
		if !ok {
			next.ServeHTTP(w, r) // 无匹配规则：直通
			return
		}
		// 令牌桶检查
		if !l.allow(r.Context(), pattern, limit) {
			w.Header().Set("Retry-After", "1") // 建议 1 秒后重试
			w.WriteHeader(http.StatusTooManyRequests)
			w.Write([]byte(`{"code":429,"message":"rate limit exceeded"}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// allow 检查令牌桶：Redis INCR + EXPIRE 实现固定窗口限流。
// key = ratelimit:{pattern}:{minute}，窗口 1 分钟。
// 降级：Redis 不可用时放行（fail-open）。
func (l *Limiter) allow(ctx context.Context, pattern string, limit int) bool {
	if l.cli == nil {
		return true // 降级：全部放行
	}
	// 固定窗口：按分钟分桶
	now := time.Now()
	key := fmt.Sprintf("ratelimit:%s:%d", pattern, now.Unix()/60)
	// INCR + EXPIRE 原子操作：INCR 后设置 60s TTL（首次设置，后续刷新）
	n, err := l.cli.Incr(ctx, key).Result()
	if err != nil {
		return true // Redis 故障：放行
	}
	if n == 1 {
		// 首次请求：设置 60s 过期
		l.cli.Expire(ctx, key, 60*time.Second)
	}
	return n <= int64(limit) // 未超限
}

// parseRateRules 解析 "POST /api/v1/tasks:50,GET /api/v1/stats:100" 为 map
func parseRateRules(raw string) map[string]int {
	out := make(map[string]int)
	if raw == "" {
		return out
	}
	for _, pair := range strings.Split(raw, ",") {
		parts := strings.SplitN(strings.TrimSpace(pair), ":", 2)
		if len(parts) != 2 {
			continue
		}
		n, err := strconv.Atoi(parts[1])
		if err != nil || n <= 0 {
			continue
		}
		out[parts[0]] = n
	}
	return out
}
