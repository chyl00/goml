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

// ModelVersionCreateHandler POST /api/v1/model-versions —— 创建模型版本
func ModelVersionCreateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CreateModelVersionReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		l := logic.NewModelVersionLogic(r.Context(), svcCtx)
		mv, err := l.Create(req)
		if err != nil {
			WriteLogicError(w, err, "create model version failed", "model version logic")
			return
		}
		errcode.WriteOK(w, http.StatusCreated, mv)
	}
}

// ModelVersionGetHandler GET /api/v1/model-versions/:id —— 模型版本详情
func ModelVersionGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("id")
		if id == "" {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "id is required")
			return
		}
		l := logic.NewModelVersionLogic(r.Context(), svcCtx)
		mv, err := l.Get(id)
		if err != nil {
			WriteLogicError(w, err, "get model version failed", "model version logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, mv)
	}
}

// ModelVersionListHandler GET /api/v1/model-versions —— 模型版本列表
func ModelVersionListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		modelName := q.Get("modelName")
		limit, _ := strconv.Atoi(q.Get("limit"))
		offset, _ := strconv.Atoi(q.Get("offset"))
		l := logic.NewModelVersionLogic(r.Context(), svcCtx)
		items, err := l.List(modelName, limit, offset)
		if err != nil {
			WriteLogicError(w, err, "list model versions failed", "model version logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, items)
	}
}

// ModelVersionCompareHandler GET /api/v1/model-versions/compare —— 消融实验组对比
func ModelVersionCompareHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		group := r.URL.Query().Get("group")
		if group == "" {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "group is required")
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		l := logic.NewModelVersionLogic(r.Context(), svcCtx)
		resp, err := l.CompareAblationGroup(group, limit)
		if err != nil {
			WriteLogicError(w, err, "compare ablation group failed", "model version logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}
