// Package auth 实现 JWT 签发/解析与 RBAC 中间件。
// 阶段 2 收尾：把 main.go 里的 TODO(阶段 2) auth 中间件落地。
// 设计：Bearer Token 放 Authorization 头；claims 带 subject + roles，
// 中间件按路由要求的角色做闸门（submit 需要 submit 角色，admin 全通）。
package auth // auth 层：HTTP 传输层的鉴权关注点，不碰业务逻辑

import (
	"context"       // 透传用户身份到 handler
	"encoding/json" // 鉴权失败的 JSON 响应体
	"errors"        // 哨兵错误：TokenExpired / TokenInvalid
	"net/http"
	"strings"
	"time"

	"base/internal/types" // 统一响应外壳

	"github.com/golang-jwt/jwt/v5" // JWT 签发与校验
)

// 哨兵错误：handler/中间件用 errors.Is 区分"过期"与"非法"
var (
	ErrTokenExpired = errors.New("token expired")
	ErrTokenInvalid = errors.New("invalid token")
)

// Claims 是 JWT 的自定义声明：谁（Subject）有哪些角色（Roles）
type Claims struct {
	Subject              string   `json:"sub"`   // 用户标识（提交人）
	Roles                []string `json:"roles"` // 角色列表：["submit"] / ["admin"]
	jwt.RegisteredClaims          // 内嵌标准声明（exp/iat 等由库管理）
}

// Service 持有签发密钥（密钥来自 config，不落代码）
type Service struct {
	secret []byte        // HS256 对称密钥
	ttl    time.Duration // 签发有效期
}

// New 创建鉴权服务（secret 为空时返回 nil：dev 模式跳过鉴权）
func New(secret string, ttl time.Duration) *Service {
	if secret == "" {
		return nil // dev 模式：无密钥 = 不鉴权
	}
	return &Service{secret: []byte(secret), ttl: ttl}
}

// Issue 为用户签发 JWT（登录接口或 dev 工具调用）
func (s *Service) Issue(subject string, roles []string) (string, error) {
	now := time.Now()
	claims := Claims{
		Subject: subject,
		Roles:   roles,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(now),            // 签发时刻
			ExpiresAt: jwt.NewNumericDate(now.Add(s.ttl)), // 过期时刻
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims) // HS256：对称签名
	return token.SignedString(s.secret)                        // 签名失败仅编程错误
}

// Parse 校验签名与过期时间，返回声明
func (s *Service) Parse(tokenStr string) (*Claims, error) {
	claims := &Claims{}
	_, err := jwt.ParseWithClaims(tokenStr, claims, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, ErrTokenInvalid // 算法不符（防 alg=none 攻击）
		}
		return s.secret, nil
	})
	if err != nil {
		if errors.Is(err, jwt.ErrTokenExpired) {
			return nil, ErrTokenExpired // 过期：让客户端刷新
		}
		return nil, ErrTokenInvalid
	}
	return claims, nil
}

// ---- 中间件 ----

type contextKey string // 私有 key 类型：避免 context 键冲突

const claimsKey contextKey = "claims" // Claims 在 context 里的键

// WithClaims 把用户声明塞进 context（handler 后续读取提交人）
func WithClaims(ctx context.Context, c *Claims) context.Context {
	return context.WithValue(ctx, claimsKey, c)
}

// FromContext 从请求 context 取声明（handler 里拿 submitter 用）
func FromContext(ctx context.Context) *Claims {
	c, _ := ctx.Value(claimsKey).(*Claims)
	return c
}

// RoleTable 路由 pattern -> 所需角色（key 为 "METHOD path" 单空格形式，
// path 用 go-zero 语法 :id，如 "GET /api/v1/tasks/:id"；admin 角色在中间件内全通）。
type RoleTable map[string][]string

// AuthMiddleware 返回绑定指定角色的 per-route 鉴权中间件。
// 每条路由用自己的角色列表构造，彻底避免"按 URL 反查 pattern"的脆弱匹配：
// 参数化路由（:id/:name/:version）天然无法用具体路径命中 RoleTable。
// 免鉴权端点（/metrics、/auth/login、/healthz、/readyz、/v1/*）由 routes.go 单独注册、不包裹本中间件。
func (s *Service) AuthMiddleware(roles []string) func(http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			// dev 模式（无密钥）：注入 dev 用户放行
			if s == nil {
				next.ServeHTTP(w, r.WithContext(WithClaims(r.Context(), &Claims{
					Subject: "dev", Roles: []string{"admin"},
				})))
				return
			}

			header := r.Header.Get("Authorization")
			if !strings.HasPrefix(header, "Bearer ") {
				writeAuthErr(w, http.StatusUnauthorized, "missing bearer token")
				return
			}
			claims, err := s.Parse(strings.TrimPrefix(header, "Bearer "))
			if err != nil {
				if errors.Is(err, ErrTokenExpired) {
					writeAuthErr(w, http.StatusUnauthorized, "token expired")
					return
				}
				writeAuthErr(w, http.StatusUnauthorized, "invalid token")
				return
			}

			// RBAC 闸门：admin 全通；其余需命中该路由要求的任一角色
			if !hasRole(claims.Roles, "admin") {
				for _, role := range roles {
					if hasRole(claims.Roles, role) {
						next.ServeHTTP(w, r.WithContext(WithClaims(r.Context(), claims)))
						return
					}
				}
				writeAuthErr(w, http.StatusForbidden, "insufficient role")
				return
			}
			next.ServeHTTP(w, r.WithContext(WithClaims(r.Context(), claims)))
		}
	}
}

// hasRole 判断角色列表是否含目标角色
func hasRole(roles []string, target string) bool {
	for _, r := range roles {
		if r == target {
			return true
		}
	}
	return false
}

// writeAuthErr 写鉴权失败响应（统一 envelope 格式）
func writeAuthErr(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(types.Envelope{Code: status, Message: msg})
}
