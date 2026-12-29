// Package auth 实现 JWT 签发/解析与 RBAC 中间件。
// 提供 JWT 签发/解析与路由级 RBAC 中间件（由 handler 层接入）。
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
	Subject      string   `json:"sub"`          // 用户标识（提交人）
	Roles        []string `json:"roles"`        // 角色列表：["submit"] / ["admin"]
	TokenVersion int      `json:"tv,omitempty"` // 签发时的用户 token_version（改角色/改密后旧 token 失效）
	// Internal 标记服务间内部主体（x-internal-token 认证），不参与 JWT 签发/解析。
	Internal             bool `json:"-"`
	jwt.RegisteredClaims      // 内嵌标准声明（exp/iat 等由库管理）
}

// TokenVersionChecker 查询用户当前 token_version（由 main 注入 UserStore 适配器）。
// 返回错误时会话按无效处理（fail-closed），防止 DB 异常时放行已撤销的旧 token。
type TokenVersionChecker func(ctx context.Context, username string) (int, error)

// PermissionResolver 解析角色集合对应的有效权限码（由 main 注入 RBAC 查询适配器）。
// 返回错误时中间件 fail-closed 拒绝访问，避免权限数据源异常时越权放行。
type PermissionResolver func(ctx context.Context, roles []string) ([]string, error)

// Service 持有签发密钥（密钥来自 config，不落代码）
type Service struct {
	secret       []byte              // HS256 对称密钥
	ttl          time.Duration       // 签发有效期
	versionCheck TokenVersionChecker // token_version 校验器
	permissions  PermissionResolver  // 动态 RBAC 权限解析器（nil 时退回静态角色校验）
}

// SetTokenVersionChecker 注册 token_version 校验器（main 组装阶段调用一次）。
func (s *Service) SetTokenVersionChecker(fn TokenVersionChecker) {
	if s != nil {
		s.versionCheck = fn
	}
}

// SetPermissionResolver 注册动态权限解析器（main 组装阶段调用一次）。
func (s *Service) SetPermissionResolver(fn PermissionResolver) {
	if s != nil {
		s.permissions = fn
	}
}

// ResolvePermissions 返回角色集合的有效权限码；admin 始终拥有目录全量权限。
func (s *Service) ResolvePermissions(ctx context.Context, roles []string) ([]string, error) {
	if hasRole(roles, "admin") {
		return AllPermissionKeys(), nil
	}
	if s == nil || s.permissions == nil {
		return []string{}, nil
	}
	if len(roles) == 0 {
		return []string{}, nil
	}
	perms, err := s.permissions(ctx, roles)
	if err != nil {
		return nil, err
	}
	if perms == nil {
		return []string{}, nil
	}
	return perms, nil
}

// New 创建鉴权服务（secret 为空时返回 nil：dev 模式跳过鉴权）
func New(secret string, ttl time.Duration) *Service {
	if secret == "" {
		return nil // dev 模式：无密钥 = 不鉴权
	}
	return &Service{secret: []byte(secret), ttl: ttl}
}

// Issue 为用户签发 JWT（兼容旧调用：tokenVersion=0，仅用于未启用版本校验的场景）
func (s *Service) Issue(subject string, roles []string) (string, error) {
	return s.IssueWithVersion(subject, roles, 0)
}

// IssueWithVersion 签发带 token_version 的 JWT（登录接口使用）。
func (s *Service) IssueWithVersion(subject string, roles []string, tokenVersion int) (string, error) {
	now := time.Now()
	claims := Claims{
		Subject:      subject,
		Roles:        roles,
		TokenVersion: tokenVersion,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(now),            // 签发时刻
			ExpiresAt: jwt.NewNumericDate(now.Add(s.ttl)), // 过期时刻
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims) // HS256：对称签名
	return token.SignedString(s.secret)                        // 签名失败仅编程错误
}

