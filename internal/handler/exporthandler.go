package handler

import (
	"net/http"
	"strconv"

	"github.com/zeromicro/go-zero/rest/httpx"

	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
)

// ExportCreateHandler POST /api/v1/exports —— 创建导出任务
func ExportCreateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CreateExportJobReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		l := logic.NewExportLogic(r.Context(), svcCtx)
		ej, err := l.Create(req)
		if err != nil {
			WriteLogicError(w, err, "create export job failed", "export logic")
			return
		}
		errcode.WriteOK(w, http.StatusCreated, ej)
	}
}

// ExportGetHandler GET /api/v1/exports?id=xxx —— 导出任务详情
func ExportGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("id")
		if id == "" {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "id is required")
			return
		}
		l := logic.NewExportLogic(r.Context(), svcCtx)
		ej, err := l.Get(id)
		if err != nil {
			WriteLogicError(w, err, "get export job failed", "export logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, ej)
	}
}

// ExportListHandler GET /api/v1/exports —— 导出任务列表
func ExportListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		offset, _ := strconv.Atoi(q.Get("offset"))
		l := logic.NewExportLogic(r.Context(), svcCtx)
		items, err := l.List(limit, offset)
		if err != nil {
			WriteLogicError(w, err, "list export jobs failed", "export logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, items)
	}
}
