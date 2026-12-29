// 阶段 C：Mini Inference Platform API handler（推理服务管理 / 网关指标 / 请求日志）
package handler

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
)

// InferenceSubmitHandler POST /api/v1/inference-services —— 提交推理服务
func InferenceSubmitHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.SubmitInferenceServiceReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求体格式错误，请检查提交的数据")
			return
		}
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, status, err := l.Submit(&req)
		if err != nil {
			writeLocalizedError(w, mapHTTPStatusToErrCode(status), err, "创建推理服务失败，请检查参数后重试")
			return
		}
		errcode.WriteOK(w, status, resp)
	}
}

// InferenceListHandler GET /api/v1/inference-services —— 推理服务列表
func InferenceListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, err := l.List(q.Get("phase"), q.Get("limit"), q.Get("offset"))
		if err != nil {
			WriteLogicError(w, err, "list inference services failed", "inference logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// InferenceGetHandler GET /api/v1/inference-services/:id —— 推理服务详情
func InferenceGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, err := l.Get(pathvar.Vars(r)["id"])
		if err != nil {
			WriteLogicError(w, err, "get inference service failed", "inference logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// InferenceUpdateHandler PUT /api/v1/inference-services/:id —— 更新部署配置/版本（触发滚动更新）
func InferenceUpdateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.UpdateInferenceServiceReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求体格式错误，请检查提交的数据")
			return
		}
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, err := l.Update(pathvar.Vars(r)["id"], &req)
		if err != nil {
			WriteLogicError(w, err, "update inference service failed", "inference logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// InferenceDeleteHandler DELETE /api/v1/inference-services/:id —— 删除推理服务
func InferenceDeleteHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		if err := l.Delete(pathvar.Vars(r)["id"]); err != nil {
			WriteLogicError(w, err, "delete inference service failed", "inference logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]any{"deleted": true})
	}
}

// InferenceScaleHandler POST /api/v1/inference-services/:id/scale —— 手动扩缩容
func InferenceScaleHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.ScaleInferenceServiceReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求体格式错误，请检查提交的数据")
			return
		}
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, err := l.Scale(pathvar.Vars(r)["id"], req.Replicas)
		if err != nil {
			if errors.Is(err, logic.ErrInvalidArgument) {
				writeLocalizedError(w, errcode.ErrInvalidRequest, err, "调整副本数失败，请检查参数后重试")
				return
			}
			WriteLogicError(w, err, "scale inference service failed", "inference logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// InferenceStatsHandler GET /api/v1/inference/stats —— 网关流量与延迟统计
func InferenceStatsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		errcode.WriteOK(w, http.StatusOK, map[string]any{"models": l.Stats()})
	}
}

// InferenceRequestsHandler GET /api/v1/inference/requests —— 推理请求日志
func InferenceRequestsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, err := l.Requests(q.Get("model"), q.Get("limit"))
		if err != nil {
			WriteLogicError(w, err, "list inference requests failed", "inference logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}
