// Package handler 的用户与角色管理：用户列表/创建/角色分配 + 角色 CRUD/权限分配。
// 权限由 RoleTable + AuthMiddleware（动态权限码）保证；业务校验与仓储访问全部下沉到 logic.UserLogic。
package handler // handler 层：传输适配，不含业务逻辑

import (
	"errors"
	"log"
	"net/http"

	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
	"base/internal/validation"
)

// KnownRoles 内置角色名称（保留导出兼容；实际校验以 roles 表为准）。
var KnownRoles = logic.KnownRoles

// UserListHandler GET /api/v1/users —— 用户列表（limit/offset 通过 httpx.Parse + 全局验证器校验）
func UserListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.UserListReq
		if err := parseRequest(r, &req); err != nil {
			writeRequestError(w, err)
			return
		}
		items, total, err := logic.NewUserLogic(r.Context(), svcCtx).ListUsers(req.Limit, req.Offset)
		if err != nil {
			errcode.WriteError(w, errcode.ErrInternal, "加载用户列表失败，请稍后重试")
			return
		}
		errcode.WriteOK(w, http.StatusOK, types.UserListResp{Items: nonNilSlice(items), Total: total})
	}
}

// UserCreateHandler POST /api/v1/users —— 管理员创建用户
func UserCreateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CreateUserReq
		if err := parseRequest(r, &req); err != nil {
			writeRequestError(w, err)
			return
		}
		id, err := logic.NewUserLogic(r.Context(), svcCtx).CreateUserWithProfile(logic.UserProfileParams{
			Username: req.Username, Password: req.Password, Email: req.Email, Phone: req.Phone,
			Age: req.Age, Gender: req.Gender, Status: req.Status, Roles: req.Roles,
		})
		if err != nil {
			writeUserCreateError(w, err)
			return
		}
		errcode.WriteOK(w, http.StatusCreated, types.RegisterResp{ID: id})
	}
}

// UserUpdateHandler PUT /api/v1/users/:id —— 管理员更新用户资料/状态
func UserUpdateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.UpdateUserReq
		if err := parseRequest(r, &req); err != nil {
			writeRequestError(w, err)
			return
		}
		if req.ID == "" {
			req.ID = pathvar.Vars(r)["id"]
		}
		err := logic.NewUserLogic(r.Context(), svcCtx).UpdateUserProfile(req.ID, &req)
		if err != nil {
			var ve *validation.Error
			switch {
			case errors.As(err, &ve):
				errcode.WriteError(w, errcode.ErrValidation, ve.Message)
			case errors.Is(err, logic.ErrInvalidArgument):
				errcode.WriteError(w, errcode.ErrValidation, cleanLogicErrorMessage(err, logic.ErrInvalidArgument))
			case errors.Is(err, logic.ErrUsernameTaken):
				errcode.WriteError(w, errcode.ErrValidation, "用户名已被使用")
			case errors.Is(err, logic.ErrEmailTaken):
				errcode.WriteError(w, errcode.ErrValidation, "邮箱已被使用")
			case errors.Is(err, logic.ErrPhoneTaken):
				errcode.WriteError(w, errcode.ErrValidation, "手机号已被使用")
			case errors.Is(err, logic.ErrForbidden):
				errcode.WriteError(w, errcode.ErrForbidden, cleanLogicErrorMessage(err, logic.ErrForbidden))
			case errors.Is(err, logic.ErrConflict):
				errcode.WriteError(w, errcode.ErrConflict, cleanLogicErrorMessage(err, logic.ErrConflict))
			case errors.Is(err, logic.ErrUserNotFound):
				errcode.WriteError(w, errcode.ErrNotFound, "用户不存在")
			default:
				errcode.WriteError(w, errcode.ErrInternal, "更新用户失败，请稍后重试")
			}
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]any{"ok": true})
	}
}

// UserDeleteHandler DELETE /api/v1/users/:id —— 管理员软删除用户
func UserDeleteHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathvar.Vars(r)["id"]
		if err := logic.NewUserLogic(r.Context(), svcCtx).DeleteUser(id); err != nil {
			switch {
			case errors.Is(err, logic.ErrInvalidArgument):
				errcode.WriteError(w, errcode.ErrValidation, cleanLogicErrorMessage(err, logic.ErrInvalidArgument))
			case errors.Is(err, logic.ErrForbidden):
				errcode.WriteError(w, errcode.ErrForbidden, cleanLogicErrorMessage(err, logic.ErrForbidden))
			case errors.Is(err, logic.ErrConflict):
				errcode.WriteError(w, errcode.ErrConflict, cleanLogicErrorMessage(err, logic.ErrConflict))
			case errors.Is(err, logic.ErrUserNotFound):
				errcode.WriteError(w, errcode.ErrNotFound, "用户不存在")
			case errors.Is(err, logic.ErrUserStoreUnavailable):
				errcode.WriteError(w, errcode.ErrServiceUnavailable, "用户服务暂时不可用，请稍后重试")
			default:
				log.Printf("delete user: %v", err)
				errcode.WriteError(w, errcode.ErrInternal, "删除用户失败，请稍后重试")
			}
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]bool{"deleted": true})
	}
}

