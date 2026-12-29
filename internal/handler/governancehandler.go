// 阶段 C 优化：推理网关治理 API（厂商目录/模型目录/API Key/成本台账/评测门禁/血缘/健康检查）
package handler

import (
	"errors"
	"io"
	"net/http"

	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"base/internal/auth"
	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
)

func actorFromRequest(r *http.Request) string {
	if c := auth.FromContext(r.Context()); c != nil {
		return c.Subject
	}
	return ""
}

// LLMProvidersHandler GET /api/v1/llm/providers
func LLMProvidersHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		errcode.WriteOK(w, http.StatusOK, l.Providers())
	}
}

// LLMModelsHandler GET /api/v1/llm/models
func LLMModelsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		errcode.WriteOK(w, http.StatusOK, l.Models())
	}
}

// InferenceAPIKeyCreateHandler POST /api/v1/inference/api-keys
func InferenceAPIKeyCreateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CreateInferenceAPIKeyReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求体格式错误，请检查提交的数据")
			return
		}
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, err := l.CreateAPIKey(&req, actorFromRequest(r))
		if err != nil {
			if errors.Is(err, logic.ErrInvalidArgument) {
				writeLocalizedError(w, errcode.ErrInvalidRequest, err, "请求参数无效，请检查后重试")
				return
			}
			WriteLogicError(w, err, "create inference api key failed", "governance logic")
			return
		}
		errcode.WriteOK(w, http.StatusCreated, resp)
	}
}

// InferenceAPIKeyListHandler GET /api/v1/inference/api-keys
func InferenceAPIKeyListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, err := l.ListAPIKeys(q.Get("project"), q.Get("limit"))
		if err != nil {
			WriteLogicError(w, err, "list inference api keys failed", "governance logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// InferenceAPIKeyRevokeHandler DELETE /api/v1/inference/api-keys/:id
func InferenceAPIKeyRevokeHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		if err := l.RevokeAPIKey(pathvar.Vars(r)["id"], actorFromRequest(r)); err != nil {
			WriteLogicError(w, err, "revoke inference api key failed", "governance logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]bool{"deleted": true})
	}
}

// InferenceAPIKeyRotateHandler POST /api/v1/inference/api-keys/:id/rotate
// 轮转 API Key：生成新明文并返回，旧 Key 按 graceSeconds 立即吊销或进入宽限期。
func InferenceAPIKeyRotateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.RotateInferenceAPIKeyReq
		if r.ContentLength != 0 {
			if err := httpx.Parse(r, &req); err != nil {
				errcode.WriteError(w, errcode.ErrInvalidRequest, "请求体格式错误，请检查提交的数据")
				return
			}
		}
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, err := l.RotateAPIKey(pathvar.Vars(r)["id"], &req, actorFromRequest(r))
		if err != nil {
			if errors.Is(err, logic.ErrInvalidArgument) {
				writeLocalizedError(w, errcode.ErrInvalidRequest, err, "请求参数无效，请检查后重试")
				return
			}
			WriteLogicError(w, err, "rotate inference api key failed", "governance logic")
			return
		}
		errcode.WriteOK(w, http.StatusCreated, resp)
	}
}

