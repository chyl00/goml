package handler

import (
	"net/http"
	"strconv"

	"github.com/zeromicro/go-zero/rest/pathvar"

	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
)

// ExperimentDataCreateHandler POST /api/v1/experiment-data —— 创建实验数据记录
func ExperimentDataCreateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CreateExperimentDataReq
		if err := decodeJSONBody(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		l := logic.NewExperimentDataLogic(r.Context(), svcCtx)
		ed, err := l.Create(req)
		if err != nil {
			WriteLogicError(w, err, "create experiment data failed", "experiment data logic")
			return
		}
		errcode.WriteOK(w, http.StatusCreated, ed)
	}
}

// ExperimentDataGetHandler GET /api/v1/experiment-data/:id —— 实验数据详情
// 兼容旧调用：优先取路径参数 :id，缺失时回退 query ?id=
func ExperimentDataGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathvar.Vars(r)["id"]
		if id == "" {
			id = r.URL.Query().Get("id")
		}
		if id == "" {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "id is required")
			return
		}
		l := logic.NewExperimentDataLogic(r.Context(), svcCtx)
		ed, err := l.Get(id)
		if err != nil {
			WriteLogicError(w, err, "get experiment data failed", "experiment data logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, ed)
	}
}

// ExperimentDataListHandler GET /api/v1/experiment-data —— 实验数据列表
func ExperimentDataListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		experimenter := q.Get("experimenter")
		modelVersionID := q.Get("modelVersionId")
		limit, _ := strconv.Atoi(q.Get("limit"))
		offset, _ := strconv.Atoi(q.Get("offset"))
		l := logic.NewExperimentDataLogic(r.Context(), svcCtx)
		items, err := l.List(experimenter, modelVersionID, limit, offset)
		if err != nil {
			WriteLogicError(w, err, "list experiment data failed", "experiment data logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, items)
	}
}

// ExperimentDataFindByModelHandler GET /api/v1/experiment-data/by-model?modelVersionId=xxx —— 按模型版本反向查询
func ExperimentDataFindByModelHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		modelVersionID := r.URL.Query().Get("modelVersionId")
		if modelVersionID == "" {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "modelVersionId is required")
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		l := logic.NewExperimentDataLogic(r.Context(), svcCtx)
		items, err := l.FindByModelVersion(modelVersionID, limit)
		if err != nil {
			WriteLogicError(w, err, "find experiment data by model failed", "experiment data logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, items)
	}
}
