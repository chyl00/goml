package handler

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/zeromicro/go-zero/rest/pathvar"

	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
)

// uploadMaxBytes 数据集单次上传体积上限（256MB）：MaxBytesReader 超限返回 413。
const uploadMaxBytes = 256 << 20

// DatasetCreateHandler POST /api/v1/datasets —— 注册数据集
func DatasetCreateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CreateDatasetReq
		if err := decodeJSONBody(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		l := logic.NewDatasetLogic(r.Context(), svcCtx)
		d, err := l.Create(req)
		if err != nil {
			WriteLogicError(w, err, "create dataset failed", "dataset logic")
			return
		}
		errcode.WriteOK(w, http.StatusCreated, d)
	}
}

// DatasetListHandler GET /api/v1/datasets?projectId=&limit=&offset= —— 数据集分页列表
func DatasetListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		offset, _ := strconv.Atoi(q.Get("offset"))
		l := logic.NewDatasetLogic(r.Context(), svcCtx)
		items, err := l.List(q.Get("projectId"), limit, offset)
		if err != nil {
			WriteLogicError(w, err, "list datasets failed", "dataset logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, items)
	}
}

// DatasetGetHandler GET /api/v1/datasets/:id —— 数据集详情
func DatasetGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathvar.Vars(r)["id"]
		if id == "" {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "id is required")
			return
		}
		l := logic.NewDatasetLogic(r.Context(), svcCtx)
		d, err := l.Get(id)
		if err != nil {
			WriteLogicError(w, err, "get dataset failed", "dataset logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, d)
	}
}

// DatasetDeleteHandler DELETE /api/v1/datasets/:id —— 删除数据集（MinIO 对象前缀 + DB）
func DatasetDeleteHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathvar.Vars(r)["id"]
		if id == "" {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "id is required")
			return
		}
		l := logic.NewDatasetLogic(r.Context(), svcCtx)
		if err := l.Delete(id); err != nil {
			WriteLogicError(w, err, "delete dataset failed", "dataset logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]bool{"deleted": true})
	}
}

// DatasetUploadVersionHandler POST /api/v1/datasets/:id/versions —— multipart 上传新版本
// form 字段：file（数据文件，jsonl/csv）+ changeSummary（可选，变更说明）。
// 上传后服务端流式写入 MinIO 并解析统计（Schema/行数/标签分布/坏行样本），生成 vN 版本快照。
func DatasetUploadVersionHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathvar.Vars(r)["id"]
		if id == "" {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "id is required")
			return
		}
		// 体积上限：超限 http.MaxBytesReader 触发 413（先于 multipart 解析，避免大文件全量读入内存）
		r.Body = http.MaxBytesReader(w, r.Body, uploadMaxBytes)
		file, header, err := r.FormFile("file")
		if err != nil {
			if strings.Contains(err.Error(), "http: request body too large") {
				errcode.WriteError(w, errcode.ErrInvalidRequest, "upload too large (max 256MB)")
				return
			}
			errcode.WriteError(w, errcode.ErrInvalidRequest, "file field is required")
			return
		}
		defer file.Close()
		changeSummary := r.FormValue("changeSummary")
		l := logic.NewDatasetLogic(r.Context(), svcCtx)
		v, err := l.UploadVersion(id, header.Filename, changeSummary, file, header.Header.Get("Content-Type"))
		if err != nil {
			WriteLogicError(w, err, "upload dataset version failed", "dataset logic")
			return
		}
		errcode.WriteOK(w, http.StatusCreated, v)
	}
}

// DatasetListVersionsHandler GET /api/v1/datasets/:id/versions —— 版本列表（倒序）
func DatasetListVersionsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathvar.Vars(r)["id"]
		if id == "" {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "id is required")
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		l := logic.NewDatasetLogic(r.Context(), svcCtx)
		items, err := l.ListVersions(id, limit)
		if err != nil {
			WriteLogicError(w, err, "list dataset versions failed", "dataset logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, items)
	}
}

// DatasetVersionHandler GET /api/v1/datasets/:id/versions/:version —— 版本详情
func DatasetVersionHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars := pathvar.Vars(r)
		l := logic.NewDatasetLogic(r.Context(), svcCtx)
		v, err := l.GetVersion(vars["id"], vars["version"])
		if err != nil {
			WriteLogicError(w, err, "get dataset version failed", "dataset logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, v)
	}
}

// DatasetPreviewHandler GET /api/v1/datasets/:id/versions/:version/preview?offset=&limit= —— 分页预览样本
func DatasetPreviewHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars := pathvar.Vars(r)
		q := r.URL.Query()
		offset, _ := strconv.Atoi(q.Get("offset"))
		limit, _ := strconv.Atoi(q.Get("limit"))
		l := logic.NewDatasetLogic(r.Context(), svcCtx)
		resp, err := l.Preview(vars["id"], vars["version"], offset, limit)
		if err != nil {
			WriteLogicError(w, err, "preview dataset version failed", "dataset logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}
