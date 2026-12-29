// 阶段 B：ML 工作负载平台 handler —— 训练任务 / 实验追踪 / 模型注册
package handler

import (
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/zeromicro/go-zero/rest/httpx"

	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
)

// TrainingSubmitHandler POST /api/v1/training-jobs —— 提交训练任务
func TrainingSubmitHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.SubmitTrainingReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求体格式错误，请检查提交的数据")
			return
		}
		l := logic.NewTrainingLogic(r.Context(), svcCtx)
		resp, status, err := l.Submit(&req)
		if err != nil {
			writeLocalizedError(w, mapHTTPStatusToErrCode(status), err, "提交训练作业失败，请检查参数后重试")
			return
		}
		errcode.WriteOK(w, status, resp)
	}
}

// TrainingCloneHandler POST /api/v1/training-jobs/clone —— 一键克隆历史训练任务
func TrainingCloneHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CloneTrainingReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求体格式错误，请检查提交的数据")
			return
		}
		l := logic.NewTrainingLogic(r.Context(), svcCtx)
		resp, status, err := l.Clone(&req)
		if err != nil {
			writeLocalizedError(w, mapHTTPStatusToErrCode(status), err, "克隆训练作业失败，请检查参数后重试")
			return
		}
		errcode.WriteOK(w, status, resp)
	}
}

// TrainingListHandler GET /api/v1/training-jobs —— 训练任务列表
func TrainingListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		l := logic.NewTrainingLogic(r.Context(), svcCtx)
		resp, err := l.ListTrainingJobs(q.Get("phase"), q.Get("limit"), q.Get("offset"))
		if err != nil {
			WriteLogicError(w, err, "list training jobs failed", "ml platform")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// TrainingGetHandler GET /api/v1/training-jobs/:id —— 训练任务详情
func TrainingGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.GetReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求路径参数无效，请检查访问地址")
			return
		}
		l := logic.NewTrainingLogic(r.Context(), svcCtx)
		resp, err := l.GetTrainingJob(req.ID)
		if err != nil {
			WriteLogicError(w, err, "get training job failed", "ml platform")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// TrainingCancelHandler POST /api/v1/training-jobs/:id/cancel —— 取消训练任务
func TrainingCancelHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.GetReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求路径参数无效，请检查访问地址")
			return
		}
		l := logic.NewTrainingLogic(r.Context(), svcCtx)
		resp, err := l.CancelTrainingJob(req.ID)
		if err != nil {
			WriteLogicError(w, err, "cancel training job failed", "ml platform")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// TrainingRetryHandler POST /api/v1/training-jobs/:id/retry —— 手动重试失败训练任务
func TrainingRetryHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.GetReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求路径参数无效，请检查访问地址")
			return
		}
		l := logic.NewTrainingLogic(r.Context(), svcCtx)
		resp, err := l.RetryTrainingJob(req.ID)
		if err != nil {
			WriteLogicError(w, err, "retry training job failed", "ml platform")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// TrainingLogsHandler GET /api/v1/training-jobs/:id/logs?rank=0 —— SSE 流式查看 worker 日志
func TrainingLogsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.GetReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求路径参数无效，请检查访问地址")
			return
		}
		rank, _ := strconv.Atoi(r.URL.Query().Get("rank"))
		if rank < 0 {
			rank = 0
		}
		l := logic.NewTrainingLogic(r.Context(), svcCtx)
		// 预检训练任务存在/rank 合法/K8s 可用，返回 worker Job 名（不直接访问 Store/K8s）
		workerJob, err := l.ResolveWorkerLogJob(req.ID, rank)
		if err != nil {
			switch {
			case errors.Is(err, logic.ErrK8sUnavailable):
				errcode.WriteError(w, errcode.ErrServiceUnavailable, "容器调度服务暂时不可用，请稍后重试")
			case errors.Is(err, logic.ErrRankOutOfRange):
				errcode.WriteError(w, errcode.ErrInvalidRequest, "工作进程序号超出范围，请检查后重试")
			default:
				WriteLogicError(w, err, "get training job failed", "ml platform")
			}
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		if err := l.StreamLogs(workerJob, w); err != nil {
			log.Printf("training logs %s rank=%d: %v", req.ID, rank, err)
			errcode.WriteError(w, errcode.ErrInternal, "任务日志暂时无法获取，请确认任务已开始运行后重试")
			return
		}
	}
}

// ---- MLflow 实验追踪 ----

// ExperimentsListHandler GET /api/v1/experiments —— 列出 MLflow 实验
func ExperimentsListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewTrainingLogic(r.Context(), svcCtx)
		resp, err := l.ListExperiments()
		if err != nil {
			WriteLogicError(w, err, "list experiments failed", "ml platform")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// ExperimentRunsHandler GET /api/v1/experiments/:id/runs —— 实验下的 Run 列表
func ExperimentRunsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.ExperimentPath
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求路径参数无效，请检查访问地址")
			return
		}
		l := logic.NewTrainingLogic(r.Context(), svcCtx)
		resp, err := l.ListRuns(req.ID, r.URL.Query().Get("limit"))
		if err != nil {
			WriteLogicError(w, err, "list runs failed", "ml platform")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// ExperimentCompareHandler GET /api/v1/experiments/:id/compare?runIds=a,b —— 实验对比
func ExperimentCompareHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.ExperimentPath
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求路径参数无效，请检查访问地址")
			return
		}
		l := logic.NewTrainingLogic(r.Context(), svcCtx)
		resp, err := l.CompareRuns(req.ID, r.URL.Query().Get("runIds"))
		if err != nil {
			WriteLogicError(w, err, "compare runs failed", "ml platform")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// RunGetHandler GET /api/v1/runs/:runId —— Run 详情 + 指标历史
func RunGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.RunPath
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求路径参数无效，请检查访问地址")
			return
		}
		l := logic.NewTrainingLogic(r.Context(), svcCtx)
		resp, err := l.GetRun(req.RunID)
		if err != nil {
			WriteLogicError(w, err, "get run failed", "ml platform")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}