// InferenceUsageHandler GET /api/v1/inference/usage
func InferenceUsageHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, err := l.Usage(q.Get("model"), q.Get("project"), q.Get("limit"))
		if err != nil {
			WriteLogicError(w, err, "list inference usage failed", "governance logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// InferenceUsageSummaryHandler GET /api/v1/inference/usage/summary
func InferenceUsageSummaryHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, err := l.SummarizeUsage(r.URL.Query().Get("project"))
		if err != nil {
			WriteLogicError(w, err, "summarize inference usage failed", "governance logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// CanaryStatsHandler GET /api/v1/inference/canary/stats
func CanaryStatsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, err := l.CanaryStats(r.URL.Query().Get("model"), r.URL.Query().Get("provider"))
		if err != nil {
			WriteLogicError(w, err, "query canary stats failed", "governance logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// InferenceEvaluationCreateHandler POST /api/v1/inference/evaluations
func InferenceEvaluationCreateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CreateInferenceEvaluationReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求体格式错误，请检查提交的数据")
			return
		}
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, err := l.CreateEvaluation(&req, actorFromRequest(r))
		if err != nil {
			if errors.Is(err, logic.ErrInvalidArgument) {
				writeLocalizedError(w, errcode.ErrInvalidRequest, err, "请求参数无效，请检查后重试")
				return
			}
			WriteLogicError(w, err, "create inference evaluation failed", "governance logic")
			return
		}
		errcode.WriteOK(w, http.StatusAccepted, resp)
	}
}

// InferenceEvaluationListHandler GET /api/v1/inference/evaluations
func InferenceEvaluationListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, err := l.ListEvaluations(q.Get("model"), q.Get("limit"))
		if err != nil {
			WriteLogicError(w, err, "list inference evaluations failed", "governance logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// InferenceEvaluationGetHandler GET /api/v1/inference/evaluations/:id
func InferenceEvaluationGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, err := l.GetEvaluation(pathvar.Vars(r)["id"])
		if err != nil {
			WriteLogicError(w, err, "get inference evaluation failed", "governance logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// InferenceReleaseHandler POST /api/v1/inference-services/:id/release
func InferenceReleaseHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.ReleaseInferenceServiceReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求体格式错误，请检查提交的数据")
			return
		}
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, err := l.Release(pathvar.Vars(r)["id"], &req, actorFromRequest(r))
		if err != nil {
			if errors.Is(err, logic.ErrInvalidArgument) {
				writeLocalizedError(w, errcode.ErrInvalidRequest, err, "请求参数无效，请检查后重试")
				return
			}
			WriteLogicError(w, err, "release inference service failed", "governance logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// InferenceRollbackHandler POST /api/v1/inference-services/:id/rollback
func InferenceRollbackHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, err := l.Rollback(pathvar.Vars(r)["id"], actorFromRequest(r))
		if err != nil {
			if errors.Is(err, logic.ErrInvalidArgument) {
				writeLocalizedError(w, errcode.ErrInvalidRequest, err, "请求参数无效，请检查后重试")
				return
			}
			WriteLogicError(w, err, "rollback inference service failed", "governance logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// ModelDeployHandler POST /api/v1/models/:name/versions/:version/deploy
func ModelDeployHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.DeployModelVersionReq
		if err := httpx.Parse(r, &req); err != nil && !errors.Is(err, io.EOF) {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求体格式错误，请检查提交的数据")
			return
		}
		vars := pathvar.Vars(r)
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, status, err := l.DeployModelVersion(vars["name"], vars["version"], &req, actorFromRequest(r))
		if err != nil {
			if errors.Is(err, logic.ErrMLflowUnavailable) {
				errcode.WriteError(w, errcode.ErrServiceUnavailable, "实验追踪服务暂时不可用，请稍后重试")
				return
			}
			if errors.Is(err, logic.ErrInvalidArgument) {
				writeLocalizedError(w, errcode.ErrInvalidRequest, err, "请求参数无效，请检查后重试")
				return
			}
			WriteLogicError(w, err, "deploy model version failed", "governance logic")
			return
		}
		errcode.WriteOK(w, status, resp)
	}
}

// InferenceLineageHandler GET /api/v1/inference-services/:id/lineage
func InferenceLineageHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, err := l.Lineage(pathvar.Vars(r)["id"])
		if err != nil {
			WriteLogicError(w, err, "get inference service lineage failed", "governance logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// HealthzHandler GET /healthz —— 进程存活探针（免鉴权）
func HealthzHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		errcode.WriteOK(w, http.StatusOK, map[string]any{"status": "ok"})
	}
}

// ReadyzHandler GET /readyz —— 就绪探针：数据库可达才返回 200（免鉴权）
func ReadyzHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := logic.NewHealthLogic(r.Context(), svcCtx).CheckDatabase(); err != nil {
			errcode.WriteError(w, errcode.ErrInternal, "数据库暂时不可用，请稍后重试")
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]any{
			"status":  "ready",
			"gateway": svcCtx.Gateway != nil,
		})
	}
}