// Parse 校验签名与过期时间，返回声明（固定 HS256，防止算法混淆）。
func (s *Service) Parse(tokenStr string) (*Claims, error) {
	claims := &Claims{}
	_, err := jwt.ParseWithClaims(tokenStr, claims, func(t *jwt.Token) (any, error) {
		if t.Method == nil || t.Method.Alg() != jwt.SigningMethodHS256.Alg() {
			return nil, ErrTokenInvalid // 算法不符（防 alg=none / RS256 混淆攻击）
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

// Authenticate 校验 JWT 签名、有效期与 token_version，供 HTTP/gRPC 传输层复用。
// s 为 nil（无密钥 dev 模式）时拒绝外部 token；token_version 查询失败按 fail-closed 拒绝。
func (s *Service) Authenticate(ctx context.Context, tokenStr string) (*Claims, error) {
	if s == nil || strings.TrimSpace(tokenStr) == "" {
		return nil, ErrTokenInvalid
	}
	claims, err := s.Parse(tokenStr)
	if err != nil {
		return nil, err
	}
	if s.versionCheck != nil {
		current, verr := s.versionCheck(ctx, claims.Subject)
		if verr != nil || current != claims.TokenVersion {
			return nil, ErrTokenInvalid
		}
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

// WithInternal 注入显式内部服务主体（区别于无 claims 的隐式放行，便于审计与权限边界判断）。
func WithInternal(ctx context.Context) context.Context {
	return WithClaims(ctx, &Claims{Subject: "internal", Roles: []string{"admin"}, Internal: true})
}

// FromContext 从请求 context 取声明（handler 里拿 submitter 用）
func FromContext(ctx context.Context) *Claims {
	c, _ := ctx.Value(claimsKey).(*Claims)
	return c
}

// IsInternal 判断当前 context 是否携带显式内部服务主体（auth.WithInternal 注入）。
// 无 claims 的裸 context 不视为内部调用，鉴权逻辑必须按默认拒绝处理。
func IsInternal(ctx context.Context) bool {
	c := FromContext(ctx)
	return c != nil && c.Internal
}

// RoleTable 路由 pattern -> 所需角色（key 为 "METHOD path" 单空格形式，
// path 用 go-zero 语法 :id，如 "GET /api/v1/tasks/:id"；admin 角色在中间件内全通）。
type RoleTable map[string][]string

// AuthMiddleware 返回绑定指定角色的 per-route 鉴权中间件（静态角色回退路径）。
// 每条路由用自己的角色列表构造，彻底避免"按 URL 反查 pattern"的脆弱匹配：
// 参数化路由（:id/:name/:version）天然无法用具体路径命中 RoleTable。
// 免鉴权端点（/metrics、/auth/login、/healthz、/readyz、/v1/*）由 routes.go 单独注册、不包裹本中间件。
func (s *Service) AuthMiddleware(roles []string) func(http.HandlerFunc) http.HandlerFunc {
	return s.middleware(nil, roles, false)
}

// AuthMiddlewareWithPermission 返回按动态权限码鉴权的 per-route 中间件。
// requiredPermissions 为任一命中即放行；包含 "*" 表示只需通过 JWT 校验（如 /auth/me）。
// 若未注入 PermissionResolver（例如旧测试或未启用用户仓储），自动回退到 fallbackRoles 静态角色校验。
func (s *Service) AuthMiddlewareWithPermission(requiredPermissions []string, fallbackRoles []string) func(http.HandlerFunc) http.HandlerFunc {
	return s.middleware(requiredPermissions, fallbackRoles, true)
}

func (s *Service) middleware(requiredPermissions []string, roles []string, usePermissions bool) func(http.HandlerFunc) http.HandlerFunc {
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

			// Token 在每次请求时校验 token_version：改角色/改密后服务端自增版本号，
			// 旧 JWT 立即失效（无需等待自然过期）；查询失败按 401 fail-closed。
			if s.versionCheck != nil {
				current, verr := s.versionCheck(r.Context(), claims.Subject)
				if verr != nil || current != claims.TokenVersion {
					writeAuthErr(w, http.StatusUnauthorized, "token revoked")
					return
				}
			}

			// admin 全通；其余按动态权限（如已配置解析器）或静态角色校验。
			if hasRole(claims.Roles, "admin") {
				next.ServeHTTP(w, r.WithContext(WithClaims(r.Context(), claims)))
				return
			}

			// 权限模式下路由未登记 RoutePermissions：统一 fail-closed，绝不回退旧 RoleTable 放行。
			if usePermissions && len(requiredPermissions) == 0 {
				writeAuthErr(w, http.StatusForbidden, "route permission not configured")
				return
			}
			// "*" 只要求已登录（例如 GET /auth/me：零权限用户也需要能读取自身信息）。
			if usePermissions && contains(requiredPermissions, "*") {
				next.ServeHTTP(w, r.WithContext(WithClaims(r.Context(), claims)))
				return
			}

			if usePermissions && s.permissions != nil && len(requiredPermissions) > 0 {
				perms, perr := s.permissions(r.Context(), claims.Roles)
				if perr != nil {
					writeAuthErr(w, http.StatusForbidden, "permission lookup failed")
					return
				}
				if containsAny(perms, requiredPermissions) {
					next.ServeHTTP(w, r.WithContext(WithClaims(r.Context(), claims)))
					return
				}
				writeAuthErr(w, http.StatusForbidden, "insufficient permission")
				return
			}

			// 静态角色回退（兼容未配置权限解析器的场景）
			for _, role := range roles {
				if hasRole(claims.Roles, role) {
					next.ServeHTTP(w, r.WithContext(WithClaims(r.Context(), claims)))
					return
				}
			}
			writeAuthErr(w, http.StatusForbidden, "insufficient role")
		}
	}
}

func contains(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

func containsAny(have []string, required []string) bool {
	for _, r := range required {
		if contains(have, r) {
			return true
		}
	}
	return false
}

// hasRole 判断角色列表是否含目标角色
func hasRole(roles []string, target string) bool {
	return contains(roles, target)
}

// writeAuthErr 写鉴权失败响应（统一 envelope 格式）
func writeAuthErr(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(types.Envelope{Code: status, Msg: msg, Data: nil})
}
