// Package handler 的鉴权入口：登录签发 JWT、注册、密码找回与重置。
// 业务校验/仓储访问在 logic.UserLogic；本文件仅做参数绑定、限流与 HTTP 错误映射。
package handler // handler 层：传输适配，不含业务逻辑

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/zeromicro/go-zero/rest/httpx" // go-zero HTTP 工具

	"base/internal/auth"      // JWT 签发/验签服务
	"base/internal/constants" // DevToken 等集中常量
	"base/internal/errcode"   // 统一错误码枚举与响应
	"base/internal/logic"     // 用户业务逻辑
	"base/internal/svc"       // 依赖容器
	"base/internal/types"     // HTTP 契约
)

// LoginHandler POST /api/v1/auth/login —— 用户登录，签发 JWT
// 请求：{username, password}；响应：{token: "eyJhbGci..."}
// 流程：限流 → logic.Authenticate（查 users + bcrypt 比对）→ authSvc.IssueWithVersion 签发 JWT
func LoginHandler(svcCtx *svc.ServiceContext, authSvc *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.LoginReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}

		ul := logic.NewUserLogic(r.Context(), svcCtx)
		// dev 模式：无 secret 或用户仓储不可用，不签发，返回占位 token（请求仍免鉴权）
		if authSvc == nil || !ul.Available() {
			errcode.WriteOK(w, http.StatusOK, types.LoginResp{Token: constants.DevToken})
			return
		}

		// 账号级失败限流：同一 IP+用户名 5 分钟内最多 10 次尝试，阻止在线暴力破解
		acctKey := loginAccountKey(r, req.Username)
		if ok, retry := authLimiter.allow(acctKey, 10, 5*time.Minute); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			errcode.WriteError(w, errcode.ErrRateLimited, "too many login attempts, please retry later")
			return
		}
		user, err := ul.Authenticate(req.Username, req.Password)
		if err != nil {
			if errors.Is(err, logic.ErrInvalidCredentials) {
				errcode.WriteError(w, errcode.ErrUnauthorized, "invalid credentials")
				return
			}
			errcode.WriteError(w, errcode.ErrInternal, "user lookup failed")
			return
		}
		authLimiter.reset(acctKey)

		// 签发 JWT（携带 token_version，改角色/改密后旧 token 立即失效）
		token, err := authSvc.IssueWithVersion(user.Username, user.Roles, user.TokenVersion)
		if err != nil {
			errcode.WriteError(w, errcode.ErrInternal, "token issue failed")
			return
		}

		errcode.WriteOK(w, http.StatusOK, types.LoginResp{Token: token})
	}
}

// MeHandler GET /api/v1/auth/me —— 当前登录用户信息（roles 来自 JWT，permissions 实时解析）
func MeHandler(svcCtx *svc.ServiceContext, authSvc *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if authSvc == nil {
			errcode.WriteOK(w, http.StatusOK, types.MeResp{
				Username: "dev", Roles: []string{"admin"}, Permissions: auth.AllPermissionKeys(),
			})
			return
		}
		claims := auth.FromContext(r.Context())
		if claims == nil {
			errcode.WriteError(w, errcode.ErrUnauthorized, "not authenticated")
			return
		}
		roles := claims.Roles
		if roles == nil {
			roles = []string{}
		}
		perms, err := authSvc.ResolvePermissions(r.Context(), roles)
		if err != nil {
			errcode.WriteError(w, errcode.ErrInternal, "load permissions failed")
			return
		}
		errcode.WriteOK(w, http.StatusOK, types.MeResp{
			Username: claims.Subject, Roles: roles, Permissions: perms,
		})
	}
}

// RegisterHandler POST /api/v1/auth/register —— 用户注册（默认角色 viewer）
func RegisterHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ul := logic.NewUserLogic(r.Context(), svcCtx)
		if !ul.Available() {
			errcode.WriteError(w, errcode.ErrServiceUnavailable, "user store unavailable")
			return
		}
		var req types.RegisterReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		id, err := ul.Register(req.Username, req.Password, req.Email)
		if err != nil {
			writeUserCreateError(w, err)
			return
		}
		errcode.WriteOK(w, http.StatusCreated, types.RegisterResp{ID: id})
	}
}

// ForgotHandler POST /api/v1/auth/forgot-password —— 发起密码找回
// 生产模式不泄露用户是否存在（统一返回成功）；dev 模式回传令牌（无邮件通道降级）
func ForgotHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.ForgotReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteOK(w, http.StatusOK, types.ForgotResp{})
			return
		}
		token, err := logic.NewUserLogic(r.Context(), svcCtx).ForgotPassword(req.Username)
		if err != nil {
			errcode.WriteError(w, errcode.ErrInternal, "create reset token failed")
			return
		}
		errcode.WriteOK(w, http.StatusOK, types.ForgotResp{Token: token})
	}
}

// ResetHandler POST /api/v1/auth/reset-password —— 凭令牌重置密码
func ResetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ul := logic.NewUserLogic(r.Context(), svcCtx)
		if !ul.Available() {
			errcode.WriteError(w, errcode.ErrServiceUnavailable, "user store unavailable")
			return
		}
		var req types.ResetReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		err := ul.ResetPassword(req.Token, req.Password)
		if err != nil {
			switch {
			case errors.Is(err, logic.ErrInvalidArgument):
				errcode.WriteError(w, errcode.ErrInvalidRequest, logic.ErrInvalidPassword.Error())
			case errors.Is(err, logic.ErrInvalidResetToken):
				errcode.WriteError(w, errcode.ErrInvalidRequest, "reset token invalid or expired")
			case errors.Is(err, logic.ErrUserNotFound):
				errcode.WriteError(w, errcode.ErrNotFound, "user not found")
			default:
				errcode.WriteError(w, errcode.ErrInternal, "update password failed")
			}
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]any{"ok": true})
	}
}
