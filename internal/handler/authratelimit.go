package handler

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"base/internal/errcode"

	"github.com/redis/go-redis/v9"
)

func writeAuthRateLimit(w http.ResponseWriter) {
	errcode.WriteError(w, errcode.ErrRateLimited, "too many requests, please retry later")
}

// authBucket 固定窗口计数桶：用于免鉴权认证接口的防暴力破解限流。
type authBucket struct {
	count int
	reset time.Time
}

// authRateLimiter 认证限流器：Redis 可用时走原子固定窗口（多副本一致计数），
// 不可用时降级进程内存（单副本语义，保登录可用性）。
type authRateLimiter struct {
	mu      sync.Mutex
	buckets map[string]*authBucket
	lastGC  time.Time
	cli     *redis.Client // nil = 内存模式
}

var authLimiter = newAuthRateLimiter()

// SetAuthRedisClient 注入 Redis 客户端（bootstrap 在 redisx.New 成功后调用）
func SetAuthRedisClient(cli *redis.Client) {
	authLimiter.mu.Lock()
	defer authLimiter.mu.Unlock()
	authLimiter.cli = cli
}

// authReserveScript 原子预留固定窗口计数位：n < limit 才 INCR 并刷新 TTL。
var authReserveScript = redis.NewScript(`
local n = tonumber(redis.call("GET", KEYS[1]) or "0")
if n >= tonumber(ARGV[1]) then return 0 end
redis.call("INCR", KEYS[1])
redis.call("PEXPIRE", KEYS[1], ARGV[2])
return 1
`)

func newAuthRateLimiter() *authRateLimiter {
	return &authRateLimiter{buckets: map[string]*authBucket{}}
}

// allow 判断 key 在窗口内是否仍可放行；超限返回 false 与建议的 Retry-After 秒数。
func (l *authRateLimiter) allow(key string, limit int, window time.Duration) (bool, int) {
	now := time.Now()
	l.mu.Lock()
	cli := l.cli
	l.mu.Unlock()
	if cli != nil {
		// Redis 原子固定窗口：key 含窗口桶号，跨窗口自动换新 key
		bucket := strconv.FormatInt(now.UnixNano()/int64(window), 10)
		ok, err := authReserveScript.Run(context.Background(), cli,
			[]string{"auth:rl:" + key + ":" + bucket}, limit, window.Milliseconds()*2).Int64()
		if err == nil {
			if ok == 0 {
				return false, int(window.Seconds()) + 1
			}
			return true, 0
		}
		// Redis 故障：降级内存路径（fail-open 保登录可用性）
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	// 懒清理：每分钟清一次过期桶，防止随机 key 撑爆内存
	if now.Sub(l.lastGC) > time.Minute {
		for k, b := range l.buckets {
			if now.After(b.reset) {
				delete(l.buckets, k)
			}
		}
		l.lastGC = now
	}
	b := l.buckets[key]
	if b == nil || now.After(b.reset) {
		b = &authBucket{reset: now.Add(window)}
		l.buckets[key] = b
	}
	if b.count >= limit {
		retry := int(time.Until(b.reset).Seconds()) + 1
		if retry < 1 {
			retry = 1
		}
		return false, retry
	}
	b.count++
	return true, 0
}

// reset 清除某个 key 的计数（登录成功后调用，避免正常用户被误锁）。
func (l *authRateLimiter) reset(key string) {
	l.mu.Lock()
	delete(l.buckets, key)
	l.mu.Unlock()
}

// authClientIP 仅从 RemoteAddr 提取 IP（不信任可伪造的 XFF，防绕过限流）。
func authClientIP(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		if ip := net.ParseIP(host); ip != nil {
			return ip.String()
		}
		return host
	}
	if ip := net.ParseIP(r.RemoteAddr); ip != nil {
		return ip.String()
	}
	return r.RemoteAddr
}

// rateLimitAuth 包装免鉴权认证路由：按 路由名 + 客户端 IP 做固定窗口限流。
func rateLimitAuth(scope string, limit int, window time.Duration, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ok, retry := authLimiter.allow(scope+"|"+authClientIP(r), limit, window)
		if !ok {
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			writeAuthRateLimit(w)
			return
		}
		next(w, r)
	}
}

// loginAccountKey 生成“IP + 规范化用户名”的登录锁定 key。
func loginAccountKey(r *http.Request, username string) string {
	return "login-account|" + authClientIP(r) + "|" + strings.ToLower(strings.TrimSpace(username))
}
