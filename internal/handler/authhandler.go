// Package handler 的鉴权入口：登录签发 JWT。
// 登录 handler 特殊：不需要 svcCtx 的业务数据，只依赖 UserStore（查凭据）+ auth.Service（签发）。
package handler // handler 层：传输适配，不含业务逻辑

import (
	"net/http"

	"github.com/zeromicro/go-zero/rest/httpx" // go-zero HTTP 工具
	"golang.org/x/crypto/bcrypt"              // bcrypt 密码哈希比对

	"base/internal/auth"      // JWT 签发/验签服务
	"base/internal/constants" // DevToken 等集中常量
	"base/internal/errcode"   // 统一错误码枚举与响应
	"base/internal/store"     // 哨兵错误：ErrUserNotFound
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
