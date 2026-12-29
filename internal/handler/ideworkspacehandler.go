package handler

import (
	"net/http"
	"strconv"

	"github.com/zeromicro/go-zero/rest/pathvar"

	"base/internal/auth"
	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
)

// WorkspaceCreateHandler POST /api/v1/workspaces —— 创建工作空间
func WorkspaceCreateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CreateWorkspaceReq
		if err := decodeJSONBody(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		userID := ""
		if claims := auth.FromContext(r.Context()); claims != nil {
			userID = claims.Subject
		}
		l := logic.NewIDEWorkspaceLogic(r.Context(), svcCtx)
		ws, err := l.Create(req, userID)
		if err != nil {
			WriteLogicError(w, err, "create workspace failed", "workspace logic")
			return
		}
		errcode.WriteOK(w, http.StatusCreated, ws)
	}
}

// WorkspaceListHandler GET /api/v1/workspaces —— 工作空间列表
func WorkspaceListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		offset, _ := strconv.Atoi(q.Get("offset"))
		userID := ""
		if claims := auth.FromContext(r.Context()); claims != nil {
			userID = claims.Subject
		}
		l := logic.NewIDEWorkspaceLogic(r.Context(), svcCtx)
		items, err := l.List(userID, limit, offset)
		if err != nil {
			WriteLogicError(w, err, "list workspaces failed", "workspace logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, nonNilSlice(items))
	}
}

// WorkspaceGetHandler GET /api/v1/workspaces/:id —— 工作空间详情
func WorkspaceGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathvar.Vars(r)["id"]
		l := logic.NewIDEWorkspaceLogic(r.Context(), svcCtx)
		ws, err := l.Get(id)
		if err != nil {
			WriteLogicError(w, err, "get workspace failed", "workspace logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, ws)
	}
}

// WorkspaceUpdateHandler PUT /api/v1/workspaces/:id —— 更新工作空间
func WorkspaceUpdateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathvar.Vars(r)["id"]
		var req types.UpdateWorkspaceReq
		if err := decodeJSONBody(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		l := logic.NewIDEWorkspaceLogic(r.Context(), svcCtx)
		ws, err := l.Update(id, req)
		if err != nil {
			WriteLogicError(w, err, "update workspace failed", "workspace logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, ws)
	}
}

// WorkspaceDeleteHandler DELETE /api/v1/workspaces/:id —— 删除工作空间
func WorkspaceDeleteHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathvar.Vars(r)["id"]
		l := logic.NewIDEWorkspaceLogic(r.Context(), svcCtx)
		if err := l.Delete(id); err != nil {
			WriteLogicError(w, err, "delete workspace failed", "workspace logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]bool{"deleted": true})
	}
}
