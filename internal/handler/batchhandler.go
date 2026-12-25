package handler

import (
	"encoding/json"
	"net/http"

	"github.com/zeromicro/go-zero/rest/httpx"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
)

// BatchInferenceHandler POST /v1/chat/completions/batch —— 批量推理（异步，返回 batch_id）
func BatchInferenceHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.BatchInferenceReq
		if err := httpx.Parse(r, &req); err != nil {
			writeOpenAIError(w, http.StatusBadRequest, "invalid json body", "invalid_request_error", "invalid_json")
			return
		}
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, err := l.BatchInference(&req)
		if err != nil {
			writeOpenAIError(w, http.StatusBadRequest, err.Error(), "invalid_request_error", "batch_failed")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]any{"object": "batch", "data": resp})
	}
}

// BatchStatusHandler GET /v1/batch/:id —— 批量推理任务状态
func BatchStatusHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := pathvar.Vars(r)["id"]
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, err := l.GetBatchInferenceStatus(id)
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
