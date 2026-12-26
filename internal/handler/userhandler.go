// Package handler 的用户管理：列表/创建/角色分配（admin 专属）。
// 权限由 RoleTable + AuthMiddleware 保证（本 handler 不重复校验）。
package handler // handler 层：传输适配，不含业务逻辑

import (
	"net/http"
	"strconv"

	"github.com/zeromicro/go-zero/rest/httpx" // go-zero HTTP 工具
	"golang.org/x/crypto/bcrypt"              // bcrypt 密码哈希

	"base/internal/errcode" // 统一错误码枚举与响应
	"base/internal/store"   // 哨兵错误：ErrUserNotFound / ErrUserExists
	"base/internal/svc"     // 依赖容器
	"base/internal/types"   // HTTP 契约
)

// KnownRoles 角色白名单（角色分配只允许这三种，防脏数据）
var KnownRoles = map[string]bool{"admin": true, "submit": true, "viewer": true}

// UserListHandler GET /api/v1/users —— 用户列表（分页：limit/offset，默认 50）
func UserListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		users, err := svcCtx.UserStore.ListUsers(r.Context(), limit, offset)
		if err != nil {
			errcode.WriteError(w, errcode.ErrInternal, "list users failed")
			return
		}
		items := make([]types.UserRowResp, 0, len(users))
		for _, u := range users {
			items = append(items, types.UserRowResp{
				ID: u.ID, Username: u.Username, Roles: u.Roles, Email: u.Email, CreatedAt: u.CreatedAt,
			})
		}
		errcode.WriteOK(w, http.StatusOK, types.UserListResp{Items: items, Total: len(items)})
	}
}

// UserCreateHandler POST /api/v1/users —— 管理员创建用户
func UserCreateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CreateUserReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		if !validUsername(req.Username) || len(req.Password) < 8 {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "username 3-32 chars; password >= 8 chars")
			return
		}
		roles := req.Roles
		if len(roles) == 0 {
			roles = []string{"viewer"}
		}
		for _, role := range roles {
			if !KnownRoles[role] {
				errcode.WriteError(w, errcode.ErrInvalidRequest, "unknown role: "+role)
				return
			}
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		if err != nil {
			errcode.WriteError(w, errcode.ErrInternal, "hash password failed")
			return
		}
		id, err := svcCtx.UserStore.CreateUser(r.Context(), req.Username, string(hash), roles, req.Email)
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

// UserRolesHandler PUT /api/v1/users/:id/roles —— 更新用户角色
func UserRolesHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.UpdateRolesReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid request")
			return
		}
		if len(req.Roles) == 0 {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "roles must not be empty")
			return
		}
		for _, role := range req.Roles {
			if !KnownRoles[role] {
				errcode.WriteError(w, errcode.ErrInvalidRequest, "unknown role: "+role)
				return
			}
		}
		id, err := strconv.ParseInt(req.ID, 10, 64)
		if err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid user id")
			return
		}
		if err := svcCtx.UserStore.UpdateUserRoles(r.Context(), id, req.Roles); err != nil {
			if err == store.ErrUserNotFound {
				errcode.WriteError(w, errcode.ErrNotFound, "user not found")
				return
			}
			errcode.WriteError(w, errcode.ErrInternal, "update roles failed")
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]any{"ok": true})
	}
}

// RolesHandler GET /api/v1/roles —— 角色注册表（角色管理页数据源）
func RolesHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		roles, err := svcCtx.UserStore.ListRoles(r.Context())
		if err != nil {
			errcode.WriteError(w, errcode.ErrInternal, "list roles failed")
			return
		}
		out := make([]types.RoleRowResp, 0, len(roles))
		for _, role := range roles {
			out = append(out, types.RoleRowResp{Name: role.Name, Description: role.Description})
		}
		errcode.WriteOK(w, http.StatusOK, out)
	}
}
