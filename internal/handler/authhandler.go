// Package handler 的鉴权入口：登录签发 JWT、注册、密码找回与重置。
// 业务校验/仓储访问在 logic.UserLogic；本文件仅做参数绑定、限流与 HTTP 错误映射。
package handler // handler 层：传输适配，不含业务逻辑

import (
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"

	"base/internal/auth"      // JWT 签发/验签服务
	"base/internal/constants" // DevToken 等集中常量
	"base/internal/errcode"   // 统一错误码枚举与响应
	"base/internal/logic"     // 用户业务逻辑
	"base/internal/svc"       // 依赖容器
	"base/internal/types"     // HTTP 契约
	"base/internal/validation"
)

// LoginHandler POST /api/v1/auth/login —— 用户登录，签发 JWT
// 请求：{username, password}；响应：{token: "eyJhbGci..."}
// 流程：限流 → logic.Authenticate（查 users + bcrypt 比对）→ authSvc.IssueWithVersion 签发 JWT
func LoginHandler(svcCtx *svc.ServiceContext, authSvc *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.LoginReq
		if err := parseRequest(r, &req); err != nil {
			writeRequestError(w, err)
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
			errcode.WriteError(w, errcode.ErrRateLimited, "登录尝试过于频繁，请稍后再试")
			return
		}
		user, err := ul.Authenticate(req.Username, req.Password)
		if err != nil {
			if errors.Is(err, logic.ErrInvalidCredentials) {
				errcode.WriteError(w, errcode.ErrUnauthorized, "用户名或密码错误")
				return
			}
			if errors.Is(err, logic.ErrUserDisabled) {
				errcode.WriteError(w, errcode.ErrForbidden, "账号已被禁用，请联系管理员")
				return
			}
			errcode.WriteError(w, errcode.ErrInternal, "查询用户失败，请稍后重试")
			return
		}
		authLimiter.reset(acctKey)

		// 签发 JWT（携带 token_version，改角色/改密后旧 token 立即失效）
		token, err := authSvc.IssueWithVersion(user.Username, user.Roles, user.TokenVersion)
		if err != nil {
			errcode.WriteError(w, errcode.ErrInternal, "登录凭证生成失败，请稍后重试")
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
			errcode.WriteError(w, errcode.ErrUnauthorized, "请先登录")
			return
		}
		roles := claims.Roles
		if roles == nil {
			roles = []string{}
		}
		perms, err := authSvc.ResolvePermissions(r.Context(), roles)
		if err != nil {
			errcode.WriteError(w, errcode.ErrInternal, "加载权限列表失败，请稍后重试")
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
			errcode.WriteError(w, errcode.ErrServiceUnavailable, "用户服务暂时不可用，请稍后重试")
			return
		}
		var req types.RegisterReq
		if err := parseRequest(r, &req); err != nil {
			writeRequestError(w, err)
			return
		}
		id, err := ul.RegisterWithProfile(logic.UserProfileParams{
			Username: req.Username, Password: req.Password, Email: req.Email,
			Phone: req.Phone, Age: req.Age, Gender: req.Gender,
		})
		if err != nil {
			writeUserCreateError(w, err)
			return
		}
		errcode.WriteOK(w, http.StatusCreated, types.RegisterResp{ID: id})
	}
}

// ForgotHandler POST /api/v1/auth/forgot-password —— 发起密码找回
// - dev 模式（auth.devResetToken=true）回传令牌，便于本地演示；
// - 邮件模式：已配置 SMTP 时发送重置链接，统一返回成功不泄露账号是否存在；
// - 未配置邮件服务时明确返回 503，避免前端展示“邮件已发送”的空承诺。
func ForgotHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.ForgotReq
		if err := parseRequest(r, &req); err != nil {
			writeRequestError(w, err)
			return
		}
		token, err := logic.NewUserLogic(r.Context(), svcCtx).ForgotPassword(req.Username)
		if err != nil {
			switch {
			case errors.Is(err, logic.ErrPasswordResetUnavailable):
				errcode.WriteError(w, errcode.ErrServiceUnavailable, "当前环境未启用邮件服务，请联系管理员重置密码")
			case errors.Is(err, logic.ErrPasswordResetEmailMissing):
				errcode.WriteError(w, errcode.ErrInvalidRequest, "该账号未绑定邮箱，请联系管理员重置密码")
			default:
				log.Printf("forgot password: %v", err)
				errcode.WriteError(w, errcode.ErrInternal, "发送重置邮件失败，请稍后重试")
			}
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
			errcode.WriteError(w, errcode.ErrServiceUnavailable, "用户服务暂时不可用，请稍后重试")
			return
		}
		var req types.ResetReq
		if err := parseRequest(r, &req); err != nil {
			writeRequestError(w, err)
			return
		}
		err := ul.ResetPassword(req.Token, req.Password)
		if err != nil {
			var ve *validation.Error
			switch {
			case errors.As(err, &ve):
				errcode.WriteError(w, errcode.ErrValidation, ve.Message)
			case errors.Is(err, logic.ErrInvalidArgument):
				errcode.WriteError(w, errcode.ErrValidation, "密码长度需为 6-30 位")
			case errors.Is(err, logic.ErrInvalidResetToken):
				errcode.WriteError(w, errcode.ErrValidation, "重置令牌无效或已过期")
			case errors.Is(err, logic.ErrUserNotFound):
				errcode.WriteError(w, errcode.ErrNotFound, "用户不存在")
			default:
				errcode.WriteError(w, errcode.ErrInternal, "更新密码失败，请稍后重试")
			}
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]any{"ok": true})
	}
}
