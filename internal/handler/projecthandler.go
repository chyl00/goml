package handler

import (
	"net/http"
	"strconv"

	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
)

// ProjectCreateHandler POST /api/v1/projects
func ProjectCreateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CreateProjectReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		l := logic.NewProjectLogic(r.Context(), svcCtx)
		p, err := l.Create(req)
		if err != nil {
			WriteLogicError(w, err, "create project failed", "project logic")
			return
		}
		errcode.WriteOK(w, http.StatusCreated, p)
	}
}

// ProjectListHandler GET /api/v1/projects
func ProjectListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		offset, _ := strconv.Atoi(q.Get("offset"))
		l := logic.NewProjectLogic(r.Context(), svcCtx)
		projects, err := l.List(limit, offset)
		if err != nil {
			WriteLogicError(w, err, "list projects failed", "project logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, projects)
	}
}

// ProjectGetHandler GET /api/v1/projects/:id
func ProjectGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathvar.Vars(r)["id"]
		l := logic.NewProjectLogic(r.Context(), svcCtx)
		p, err := l.Get(id)
		if err != nil {
			WriteLogicError(w, err, "get project failed", "project logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, p)
	}
}

// ProjectUpdateHandler PUT /api/v1/projects/:id
func ProjectUpdateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.UpdateProjectReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		l := logic.NewProjectLogic(r.Context(), svcCtx)
		p, err := l.Update(req)
		if err != nil {
			WriteLogicError(w, err, "update project failed", "project logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, p)
	}
}

// ProjectDeleteHandler DELETE /api/v1/projects/:id
func ProjectDeleteHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathvar.Vars(r)["id"]
		l := logic.NewProjectLogic(r.Context(), svcCtx)
		if err := l.Delete(id); err != nil {
			WriteLogicError(w, err, "delete project failed", "project logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]bool{"deleted": true})
	}
}
