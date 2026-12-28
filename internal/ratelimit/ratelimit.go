// Package ratelimit 实现 API 限流中间件：固定窗口（1 秒）计数，按路由配置 TPS 上限。
// 对标：AWS Batch 50 TPS / 腾讯云 20/s 频率限制。
// 降级：Redis 不可用时限流放行（fail-open，避免限流组件故障导致全站不可用）。
package ratelimit // ratelimit 层：令牌桶限流，不感知业务逻辑

import (
	"context"  // 请求上下文
	"net/http" // HTTP 中间件签名
	"strconv"  // Atoi：解析 TPS 上限
	"strings"  // Split：解析 RATE_LIMITS
	"time"     // 时间窗口

	"github.com/redis/go-redis/v9" // Redis 客户端（限流计数存储）
)

// allowScript 原子执行 INCR + 首次设置过期，避免 INCR 与 EXPIRE 分离导致的永久 key 泄漏。
var allowScript = redis.NewScript(`
local c = redis.call('INCR', KEYS[1])
if c == 1 then
  redis.call('PEXPIRE', KEYS[1], ARGV[1])
end
return c
`)

// Limiter 是限流器
type Limiter struct {
	cli *redis.Client // Redis 客户端（nil = 降级模式，全部放行）
}

// New 创建限流器（cli 为 nil 时降级为全部放行）
func New(cli *redis.Client) *Limiter {
	return &Limiter{cli: cli}
}

type rateRule struct {
	method   string
	pattern  string
	segments []string
	limit    int
}

// Middleware 是 HTTP 中间件：按路由 pattern 查 TPS 上限，超限返回 429。
// 用法：ratelimit.Middleware(routes, "POST /api/v1/tasks:50,GET /api/v1/stats:100")
// 格式："METHOD path:tps,METHOD path:tps"；path 支持 :param 匹配单个路径段、* 匹配剩余段。
func (l *Limiter) Middleware(next http.Handler, rules string) http.Handler {
	parsed := parseRateRules(rules)
	if len(parsed) == 0 {
		return next // 无规则：直通
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rule, ok := matchRule(parsed, r.Method, r.URL.Path)
		if !ok {
			next.ServeHTTP(w, r) // 无匹配规则：直通
			return
		}
		if !l.allow(r.Context(), rule.method+" "+rule.pattern, rule.limit) {
			w.Header().Set("Retry-After", "1") // 建议 1 秒后重试
			w.WriteHeader(http.StatusTooManyRequests)
			w.Write([]byte(`{"code":429,"msg":"rate limit exceeded","data":null}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// splitPath 把 URL 路径拆成非空段（忽略首尾斜杠）。
func splitPath(p string) []string {
	trimmed := strings.Trim(p, "/")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "/")
}

// matchRule 按 METHOD + 路径段匹配规则：:param 匹配任意单段，* 匹配剩余任意多段。
func matchRule(rules []rateRule, method, path string) (rateRule, bool) {
	pathSegs := splitPath(path)
	for _, rule := range rules {
		if rule.method != method {
			continue
		}
		if matchSegments(rule.segments, pathSegs) {
			return rule, true
		}
	}
	return rateRule{}, false
}

func matchSegments(pattern, actual []string) bool {
	for i, seg := range pattern {
		if seg == "*" {
			return true
		}
		if i >= len(actual) {
			return false
		}
		if strings.HasPrefix(seg, ":") && len(seg) > 1 {
			if actual[i] == "" {
				return false
			}
			continue
		}
		if seg != actual[i] {
			return false
		}
	}
	return len(pattern) == len(actual)
}

// allow 检查每秒窗口计数（TPS 语义）。
// key = ratelimit:{pattern}:{unix-second}，窗口 1 秒，TTL 2 秒兜底过期。
// 降级：Redis 不可用时放行（fail-open）。
func (l *Limiter) allow(ctx context.Context, pattern string, limit int) bool {
	if l.cli == nil {
		return true // 降级：全部放行
	}
	now := time.Now()
	key := "ratelimit:" + pattern + ":" + strconv.FormatInt(now.Unix(), 10)
	n, err := allowScript.Run(ctx, l.cli, []string{key}, 2000).Int64()
	if err != nil {
		return true // Redis 故障：放行
	}
	return n <= int64(limit)
}

// parseRateRules 解析 "POST /api/v1/tasks:50,GET /api/v1/stats:100" 为规则列表。
func parseRateRules(raw string) []rateRule {
	out := make([]rateRule, 0)
	if raw == "" {
		return out
	}
	for _, pair := range strings.Split(raw, ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		// 从右侧第一个冒号切分，容忍 path 中可能的冒号（虽不常见）
		idx := strings.LastIndex(pair, ":")
		if idx <= 0 {
			continue
		}
		head := strings.TrimSpace(pair[:idx])
		n, err := strconv.Atoi(strings.TrimSpace(pair[idx+1:]))
		if err != nil || n <= 0 {
			continue
		}
		parts := strings.Fields(head)
		if len(parts) != 2 {
			continue
		}
		method := strings.ToUpper(parts[0])
		pattern := parts[1]
		out = append(out, rateRule{
			method:   method,
			pattern:  pattern,
			segments: splitPath(pattern),
			limit:    n,
		})
	}
	return out
}
