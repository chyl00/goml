package handler

import (
	"mime"
	"net/http"
	"strconv"

	"github.com/zeromicro/go-zero/rest/pathvar"

	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
)

// ExportCreateHandler POST /api/v1/exports —— 创建导出任务
func ExportCreateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CreateExportJobReq
		if err := decodeJSONBody(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求体格式错误，请检查提交的数据")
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

// ExportGetHandler GET /api/v1/exports/:id —— 导出任务详情
// 兼容旧调用：优先取路径参数 :id，缺失时回退 query ?id=
func ExportGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathvar.Vars(r)["id"]
		if id == "" {
			id = r.URL.Query().Get("id")
		}
		if id == "" {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "缺少必要的 ID 参数")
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
		errcode.WriteOK(w, http.StatusOK, nonNilSlice(items))
	}
}

// ExportDownloadHandler GET /api/v1/exports/:id/download —— 下载已完成的导出归档文件
func ExportDownloadHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathvar.Vars(r)["id"]
		if id == "" {
			id = r.URL.Query().Get("id")
		}
		if id == "" {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "缺少必要的 ID 参数")
			return
		}
		l := logic.NewExportLogic(r.Context(), svcCtx)
		path, filename, err := l.DownloadPath(id)
		if err != nil {
			WriteLogicError(w, err, "download export archive failed", "export logic")
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeFile(w, r, path)
	}
}