// UserRolesHandler PUT /api/v1/users/:id/roles —— 更新用户角色
func UserRolesHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.UpdateRolesReq
		if err := parseRequest(r, &req); err != nil {
			writeRequestError(w, err)
			return
		}
		err := logic.NewUserLogic(r.Context(), svcCtx).UpdateUserRoles(req.ID, req.Roles)
		if err != nil {
			switch {
			case errors.Is(err, logic.ErrForbidden):
				errcode.WriteError(w, errcode.ErrForbidden, cleanLogicErrorMessage(err, logic.ErrForbidden))
			case errors.Is(err, logic.ErrConflict):
				errcode.WriteError(w, errcode.ErrConflict, cleanLogicErrorMessage(err, logic.ErrConflict))
			case errors.Is(err, logic.ErrInvalidArgument):
				errcode.WriteError(w, errcode.ErrValidation, cleanLogicErrorMessage(err, logic.ErrInvalidArgument))
			case errors.Is(err, logic.ErrUserNotFound):
				errcode.WriteError(w, errcode.ErrNotFound, "用户不存在")
			default:
				errcode.WriteError(w, errcode.ErrInternal, "更新用户角色失败，请稍后重试")
			}
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]any{"ok": true})
	}
}

// RolesHandler GET /api/v1/roles —— 角色列表（含内置标记与已分配权限码）
func RolesHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		out, err := logic.NewUserLogic(r.Context(), svcCtx).ListRoles()
		if err != nil {
			errcode.WriteError(w, errcode.ErrInternal, "加载角色列表失败，请稍后重试")
			return
		}
		errcode.WriteOK(w, http.StatusOK, nonNilSlice(out))
	}
}

// PermissionsHandler GET /api/v1/permissions —— 权限目录（角色权限分配页分组数据源）
func PermissionsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		out := logic.NewUserLogic(r.Context(), svcCtx).ListPermissions()
		errcode.WriteOK(w, http.StatusOK, nonNilSlice(out))
	}
}

// RoleCreateHandler POST /api/v1/roles —— 创建自定义角色
func RoleCreateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CreateRoleReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求体格式错误，请检查提交的数据")
			return
		}
		err := logic.NewUserLogic(r.Context(), svcCtx).CreateRole(req.Name, req.Description, req.Permissions)
		if err != nil {
			writeRoleError(w, err, "create role failed")
			return
		}
		errcode.WriteOK(w, http.StatusCreated, map[string]any{"ok": true, "name": req.Name})
	}
}

// RoleUpdateHandler PUT /api/v1/roles/:name —— 更新角色说明与权限（admin 权限锁定全量）
func RoleUpdateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.UpdateRoleReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求参数无效，请检查后重试")
			return
		}
		if req.Name == "" {
			req.Name = pathvar.Vars(r)["name"]
		}
		err := logic.NewUserLogic(r.Context(), svcCtx).UpdateRole(req.Name, req.Description, req.Permissions)
		if err != nil {
			writeRoleError(w, err, "update role failed")
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]any{"ok": true, "name": req.Name})
	}
}

// RoleDeleteHandler DELETE /api/v1/roles/:name —— 删除自定义角色
func RoleDeleteHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := pathvar.Vars(r)["name"]
		if err := logic.NewUserLogic(r.Context(), svcCtx).DeleteRole(name); err != nil {
			writeRoleError(w, err, "delete role failed")
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]bool{"deleted": true})
	}
}

// writeRoleError 统一角色管理接口错误映射。
func writeRoleError(w http.ResponseWriter, err error, defaultMsg string) {
	switch {
	case errors.Is(err, logic.ErrForbidden):
		errcode.WriteError(w, errcode.ErrForbidden, cleanLogicErrorMessage(err, logic.ErrForbidden))
	case errors.Is(err, logic.ErrInvalidArgument):
		errcode.WriteError(w, errcode.ErrInvalidRequest, cleanLogicErrorMessage(err, logic.ErrInvalidArgument))
	case errors.Is(err, logic.ErrRoleNotFound):
		errcode.WriteError(w, errcode.ErrNotFound, "角色不存在")
	case errors.Is(err, logic.ErrRoleExists):
		errcode.WriteError(w, errcode.ErrConflict, "角色已存在，请换一个名称")
	case errors.Is(err, logic.ErrRoleBuiltin):
		errcode.WriteError(w, errcode.ErrConflict, "内置角色不能删除")
	case errors.Is(err, logic.ErrRoleInUse):
		errcode.WriteError(w, errcode.ErrConflict, "该角色仍分配给用户，请先解除后再删除")
	case errors.Is(err, logic.ErrUserStoreUnavailable):
		errcode.WriteError(w, errcode.ErrServiceUnavailable, "角色数据暂时不可用，请稍后重试")
	default:
		log.Printf("role management: %s: %v", defaultMsg, err)
		errcode.WriteError(w, errcode.ErrInternal, "角色操作失败，请稍后重试")
	}
}
