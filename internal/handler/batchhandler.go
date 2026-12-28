package handler

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"base/internal/gateway"
	"base/internal/logic"
	"base/internal/ports"
	"base/internal/svc"
	"base/internal/types"
)

// maxBatchBodyBytes 批量推理请求体上限（2MB，防止超大 body 占用内存）
const maxBatchBodyBytes = 2 << 20

// BatchInferenceHandler POST /v1/chat/completions/batch —— 批量推理（异步，返回 batch_id）
// 与 /v1/chat/completions 一致：必须通过推理 API Key 鉴权（审计 P0-1）。
func BatchInferenceHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if svcCtx.Gateway == nil {
			writeOpenAIError(w, http.StatusServiceUnavailable, "gateway not initialized", "server_error", "gateway_unavailable")
			return
		}
		ident, status, msg := svcCtx.Gateway.AuthenticateRequest(r)
		if status != 0 {
			writeOpenAIError(w, status, msg, "authentication_error", "invalid_api_key")
			return
		}
		if !ident.AllowsScope(ports.ScopeInferenceInvoke) {
			writeOpenAIError(w, http.StatusForbidden, "api key missing required scope "+ports.ScopeInferenceInvoke, "permission_error", "insufficient_scope")
			return
		}
		if r.ContentLength > maxBatchBodyBytes {
			writeOpenAIError(w, http.StatusRequestEntityTooLarge, "request body too large", "invalid_request_error", "body_too_large")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBatchBodyBytes)
		var req types.BatchInferenceReq
		if err := httpx.Parse(r, &req); err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				writeOpenAIError(w, http.StatusRequestEntityTooLarge, "request body too large", "invalid_request_error", "body_too_large")
				return
			}
			writeOpenAIError(w, http.StatusBadRequest, "invalid json body", "invalid_request_error", "invalid_json")
			return
		}
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, err := l.BatchInference(&req, ident, gateway.ClientIP(r))
		if err != nil {
			switch {
			case errors.Is(err, gateway.ErrScopeNotAllowed):
				writeOpenAIError(w, http.StatusForbidden, err.Error(), "permission_error", "insufficient_scope")
			case errors.Is(err, gateway.ErrModelNotAllowed):
				writeOpenAIError(w, http.StatusForbidden, err.Error(), "permission_error", "model_not_allowed")
			case errors.Is(err, logic.ErrInvalidArgument):
				writeOpenAIError(w, http.StatusBadRequest, err.Error(), "invalid_request_error", "invalid_request")
			default:
				writeOpenAIError(w, http.StatusInternalServerError, "batch inference failed", "server_error", "batch_failed")
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"object": "batch", "data": resp})
	}
}

// BatchStatusHandler GET /v1/batch/:id —— 批量推理任务状态（需鉴权 + 归属校验）
func BatchStatusHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if svcCtx.Gateway == nil {
			writeOpenAIError(w, http.StatusServiceUnavailable, "gateway not initialized", "server_error", "gateway_unavailable")
			return
		}
		ident, status, msg := svcCtx.Gateway.AuthenticateRequest(r)
		if status != 0 {
			writeOpenAIError(w, status, msg, "authentication_error", "invalid_api_key")
			return
		}
		if !ident.AllowsScope(ports.ScopeInferenceInvoke) {
			writeOpenAIError(w, http.StatusForbidden, "api key missing required scope "+ports.ScopeInferenceInvoke, "permission_error", "insufficient_scope")
			return
		}
		id := pathvar.Vars(r)["id"]
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, err := l.GetBatchInferenceStatus(id, ident.APIKeyID)
		if err != nil {
			writeOpenAIError(w, http.StatusNotFound, "batch not found", "invalid_request_error", "not_found")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"object": "batch", "data": resp})
	}
}

// writeOpenAIError 本地轻量错误写出（与 gateway 包的同名函数保持一致的错误外壳）
func writeOpenAIError(w http.ResponseWriter, status int, message, errType, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{"message": message, "type": errType, "code": code},
	})
}
