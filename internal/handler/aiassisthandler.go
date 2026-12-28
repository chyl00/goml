package handler

import (
	"net/http"

	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
)

// AIAssistConfigHandler GET /api/v1/ai/assist/config —— AI 助手配置目录（模型/供应商/联网检索）
func AIAssistConfigHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewAIAssistLogic(r.Context(), svcCtx)
		errcode.WriteOK(w, http.StatusOK, l.ConfigInfo())
	}
}

// AIAssistHandler POST /api/v1/ai/assist —— AI 智能辅助编辑
func AIAssistHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.AIAssistReq
		if err := decodeJSONBody(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		l := logic.NewAIAssistLogic(r.Context(), svcCtx)
		resp, err := l.Assist(req)
		if err != nil {
			WriteLogicError(w, err, "ai assist failed", "ai assist logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}
