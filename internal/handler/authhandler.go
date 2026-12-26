// Package handler 的鉴权入口：登录签发 JWT。
// 登录 handler 特殊：不需要 svcCtx 的业务数据，只依赖 UserStore（查凭据）+ auth.Service（签发）。
package handler // handler 层：传输适配，不含业务逻辑

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/rest/httpx" // go-zero HTTP 工具
	"golang.org/x/crypto/bcrypt"              // bcrypt 密码哈希

	"base/internal/auth"      // JWT 签发/验签服务
	"base/internal/constants" // DevToken 等集中常量
	"base/internal/errcode"   // 统一错误码枚举与响应
	"base/internal/store"     // 哨兵错误：ErrUserNotFound / ErrUserExists / ErrInvalidToken
	"base/internal/svc"       // 依赖容器
	"base/internal/types"     // HTTP 契约
)

// LoginHandler POST /api/v1/auth/login —— 用户登录，签发 JWT
// 请求：{username, password}；响应：{token: "eyJhbGci..."}
// 流程：查 users 表 → bcrypt.CompareHashAndPassword 比对密码 → authSvc.Issue 签发 JWT
func LoginHandler(svcCtx *svc.ServiceContext, authSvc *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.LoginReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}

		// dev 模式：无 secret，不签发，返回占位 token（请求仍免鉴权）
		if authSvc == nil || svcCtx.UserStore == nil {
			errcode.WriteOK(w, http.StatusOK, types.LoginResp{Token: constants.DevToken})
			return
		}

		// 查 users 表：按 username 查 password_hash + roles
		user, err := svcCtx.UserStore.GetUserByUsername(r.Context(), req.Username)
		if err != nil {
			if err == store.ErrUserNotFound {
				errcode.WriteError(w, errcode.ErrUnauthorized, "invalid credentials")
				return
			}
			errcode.WriteError(w, errcode.ErrInternal, "user lookup failed")
			return
		}

		// bcrypt 比对密码（GenerateFromPassword 哈希，CompareHashAndPassword 校验）
		if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.Password)); err != nil {
			errcode.WriteError(w, errcode.ErrUnauthorized, "invalid credentials")
			return
		}

		// 签发 JWT
		token, err := authSvc.Issue(user.Username, user.Roles)
		if err != nil {
			errcode.WriteError(w, errcode.ErrInternal, "token issue failed")
			return
		}

		errcode.WriteOK(w, http.StatusOK, types.LoginResp{Token: token})
	}
}

// MeHandler GET /api/v1/auth/me —— 当前登录用户信息（从 JWT claims 直出）
func MeHandler(svcCtx *svc.ServiceContext, authSvc *auth.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if authSvc == nil {
			errcode.WriteOK(w, http.StatusOK, types.MeResp{Username: "dev", Roles: []string{"admin"}})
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
		errcode.WriteOK(w, http.StatusOK, types.MeResp{Username: claims.Subject, Roles: roles})
	}
}

// RegisterHandler POST /api/v1/auth/register —— 用户注册（默认角色 viewer）
func RegisterHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if svcCtx.UserStore == nil {
			errcode.WriteError(w, errcode.ErrServiceUnavailable, "user store unavailable")
			return
		}
		var req types.RegisterReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		if !validUsername(req.Username) || len(req.Password) < 8 {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "username must be 3-32 chars (letters/digits/underscore); password >= 8 chars")
			return
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		if err != nil {
			errcode.WriteError(w, errcode.ErrInternal, "hash password failed")
			return
		}
		id, err := svcCtx.UserStore.CreateUser(r.Context(), req.Username, string(hash), []string{"viewer"}, req.Email)
		if err != nil {
			if err == store.ErrUserExists {
				errcode.WriteError(w, errcode.ErrConflict, "username already registered")
				return
			}
			errcode.WriteError(w, errcode.ErrInternal, "create user failed")
			return
		}
		errcode.WriteOK(w, http.StatusCreated, types.RegisterResp{ID: id})
	}
}

// ForgotHandler POST /api/v1/auth/forgot-password —— 发起密码找回
// 生产模式不泄露用户是否存在（统一返回成功）；dev 模式回传令牌（无邮件通道降级）
func ForgotHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if svcCtx.UserStore == nil {
			errcode.WriteOK(w, http.StatusOK, types.ForgotResp{})
			return
		}
		var req types.ForgotReq
		if err := httpx.Parse(r, &req); err != nil || strings.TrimSpace(req.Username) == "" {
			errcode.WriteOK(w, http.StatusOK, types.ForgotResp{})
			return
		}
		// 无论用户是否存在都返回成功（防枚举）
		if _, err := svcCtx.UserStore.GetUserByUsername(r.Context(), req.Username); err != nil {
			errcode.WriteOK(w, http.StatusOK, types.ForgotResp{})
			return
		}
		token, err := randomToken(32)
		if err != nil {
			errcode.WriteError(w, errcode.ErrInternal, "generate reset token failed")
			return
		}
		if err := svcCtx.UserStore.CreateResetToken(r.Context(), req.Username, token, time.Now().Add(30*time.Minute)); err != nil {
			errcode.WriteError(w, errcode.ErrInternal, "create reset token failed")
			return
		}
		// dev 模式（auth.devResetToken=true，无邮件通道）：回传令牌供前端演示；
		// 生产模式只返回成功——令牌经邮件/内部通道下发，否则任意用户可重置他人密码。
		if svcCtx.Config.Auth.DevResetToken {
			errcode.WriteOK(w, http.StatusOK, types.ForgotResp{Token: token})
			return
		}
		errcode.WriteOK(w, http.StatusOK, types.ForgotResp{})
	}
}

// ResetHandler POST /api/v1/auth/reset-password —— 凭令牌重置密码
func ResetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if svcCtx.UserStore == nil {
			errcode.WriteError(w, errcode.ErrServiceUnavailable, "user store unavailable")
			return
		}
		var req types.ResetReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		if len(req.Password) < 8 {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "password must be >= 8 chars")
			return
		}
		username, err := svcCtx.UserStore.ConsumeResetToken(r.Context(), req.Token)
		if err != nil {
			if err == store.ErrInvalidToken {
				errcode.WriteError(w, errcode.ErrInvalidRequest, "reset token invalid or expired")
				return
			}
			errcode.WriteError(w, errcode.ErrInternal, "consume reset token failed")
			return
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		if err != nil {
			errcode.WriteError(w, errcode.ErrInternal, "hash password failed")
			return
		}
		if err := svcCtx.UserStore.UpdateUserPassword(r.Context(), username, string(hash)); err != nil {
			if err == store.ErrUserNotFound {
				errcode.WriteError(w, errcode.ErrNotFound, "user not found")
				return
			}
			errcode.WriteError(w, errcode.ErrInternal, "update password failed")
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]any{"ok": true})
	}
}

// validUsername 用户名规则：3-32 位字母/数字/下划线
func validUsername(name string) bool {
	if len(name) < 3 || len(name) > 32 {
		return false
	}
	for _, c := range name {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_':
		default:
			return false
		}
	}
	return true
}

// randomToken 生成密码学安全的十六进制令牌；rand 失败时返回错误（fail-closed，
// 不用可预测的时间戳回退——否则重置令牌可被枚举，配合找回接口直接接管账户）
func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
