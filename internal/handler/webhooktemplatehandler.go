package handler

import (
	"net/http"

	"github.com/zeromicro/go-zero/rest/httpx"

	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
)

// WebhookTemplateListHandler GET /api/v1/webhook-templates —— Webhook 模板库
func WebhookTemplateListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		items, err := l.ListWebhookTemplates()
		if err != nil {
			WriteLogicError(w, err, "list webhook templates failed", "webhook template logic")
			return
		}
		errcode.WriteOK(w, http.StatusOK, nonNilSlice(items))
	}
}

// WebhookTemplateCreateHandler POST /api/v1/webhook-templates —— 创建自定义 Webhook 模板
func WebhookTemplateCreateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.WebhookTemplateReq
		if err := httpx.Parse(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "请求体格式错误，请检查提交的数据")
			return
		}
		l := logic.NewInferenceLogic(r.Context(), svcCtx)
		resp, err := l.CreateWebhookTemplate(req)
		if err != nil {
			WriteLogicError(w, err, "create webhook template failed", "webhook template logic")
			return
		}
		errcode.WriteOK(w, http.StatusCreated, resp)
	}
}
