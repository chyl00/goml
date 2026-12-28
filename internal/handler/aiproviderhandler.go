package handler

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/zeromicro/go-zero/rest/pathvar"

	"base/internal/auth"
	"base/internal/errcode"
	"base/internal/logic"
	"base/internal/svc"
	"base/internal/types"
)

func aiProviderOwner(r *http.Request) string {
	if claims := auth.FromContext(r.Context()); claims != nil {
		return strings.TrimSpace(claims.Subject)
	}
	return ""
}

func writeAIProviderError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, logic.ErrAIProviderNotFound):
		errcode.WriteError(w, errcode.ErrNotFound, "自定义模型不存在")
	case errors.Is(err, logic.ErrInvalidArgument):
		errcode.WriteError(w, errcode.ErrValidation, cleanLogicErrorMessage(err, logic.ErrInvalidArgument))
	case errors.Is(err, logic.ErrConflict):
		errcode.WriteError(w, errcode.ErrConflict, cleanLogicErrorMessage(err, logic.ErrConflict))
	case errors.Is(err, logic.ErrAIUnavailable):
		errcode.WriteError(w, errcode.ErrInternal, cleanLogicErrorMessage(err, logic.ErrAIUnavailable))
	default:
		WriteLogicError(w, err, "ai provider operation failed", "ai provider logic")
	}
}

// AIProviderListHandler GET /api/v1/ai/providers —— 当前用户接入的 API 模型列表（密钥不回显）
func AIProviderListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		owner := aiProviderOwner(r)
		if owner == "" {
			errcode.WriteError(w, errcode.ErrUnauthorized, "unauthorized")
			return
		}
		resp, err := logic.NewAIProviderLogic(r.Context(), svcCtx).List(owner)
		if err != nil {
			writeAIProviderError(w, err)
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// AIProviderCreateHandler POST /api/v1/ai/providers —— 接入新的 OpenAI 兼容 API 模型
func AIProviderCreateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		owner := aiProviderOwner(r)
		if owner == "" {
			errcode.WriteError(w, errcode.ErrUnauthorized, "unauthorized")
			return
		}
		var req types.AIProviderReq
		if err := decodeJSONBody(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		resp, err := logic.NewAIProviderLogic(r.Context(), svcCtx).Create(owner, req)
		if err != nil {
			writeAIProviderError(w, err)
			return
		}
		errcode.WriteOK(w, http.StatusCreated, resp)
	}
}

// AIProviderUpdateHandler PUT /api/v1/ai/providers/:id —— 更新自定义 API 模型（apiKey 留空保持原密钥）
func AIProviderUpdateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		owner := aiProviderOwner(r)
		if owner == "" {
			errcode.WriteError(w, errcode.ErrUnauthorized, "unauthorized")
			return
		}
		id, err := strconv.ParseInt(pathvar.Vars(r)["id"], 10, 64)
		if err != nil || id <= 0 {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid provider id")
			return
		}
		var req types.AIProviderReq
		if err := decodeJSONBody(r, &req); err != nil {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid json body")
			return
		}
		resp, err := logic.NewAIProviderLogic(r.Context(), svcCtx).Update(owner, id, req)
		if err != nil {
			writeAIProviderError(w, err)
			return
		}
		errcode.WriteOK(w, http.StatusOK, resp)
	}
}

// AIProviderDeleteHandler DELETE /api/v1/ai/providers/:id —— 删除自定义 API 模型
func AIProviderDeleteHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		owner := aiProviderOwner(r)
		if owner == "" {
			errcode.WriteError(w, errcode.ErrUnauthorized, "unauthorized")
			return
		}
		id, err := strconv.ParseInt(pathvar.Vars(r)["id"], 10, 64)
		if err != nil || id <= 0 {
			errcode.WriteError(w, errcode.ErrInvalidRequest, "invalid provider id")
			return
		}
		if err := logic.NewAIProviderLogic(r.Context(), svcCtx).Delete(owner, id); err != nil {
			writeAIProviderError(w, err)
			return
		}
		errcode.WriteOK(w, http.StatusOK, map[string]any{"deleted": true})
	}
}
