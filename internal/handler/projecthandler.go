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
		pathID := pathvar.Vars(r)["id"]
		if req.ID == "" {
			req.ID = pathID
		} else if pathID != "" && req.ID != pathID {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "project id in path and body mismatch")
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

// ProjectMembersListHandler GET /api/v1/projects/:id/members
func ProjectMembersListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewProjectLogic(r.Context(), svcCtx)
		members, err := l.ListMembers(pathvar.Vars(r)["id"])
		if err != nil {
			WriteLogicError(w, err, "list project members failed", "project logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, members)
	}
}

// ProjectMemberAddHandler POST /api/v1/projects/:id/members
func ProjectMemberAddHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AddProjectMemberReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		l := logic.NewProjectLogic(r.Context(), svcCtx)
		member, err := l.AddMember(pathvar.Vars(r)["id"], req.Username, req.Role)
		if err != nil {
			WriteLogicError(w, err, "add project member failed", "project logic")
			return
		}
		errcode.WriteOK(w, http.StatusCreated, member)
	}
}

// ProjectMemberRemoveHandler DELETE /api/v1/projects/:id/members/:username
func ProjectMemberRemoveHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewProjectLogic(r.Context(), svcCtx)
		if err := l.RemoveMember(pathvar.Vars(r)["id"], pathvar.Vars(r)["username"]); err != nil {
			WriteLogicError(w, err, "remove project member failed", "project logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]bool{"removed": true})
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
