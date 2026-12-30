package handler

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/zeromicro/go-zero/rest/pathvar"

	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/model"
	"base/internal/svc"
	"base/internal/types"
)

// ModelVersionCreateHandler POST /api/v1/model-versions —— 创建模型版本
func ModelVersionCreateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CreateModelVersionReq
		if err := decodeJSONBody(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求体格式错误，请检查提交的数据")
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
// 兼容旧调用：优先取路径参数 :id，缺失时回退 query ?id=
func ModelVersionGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathvar.Vars(r)["id"]
		if id == "" {
			id = r.URL.Query().Get("id")
		}
		if id == "" {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "缺少必要的 ID 参数")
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

// ModelVersionListHandler GET /api/v1/model-versions —— 模型版本列表（支持多维筛选）
func ModelVersionListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		offset, _ := strconv.Atoi(q.Get("offset"))
		iterationMin, err := queryOptionalInt(q, "iterationMin")
		if err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, err.Error())
			return
		}
		iterationMax, err := queryOptionalInt(q, "iterationMax")
		if err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, err.Error())
			return
		}
		metricMin, err := queryOptionalFloat(q, "metricMin")
		if err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, err.Error())
			return
		}
		metricMax, err := queryOptionalFloat(q, "metricMax")
		if err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, err.Error())
			return
		}
		filter := model.ModelVersionFilter{
			ModelName:       strings.TrimSpace(q.Get("modelName")),
			AblationGroup:   strings.TrimSpace(q.Get("ablationGroup")),
			ExperimentBatch: strings.TrimSpace(q.Get("experimentBatch")),
			Experimenter:    strings.TrimSpace(q.Get("experimenter")),
			TrainingJobID:   strings.TrimSpace(q.Get("trainingJobId")),
			ArchiveStatus:   strings.TrimSpace(q.Get("archiveStatus")),
			IterationMin:    iterationMin,
			IterationMax:    iterationMax,
			MetricName:      strings.TrimSpace(q.Get("metricName")),
			MetricMin:       metricMin,
			MetricMax:       metricMax,
			Limit:           limit,
			Offset:          offset,
		}
		l := logic.NewModelVersionLogic(r.Context(), svcCtx)
		items, err := l.ListFiltered(filter)
		if err != nil {
			WriteLogicError(w, err, "list model versions failed", "model version logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, nonNilSlice(items))
	}
}

// ModelVersionCompareHandler GET /api/v1/model-versions/compare —— 消融实验组对比
func ModelVersionCompareHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		group := r.URL.Query().Get("group")
		if group == "" {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请选择分组")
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

// ModelVersionAblationGroupsHandler GET /api/v1/model-versions/ablation-groups —— 消融实验组摘要列表
func ModelVersionAblationGroupsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		l := logic.NewModelVersionLogic(r.Context(), svcCtx)
		items, err := l.ListAblationGroups(strings.TrimSpace(q.Get("modelName")), limit)
		if err != nil {
			WriteLogicError(w, err, "list ablation groups failed", "model version logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, nonNilSlice(items))
	}
}

// ModelVersionArchiveHandler POST /api/v1/model-versions/:id/archive —— 重新归档模型权重
func ModelVersionArchiveHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathvar.Vars(r)["id"]
		if id == "" {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "缺少必要的 ID 参数")
			return
		}
		l := logic.NewModelVersionLogic(r.Context(), svcCtx)
		mv, err := l.Archive(id)
		if err != nil {
			WriteLogicError(w, err, "archive model version failed", "model version logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, mv)
	}
}

// ModelVersionDeleteHandler DELETE /api/v1/model-versions/:id —— 删除平台模型版本索引并联动清理归档权重
func ModelVersionDeleteHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathvar.Vars(r)["id"]
		if id == "" {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "缺少必要的 ID 参数")
			return
		}
		l := logic.NewModelVersionLogic(r.Context(), svcCtx)
		if err := l.Delete(id); err != nil {
			WriteLogicError(w, err, "delete model version failed", "model version logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]bool{"deleted": true})
	}
}
