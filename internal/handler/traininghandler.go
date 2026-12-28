// 阶段 B：ML 工作负载平台 handler —— 训练任务 / 实验追踪 / 模型注册
package handler

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/pathvar"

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
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		l := logic.NewTrainingLogic(r.Context(), svcCtx)
		resp, status, err := l.Submit(&req)
		if err != nil {
			errcode.WriteError(w, mapHTTPStatusToErrCode(status), err.Error())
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
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		l := logic.NewTrainingLogic(r.Context(), svcCtx)
		resp, status, err := l.Clone(&req)
		if err != nil {
			errcode.WriteError(w, mapHTTPStatusToErrCode(status), err.Error())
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
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid path")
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
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid path")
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
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid path")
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
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid path")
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
				errcode.WriteError(w, errcode.ErrServiceUnavailable, "k8s not connected")
			case errors.Is(err, logic.ErrRankOutOfRange):
				errcode.WriteError(w, errcode.ErrInvalidRequest, "rank out of range")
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
			errcode.WriteError(w, errcode.ErrInternal, "logs unavailable")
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
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid path")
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
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid path")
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
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid path")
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

// ---- MLflow Model Registry ----

// ModelRegisterHandler POST /api/v1/models/register —— 注册模型版本
func ModelRegisterHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.RegisterModelReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		l := logic.NewTrainingLogic(r.Context(), svcCtx)
		resp, err := l.RegisterModel(&req)
		if err != nil {
			WriteLogicError(w, err, "register model failed", "ml platform")
			return
		}
		errcode.WriteOK(w, http.StatusCreated, resp)
	}
}

// ModelListHandler GET /api/v1/models?name= —— 列出注册模型
func ModelListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewTrainingLogic(r.Context(), svcCtx)
		resp, err := l.ListModels(r.URL.Query().Get("name"))
		if err != nil {
			WriteLogicError(w, err, "list models failed", "ml platform")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// ModelVersionsHandler GET /api/v1/models/:name/versions?stage= —— 查询模型版本
func ModelVersionsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.ModelNamePath
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid path")
			return
		}
		l := logic.NewTrainingLogic(r.Context(), svcCtx)
		resp, err := l.ListModelVersions(req.Name, r.URL.Query().Get("stage"))
		if err != nil {
			WriteLogicError(w, err, "list model versions failed", "ml platform")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// ModelTransitionStageHandler POST /api/v1/models/:name/versions/:version/stage —— 模型版本生命周期流转
func ModelTransitionStageHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// 路径参数直接从 go-zero pathvar 取：httpx.Parse 会同时尝试解析 body，与手动读 JSON 冲突
		vars := pathvar.Vars(r)
		name, version := vars["name"], vars["version"]
		var body types.TransitionStageBody
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		l := logic.NewTrainingLogic(r.Context(), svcCtx)
		resp, err := l.TransitionStage(name, version, &body)
		if err != nil {
			WriteLogicError(w, err, "transition model stage failed", "ml platform")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}
