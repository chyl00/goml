// 阶段 B4：训练流水线 handler —— 提交 / 列表 / 详情 / 重试
package handler

import (
	"net/http"

	"github.com/zeromicro/go-zero/rest/httpx"

	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
)

// PipelineSubmitHandler POST /api/v1/pipelines —— 提交训练流水线
func PipelineSubmitHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.SubmitPipelineReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求体格式错误，请检查提交的数据")
			return
		}
		l := logic.NewPipelineLogic(r.Context(), svcCtx)
		resp, status, err := l.Submit(&req)
		if err != nil {
			if status == 422 {
				WriteLogicError(w, err, "invalid pipeline request", "pipeline logic")
				return
			}
			writeLocalizedError(w, mapHTTPStatusToErrCode(status), err, "提交流水线失败，请检查参数后重试")
			return
		}
		errcode.WriteOK(w, status, resp)
	}
}

// PipelineListHandler GET /api/v1/pipelines —— 流水线列表
func PipelineListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		l := logic.NewPipelineLogic(r.Context(), svcCtx)
		resp, err := l.ListPipelines(q.Get("limit"), q.Get("offset"))
		if err != nil {
			WriteLogicError(w, err, "list pipelines failed", "pipeline logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// PipelineGetHandler GET /api/v1/pipelines/:id —— 流水线详情（含步骤时间线）
func PipelineGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.GetReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求路径参数无效，请检查访问地址")
			return
		}
		l := logic.NewPipelineLogic(r.Context(), svcCtx)
		resp, err := l.GetPipeline(req.ID)
		if err != nil {
			WriteLogicError(w, err, "get pipeline failed", "pipeline logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// PipelineRetryHandler POST /api/v1/pipelines/:id/retry —— 重试失败流水线
func PipelineRetryHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.GetReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求路径参数无效，请检查访问地址")
			return
		}
		l := logic.NewPipelineLogic(r.Context(), svcCtx)
		resp, err := l.RetryPipeline(req.ID)
		if err != nil {
			WriteLogicError(w, err, "retry pipeline failed", "pipeline logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}
